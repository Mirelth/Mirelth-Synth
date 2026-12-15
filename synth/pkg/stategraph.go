// Stability: Experimental — StateGraph 为 v8.x 新增（有环状态图 + 持久化 HITL +
// Time-Travel）；签名可能随使用反馈调整，底层 CheckpointStore 契约保持 Stable。
package synth

import (
	"context"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/stategraph"
)

// StateGraph 是有环状态图：静态边 + 条件边 + 循环边 + 并发扇出，节点中断可
// 落盘 checkpoint 并 Resume 续跑，支持按历史 checkpoint Fork 回放（Time-Travel）。
type StateGraph[S any] = stategraph.Graph[S]

// StateGraphNodeFunc 是状态图节点；返回 *Interrupt 表示请求人工审批。
type StateGraphNodeFunc[S any] = stategraph.NodeFunc[S]

// StateGraphRouter 是条件边路由器：返回目标节点名，空串表示终止。
type StateGraphRouter[S any] = stategraph.Router[S]

// StateGraphFanOutRouter 是条件扇出路由器：返回目标节点名集合，多个目标可
// 同时命中（并发执行，需要合并函数），空切片或 nil 表示终止。
type StateGraphFanOutRouter[S any] = stategraph.FanOutRouter[S]

// StateGraphMergeFunc 合并同一超步内并发分支的结果（branches 按节点名排序）。
type StateGraphMergeFunc[S any] = stategraph.MergeFunc[S]

// StateGraphNodeResult 是单个分支节点的执行结果。
type StateGraphNodeResult[S any] = stategraph.NodeResult[S]

// StateGraphResult 是一次运行（含 Resume/Fork 续跑）的结果快照。
type StateGraphResult[S any] = stategraph.RunResult[S]

// StateGraphInterrupt 是节点返回的中断信号。
type StateGraphInterrupt = stategraph.Interrupt

// StateGraphDecision 是人工对一次中断的决定。
type StateGraphDecision = stategraph.Decision

// StateGraphPendingInterrupt 描述一次待人工审批的中断（可从 checkpoint 重建）。
type StateGraphPendingInterrupt = stategraph.PendingInterrupt

// StateGraphCheckpoint 是历史 checkpoint 的只读摘要（Time-Travel 分叉点）。
type StateGraphCheckpoint = stategraph.CheckpointInfo

// StateGraphRunStatus 是运行/检查点状态。
type StateGraphRunStatus = stategraph.RunStatus

// GraphAgent 将有环 StateGraph 包装为与 ReActAgent 平级的一等 Agent。
type GraphAgent[S any] = agent.GraphAgent[S]

// GraphAgentOption 配置 GraphAgent。
type GraphAgentOption[S any] = agent.GraphAgentOption[S]

const (
	// StateGraphStatusRunning 表示运行中的超步边界检查点。
	StateGraphStatusRunning = stategraph.RunStatusRunning
	// StateGraphStatusInterrupted 表示等待人工审批。
	StateGraphStatusInterrupted = stategraph.RunStatusInterrupted
	// StateGraphStatusCompleted 表示已正常结束。
	StateGraphStatusCompleted = stategraph.RunStatusCompleted
)

// AGUIEventStateGraphInterrupt 是 StateGraph 审批中断的 AG-UI 事件类型
// （与 internal/agent 的常量集保持同一事实源）。
// 前端收到该帧后应渲染审批卡片，并以 Resume(checkpointID, decision) 回传决定。
const AGUIEventStateGraphInterrupt AGUIEventType = agent.AGUIEventStateGraphInterrupt

// NewStateGraph 创建状态图；name 写入 checkpoint，Resume/Fork 时校验图身份。
func NewStateGraph[S any](name string) *StateGraph[S] {
	return stategraph.New[S](name)
}

// NewGraphAgent 创建将 StateGraph 包装为一等 Agent 的适配器。
func NewGraphAgent[S any](
	name string,
	graph *StateGraph[S],
	initFn func(Message) S,
	outFn func(S) string,
	opts ...GraphAgentOption[S],
) *GraphAgent[S] {
	return agent.NewGraphAgent[S](name, graph, initFn, outFn, opts...)
}

// WithGraphRunIDFunc 自定义 GraphAgent 每次运行的 runID。
func WithGraphRunIDFunc[S any](fn func(Message) string) GraphAgentOption[S] {
	return agent.WithGraphRunIDFunc[S](fn)
}

// WithGraphAgentInterruptHandler 设置 GraphAgent 的 HITL 中断回调。
func WithGraphAgentInterruptHandler[S any](fn func(StateGraphPendingInterrupt)) GraphAgentOption[S] {
	return agent.WithGraphAgentInterruptHandler[S](fn)
}

// NewStateGraphInterrupt 构造节点中断信号。
func NewStateGraphInterrupt(reason, message string) *StateGraphInterrupt {
	return stategraph.NewInterrupt(reason, message)
}

// WithStateGraphDecision 把人工决定注入 ctx（Resume 时引擎自动注入）。
func WithStateGraphDecision(ctx context.Context, node string, d StateGraphDecision) context.Context {
	return stategraph.WithDecision(ctx, node, d)
}

// StateGraphDecisionFromContext 读取当前节点的人工决定。
func StateGraphDecisionFromContext(ctx context.Context, node string) (StateGraphDecision, bool) {
	return stategraph.DecisionFromContext(ctx, node)
}

// StateGraphInterruptEvent 把待审批中断转换为 AG-UI 事件帧，供 SSE 直接下发。
func StateGraphInterruptEvent(p StateGraphPendingInterrupt) AGUIEvent {
	return AGUIEvent{
		Type:         AGUIEventStateGraphInterrupt,
		Timestamp:    time.Now().UnixMilli(),
		ThreadID:     p.RunID,
		RunID:        p.RunID,
		MessageID:    p.CheckpointID,
		StepName:     p.Node,
		ToolCallName: p.Tool,
		Content:      p.Message,
		Result: map[string]any{
			"reason":       p.Reason,
			"payload":      p.Payload,
			"checkpointId": p.CheckpointID,
		},
	}
}
