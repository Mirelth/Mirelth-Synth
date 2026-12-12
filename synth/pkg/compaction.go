// compaction.go — 自动上下文压缩（Phase2 P0-3）的公共导出。
//
// 自动上下文压缩对齐 Claude Agent SDK 的自动 Context Compaction 范式：
// ReAct 循环在上下文超阈时自动压缩为「system prompt + 原始任务目标 + 摘要标记 +
// 最近 N 轮」，摘要折叠复用 internal/agent/context 的现成策略。
//
// 默认关闭：不设置 ReActConfig.AutoCompaction、也不调用
// WithAutoCompaction 时，ReAct 循环行为与本能力落地前完全一致。
//
// 使用方式（链式 API）：
//
//	agent, err := synth.NewAgent("bot", "you are helpful", provider, synth.WithMaxTurns(20))
//	if err != nil {
//	    log.Fatal(err)
//	}
//	agent = agent.WithAutoCompaction(synth.AutoCompactionConfig{
//	    ThresholdTokens: 6000, // 超过 6000 token 自动压缩
//	    KeepRecentTurns: 3,    // 压缩后保留最近 3 轮
//	})
//
// Stability: Experimental
package synth

import (
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/compaction"
)

// AutoCompactionConfig 自动上下文压缩配置：ThresholdTokens 触发阈值、
// KeepRecentTurns 压缩后保留轮数，其余字段留零值即使用默认策略
// （SummarizingStrategy 折叠摘要 + TokenBudgetStrategy 兜底）。
type AutoCompactionConfig = compaction.Config

// ContextCompactor 阈值触发的自动上下文压缩器，实现 agent.ContextWindowStrategy，
// 可直接作为上下文窗口策略注入（超阈压缩、未超阈委托下游策略）。
type ContextCompactor = compaction.Compactor

// NewContextCompactor 创建自动上下文压缩器（零值配置字段回退默认值）
func NewContextCompactor(cfg AutoCompactionConfig) *ContextCompactor {
	return compaction.New(cfg)
}
