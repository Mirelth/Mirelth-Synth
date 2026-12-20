package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/tools"
)

// isolatedSessionPrefix 隔离子 Agent 会话 ID 前缀。
// 会话 ID 以该前缀开头时，ReAct 引擎的记忆读写（resolveSessionID）落在独立桶，
// 与父 Agent 的会话历史/记忆互不可见。
const isolatedSessionPrefix = "isolated-subagent:"

// AgentToolConfig AgentTool 配置
type AgentToolConfig struct {
	// Description tool描述，默认自动生成
	Description string
	// ParamSchema 自定义输入参数 JSON Schema
	ParamSchema json.RawMessage
	// MaxSubTurns 子 Agent 最大轮数，默认 10
	MaxSubTurns int
	// PassContext 是否将父 Agent 上下文传递给子 Agent
	PassContext bool

	// Isolated 隔离上下文窗口（Phase2 P0-3，对齐 Claude Agent SDK 的隔离 Subagent 范式）。
	//
	// 开启后每次调用：
	//   - 子 Agent 以「本次调用唯一」的会话 ID 运行（写入 Message.Metadata.SessionID，
	//     对 ReActAgent 生效：它优先于子 Agent 自身配置的 SessionID）；子 Agent 为
	//     ReActAgent / CapabilityAgent 时还会派生一份独立运行态（CloneForSession），
	//     使配置级会话（含已解记忆桶）也指向该独立会话，
	//     因此不读取父 Agent 的会话历史与记忆，也不把子 Agent 的记忆写入父会话；
	//   - 父 Agent 只回收最终答案（或 ResultSummarizer 摘要），
	//     子 Agent 的中间 ReAct 消息序列（思考、工具调用、工具结果）不进入父上下文。
	//
	// 默认 false = 关闭，行为与隔离能力落地前完全一致。
	Isolated bool

	// ResultSummarizer 隔离模式下的可选结果摘要器：nil 时回传子 Agent 原文答案。
	// 仅 Isolated 为 true 时生效；摘要失败时降级回传原文，不影响工具调用成功。
	ResultSummarizer ResultSummarizer
}

// ResultSummarizer 把子 Agent 的最终答案压缩为摘要（隔离上下文窗口的可选环节）。
// 实现方可用任意 LLM Provider 或本地摘要器，AgentTool 只负责调用时机。
type ResultSummarizer interface {
	Summarize(ctx context.Context, answer string) (string, error)
}

// AgentTool 将 Agent 适配为 Tool 接口
// 使一个 Agent 可以在 ReAct Loop 中作为tool调用另一个 Agent
type AgentTool struct {
	agent       Agent
	config      AgentToolConfig
	paramSchema json.RawMessage
	// isolatedSeq 隔离子 Agent 会话 ID 的实例级自增序号（保证同一次运行内多次调用互不重复）
	isolatedSeq atomic.Int64
}

// defaultParamSchema 默认参数 Schema
var defaultParamSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"input": {
			"type": "string",
			"description": "传递给子 Agent 的输入文本"
		}
	},
	"required": ["input"]
}`)

// NewAgentTool 创建 Agent-as-Tool 适配器
func NewAgentTool(agent Agent, opts ...AgentToolConfig) *AgentTool {
	cfg := AgentToolConfig{
		MaxSubTurns: 10,
	}
	if len(opts) > 0 {
		cfg = opts[0]
	}

	paramSchema := defaultParamSchema
	if len(cfg.ParamSchema) > 0 {
		paramSchema = cfg.ParamSchema
	}

	return &AgentTool{
		agent:       agent,
		config:      cfg,
		paramSchema: paramSchema,
	}
}

// Name 实现 Tool 接口
func (t *AgentTool) Name() string {
	return "agent_" + t.agent.Name()
}

// Description 实现 Tool 接口
func (t *AgentTool) Description() string {
	if t.config.Description != "" {
		return t.config.Description
	}
	return fmt.Sprintf("委托子 Agent [%s] 执行任务", t.agent.Name())
}

// Parameters 实现 Tool 接口
func (t *AgentTool) Parameters() json.RawMessage {
	return t.paramSchema
}

// agentToolArgs tool调用参数
type agentToolArgs struct {
	Input string `json:"input"`
}

// Execute 实现 Tool 接口 — 调用子 Agent 并返回结果
func (t *AgentTool) Execute(ctx context.Context, args json.RawMessage) (*tools.Result, error) {
	var parsed agentToolArgs
	if err := json.Unmarshal(args, &parsed); err != nil {
		return tools.NewErrorResult(fmt.Sprintf("failed to parse arguments: %v", err)), fmt.Errorf("failed to parse arguments: %w", err)
	}

	if parsed.Input == "" {
		return tools.NewErrorResult("missing required parameter 'input'"), fmt.Errorf("missing required parameter 'input'")
	}

	msg := UserMessage(parsed.Input)
	sub := t.agent
	if t.config.Isolated {
		// 隔离上下文窗口：本次调用使用独立会话，父 Agent 的会话历史/记忆不进入子 Agent
		sessionID := t.nextIsolatedSessionID()
		msg.Metadata.SessionID = sessionID
		sub = t.isolatedSubAgent(sessionID)
	}

	resp, err := sub.Run(ctx, msg)
	if err != nil {
		return tools.NewErrorResult(fmt.Sprintf("子 Agent [%s] 执行失败: %v", t.agent.Name(), err)), err
	}
	if resp == nil {
		return tools.NewErrorResult(fmt.Sprintf("子 Agent [%s] 未返回结果", t.agent.Name())), fmt.Errorf("子 Agent [%s] 未返回结果", t.agent.Name())
	}

	// 只回传最终答案：子 Agent 的中间消息序列留在它自己的上下文窗口内
	return tools.NewResult(t.finalAnswer(ctx, resp.Content)), nil
}

// finalAnswer 计算回传父 Agent 的最终答案：隔离模式下可选摘要，摘要失败降级原文。
func (t *AgentTool) finalAnswer(ctx context.Context, content string) string {
	if !t.config.Isolated || t.config.ResultSummarizer == nil || content == "" {
		return content
	}
	summary, err := t.config.ResultSummarizer.Summarize(ctx, content)
	if err != nil || summary == "" {
		return content
	}
	return summary
}

// isolatedSubAgent 返回本次隔离调用使用的子 Agent 运行态。
// ReActAgent / CapabilityAgent 通过 CloneForSession 派生独立运行态——配置级会话
// （saveSolutionMemory 的已解记忆桶等）也随之为独立会话；其它 Agent 实现退回原实例，
// 仅依赖 Message.Metadata.SessionID 的会话解析（能力由实现方决定）。
func (t *AgentTool) isolatedSubAgent(sessionID string) Agent {
	switch a := t.agent.(type) {
	case *CapabilityAgent:
		if cloned := a.CloneForSession(sessionID); cloned != nil {
			return cloned
		}
	case *ReActAgent:
		if cloned := a.CloneForSession(sessionID); cloned != nil {
			return cloned
		}
	}
	return t.agent
}

// nextIsolatedSessionID 生成本次调用唯一的隔离子 Agent 会话 ID。
// 形如 isolated-subagent:<agent>:<unix-nano>:<seq>，同一 AgentTool 实例内 seq 单调递增。
func (t *AgentTool) nextIsolatedSessionID() string {
	seq := t.isolatedSeq.Add(1)
	return isolatedSessionPrefix + t.agent.Name() + ":" +
		strconv.FormatInt(time.Now().UnixNano(), 10) + ":" +
		strconv.FormatInt(seq, 10)
}
