// Package compaction 提供自动上下文压缩（Phase2 P0-3，对齐 Claude Agent SDK 的
// 自动 Context Compaction 范式）。
//
// 职责边界：本包只决定「何时压缩」以及「压缩后如何保持工具调用配对不变式」；
// 具体的摘要折叠复用 context.SummarizingStrategy（固定保留 system prompt 与
// 原始任务目标，把中间历史折叠为摘要标记，保留最近 N 条），超预算兜底复用
// context.TokenBudgetStrategy（始终保留 system 消息）——不重复实现摘要逻辑。
//
// Compactor 实现 context.Strategy，可直接作为 Agent 的上下文窗口策略使用：
// 未超阈值时委托下游策略（保持既有裁剪行为），超阈值时执行压缩。
package compaction

import (
	"strings"

	agentcontext "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/context"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/core"
)

const (
	// DefaultThresholdTokens 默认触发压缩的 token 阈值（估算口径见 context.EstimateHistoryTokens）
	DefaultThresholdTokens = 8000
	// DefaultKeepRecentTurns 默认压缩保留的最近轮数
	DefaultKeepRecentTurns = 3
	// messagesPerTurn 一轮 ReAct 折算的消息条数：assistant 决策 + tool 结果
	messagesPerTurn = 2
	// preservedHeadMessages 压缩策略固定保留的头部消息条数：system prompt + 首个任务目标
	preservedHeadMessages = 2
	// summaryMarkerMessages 折叠摘要标记占用的保留位（SummarizingStrategy 会插入 1 条 system 标记）
	summaryMarkerMessages = 1
)

// Config 自动上下文压缩配置。
// 全部字段可留零值：ThresholdTokens / KeepRecentTurns 回退默认值，
// Strategy / Budget 回退到 context 子包的现成策略。
type Config struct {
	// ThresholdTokens 触发压缩的上下文 token 阈值；<= 0 时使用 DefaultThresholdTokens
	ThresholdTokens int
	// KeepRecentTurns 压缩后保留的最近轮数（每轮按 messagesPerTurn 条折算）；<= 0 时使用 DefaultKeepRecentTurns
	KeepRecentTurns int
	// Strategy 超阈后的压缩策略；nil 时使用 context.NewSummarizingStrategy。
	// 自定义策略的 maxMessages 参数按「保留消息条数」约定传入。
	Strategy agentcontext.Strategy
	// Budget 压缩后仍超阈值时的兜底裁剪策略；nil 时使用 context.NewTokenBudgetStrategy。
	// 其 Trim 的 maxMessages 参数按「token 上限」约定传入。
	Budget agentcontext.Strategy
	// Delegate 未超阈值时委托的下游上下文窗口策略；nil 表示原样返回（不裁剪）。
	// Agent 接线时自动回退到链式注入的 ContextWindowStrategy 或默认滑动窗口。
	Delegate agentcontext.Strategy
}

// Compactor 阈值触发的自动上下文压缩器，实现 context.Strategy。
// 构造后字段不可变，可被并发 Trim 调用。
type Compactor struct {
	cfg Config
}

// New 创建自动上下文压缩器并填充默认值
func New(cfg Config) *Compactor {
	if cfg.ThresholdTokens <= 0 {
		cfg.ThresholdTokens = DefaultThresholdTokens
	}
	if cfg.KeepRecentTurns <= 0 {
		cfg.KeepRecentTurns = DefaultKeepRecentTurns
	}
	if cfg.Strategy == nil {
		cfg.Strategy = agentcontext.NewSummarizingStrategy(keepRecentMessages(cfg.KeepRecentTurns))
	}
	if cfg.Budget == nil {
		cfg.Budget = agentcontext.NewTokenBudgetStrategy(0)
	}
	return &Compactor{cfg: cfg}
}

// Config 返回生效配置（含默认值填充结果）
func (c *Compactor) Config() Config {
	return c.cfg
}

// ShouldCompact 判断消息序列估算 token 是否超过阈值。
// 空历史、恰好等于阈值均返回 false（边界语义：超阈才压缩）。
func (c *Compactor) ShouldCompact(messages []core.Message) bool {
	if len(messages) == 0 {
		return false
	}
	return agentcontext.EstimateHistoryTokens(messages) > c.cfg.ThresholdTokens
}

// Compact 无条件执行一次压缩：保留 system prompt 与原始任务目标、折叠中间历史、
// 保留最近 N 轮；压缩后仍超阈值时回落到 token 预算裁剪。
func (c *Compactor) Compact(messages []core.Message) []core.Message {
	if len(messages) == 0 {
		return messages
	}

	result := c.cfg.Strategy.Trim(messages, keepRecentMessages(c.cfg.KeepRecentTurns)+preservedHeadMessages+summaryMarkerMessages)
	result = repairToolPairing(result)

	if agentcontext.EstimateHistoryTokens(result) > c.cfg.ThresholdTokens {
		result = c.cfg.Budget.Trim(result, c.cfg.ThresholdTokens)
		result = repairToolPairing(result)
	}
	return result
}

// Trim 实现 context.Strategy：超阈压缩，未超阈委托下游策略（无下游时原样返回）。
func (c *Compactor) Trim(messages []core.Message, maxMessages int) []core.Message {
	if !c.ShouldCompact(messages) {
		if c.cfg.Delegate != nil {
			return c.cfg.Delegate.Trim(messages, maxMessages)
		}
		return messages
	}
	return c.Compact(messages)
}

// keepRecentMessages 把保留轮数折算为消息条数（至少一轮）
func keepRecentMessages(turns int) int {
	n := turns * messagesPerTurn
	if n < messagesPerTurn {
		n = messagesPerTurn
	}
	return n
}

// repairToolPairing 修复压缩边界上的工具调用配对不变式：
//   - 丢弃没有对应 assistant 工具调用的孤儿工具结果；
//   - 从 assistant 消息中剔除其结果已被裁掉的工具调用，整条失效且无文本时丢弃该消息。
//
// 裁剪会在任意消息边界截断，而 OpenAI/Anthropic 等 Provider 要求
// assistant.tool_calls 与 tool 结果严格配对，故压缩后必须做一次修复。
func repairToolPairing(messages []core.Message) []core.Message {
	if len(messages) == 0 {
		return messages
	}

	// 第一遍：收集保留窗口内仍存在的工具调用 ID
	liveCalls := make(map[string]struct{}, len(messages))
	for i := range messages {
		for _, tc := range messages[i].ToolCalls {
			liveCalls[tc.ID] = struct{}{}
		}
	}
	// 第二遍：收集确实有工具结果回应的调用 ID
	answered := make(map[string]struct{}, len(messages))
	for i := range messages {
		if messages[i].Role != core.RoleTool {
			continue
		}
		id := messages[i].Metadata.Extra["tool_call_id"]
		if _, ok := liveCalls[id]; ok && id != "" {
			answered[id] = struct{}{}
		}
	}

	out := make([]core.Message, 0, len(messages))
	for i := range messages {
		m := messages[i]
		if m.Role == core.RoleTool {
			id := m.Metadata.Extra["tool_call_id"]
			if _, ok := answered[id]; !ok {
				continue
			}
			out = append(out, m)
			continue
		}
		if len(m.ToolCalls) > 0 {
			kept := make([]core.ToolCall, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				if _, ok := answered[tc.ID]; ok {
					kept = append(kept, tc)
				}
			}
			m.ToolCalls = kept
			if len(kept) == 0 && strings.TrimSpace(m.Content) == "" {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}
