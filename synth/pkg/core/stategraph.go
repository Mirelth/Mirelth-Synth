package core

import (
	"context"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent/stategraph"
)

// StateGraph 是有环状态图：静态边 + 条件边 + 循环边 + 并发扇出，支持 HITL 中断恢复与 Time-Travel。
type StateGraph[S any] = stategraph.Graph[S]

// StateGraphNodeFunc 是状态图节点；返回 *StateGraphInterrupt 表示请求人工审批。
type StateGraphNodeFunc[S any] = stategraph.NodeFunc[S]

// StateGraphRouter 是单目标条件边路由器。
type StateGraphRouter[S any] = stategraph.Router[S]

// StateGraphFanOutRouter 是并发条件扇出路由器。
type StateGraphFanOutRouter[S any] = stategraph.FanOutRouter[S]

// StateGraphMergeFunc 合并同一超步内并发分支的结果。
type StateGraphMergeFunc[S any] = stategraph.MergeFunc[S]

// StateGraphNodeResult 是单个分支节点的执行结果。
type StateGraphNodeResult[S any] = stategraph.NodeResult[S]

// StateGraphResult 是一次运行（含 Resume/Fork 续跑）的结果快照。
type StateGraphResult[S any] = stategraph.RunResult[S]

// StateGraphInterrupt 是节点返回的中断信号。
type StateGraphInterrupt = stategraph.Interrupt

// StateGraphDecision 是人工对一次中断的决定。
type StateGraphDecision = stategraph.Decision

// StateGraphPendingInterrupt 描述一次待人工审批的中断。
type StateGraphPendingInterrupt = stategraph.PendingInterrupt

// StateGraphCheckpoint 是历史 checkpoint 的只读摘要。
type StateGraphCheckpoint = stategraph.CheckpointInfo

// StateGraphRunStatus 是运行/检查点状态。
type StateGraphRunStatus = stategraph.RunStatus

// StateGraphStepEventKind 描述状态图实时节点事件类型。
type StateGraphStepEventKind = stategraph.StepEventKind

// StateGraphStepEvent 描述单次节点执行事件。
type StateGraphStepEvent = stategraph.StepEvent

// StateGraphStepObserver 接收状态图执行过程中的实时节点事件。
type StateGraphStepObserver = stategraph.StepObserver

// GraphAgent 将有环 StateGraph 包装为与 ReActAgent 平级的一等 Agent。
type GraphAgent[S any] = agent.GraphAgent[S]

// GraphAgentOption 配置 GraphAgent。
type GraphAgentOption[S any] = agent.GraphAgentOption[S]

const (
	StateGraphStatusRunning     = stategraph.RunStatusRunning
	StateGraphStatusInterrupted = stategraph.RunStatusInterrupted
	StateGraphStatusCompleted   = stategraph.RunStatusCompleted

	StateGraphStepNodeStart    = stategraph.StepEventNodeStart
	StateGraphStepNodeComplete = stategraph.StepEventNodeComplete
	StateGraphStepInterrupt    = stategraph.StepEventInterrupt
	StateGraphStepError        = stategraph.StepEventError

	AGUIEventStateGraphInterrupt AGUIEventType = agent.AGUIEventStateGraphInterrupt
)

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

// WithStateGraphStepObserver 将节点级观测回调注入 context。
func WithStateGraphStepObserver(ctx context.Context, fn StateGraphStepObserver) context.Context {
	return stategraph.WithStepObserver(ctx, fn)
}

// StateGraphInterruptEvent 把待审批中断转换为 AG-UI SSE 事件帧。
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
