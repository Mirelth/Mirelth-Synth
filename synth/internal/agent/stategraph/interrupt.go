package stategraph

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Interrupt 是节点返回的中断信号，携带人工审批所需信息。
//
// 节点可以直接 return NewInterrupt(...)，也可以经 fmt.Errorf("%w", ...) 包装；
// 引擎用 errors.As 识别，因此包装不会丢失中断语义。
type Interrupt struct {
	// Reason 是中断原因，建议沿用 hitl 子包的原因常量（如 "tool_confirm"）。
	Reason string `json:"reason,omitempty"`
	// Message 是展示给审批人的说明。
	Message string `json:"message,omitempty"`
	// Tool 是触发中断的工具名（非工具中断时为空）。
	Tool string `json:"tool,omitempty"`
	// Payload 是节点附加的结构化上下文（可为空）。
	Payload json.RawMessage `json:"payload,omitempty"`
}

// NewInterrupt 构造中断信号。
func NewInterrupt(reason, message string) *Interrupt {
	return &Interrupt{Reason: reason, Message: message}
}

// WithTool 设置触发中断的工具名。
func (i *Interrupt) WithTool(tool string) *Interrupt {
	i.Tool = tool
	return i
}

// WithPayload 设置附加结构化上下文，并在构造时校验 JSON 合法性。
// payload 为空表示不附加结构化上下文。
func (i *Interrupt) WithPayload(payload json.RawMessage) (*Interrupt, error) {
	if len(payload) > 0 && !json.Valid(payload) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPayload, truncate(payload, 64))
	}
	i.Payload = payload
	return i, nil
}

// truncate 截断错误信息中的 payload，避免把大块内容写进错误串。
func truncate(raw []byte, limit int) string {
	if len(raw) <= limit {
		return string(raw)
	}
	return string(raw[:limit]) + "..."
}

// Error 实现 error，使中断可以作为节点返回值传播。
func (i *Interrupt) Error() string {
	if i == nil {
		return "stategraph: interrupt"
	}
	if i.Tool != "" {
		return "stategraph: interrupt (" + i.Reason + ", tool=" + i.Tool + "): " + i.Message
	}
	return "stategraph: interrupt (" + i.Reason + "): " + i.Message
}

// Decision 是人工对一次中断的决定。
type Decision struct {
	// Approved 表示是否批准继续执行。
	Approved bool `json:"approved"`
	// Reason 是审批意见/拒绝理由。
	Reason string `json:"reason,omitempty"`
	// Node 非空时只把该决定投递给指定节点；为空表示投递给本次 checkpoint
	// 的全部待审批节点。
	Node string `json:"node,omitempty"`
	// Input 是审批人补充的结构化输入（可为空）。
	Input json.RawMessage `json:"input,omitempty"`
}

// PendingInterrupt 描述一次待人工审批的中断（落盘后可从 checkpoint 重建）。
type PendingInterrupt struct {
	RunID        string          `json:"runId,omitempty"`
	CheckpointID string          `json:"checkpointId,omitempty"`
	Node         string          `json:"node"`
	Reason       string          `json:"reason,omitempty"`
	Message      string          `json:"message,omitempty"`
	Tool         string          `json:"tool,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	Seq          int             `json:"seq,omitempty"`
	CreatedAt    time.Time       `json:"createdAt,omitempty"`
}

type decisionKey struct{}

// WithDecision 把人工决定注入 ctx。引擎在 Resume 时按节点名注入，节点可通过
// DecisionFromContext 读取；手工组合调用时也可用于测试。
func WithDecision(ctx context.Context, node string, d Decision) context.Context {
	existing, _ := ctx.Value(decisionKey{}).(map[string]Decision)
	next := make(map[string]Decision, len(existing)+1)
	for k, v := range existing {
		next[k] = v
	}
	next[node] = d
	return context.WithValue(ctx, decisionKey{}, next)
}

// DecisionFromContext 读取当前节点的人工决定。
func DecisionFromContext(ctx context.Context, node string) (Decision, bool) {
	if ctx == nil {
		return Decision{}, false
	}
	decisions, ok := ctx.Value(decisionKey{}).(map[string]Decision)
	if !ok {
		return Decision{}, false
	}
	d, ok := decisions[node]
	return d, ok
}
