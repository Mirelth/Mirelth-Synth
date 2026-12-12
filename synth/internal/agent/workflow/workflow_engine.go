// workflow_engine.go — 工作流执行入口。
//
// 五种工作流类型（linear / conditional / loop / parallel_fork_join /
// state_machine）在 Execute 时统一编译为一张 StateGraph，再由
// stategraph.Graph.Run 单次驱动；编译细节与节点语义见 workflow_graph.go。
// 历史上五条独立的 execute* 遍历路径（executeLinear / executeConditional /
// executeLoop / executeParallelForkJoin / executeStateMachine）已删除。
package workflow

import (
	"context"
	"fmt"
	"time"
)

// Execute 执行工作流
//
// 内部先按 WorkflowConfig.Type 把工作流编译成状态图，再单次执行；节点执行
// 记录、WorkflowEvent、WorkflowMetrics 与 WorkflowResult 的字段语义与编译前
// 保持一致。状态（节点间流转的 map[string]any）必须可 JSON 序列化，否则返回
// 包装 ErrStateNotSerializable 的明确错误。
func (w *WorkflowExecution) Execute(initialInput map[string]any) (*WorkflowResult, error) {
	w.mu.Lock()
	w.status = WfStatusRunning
	w.result = &WorkflowResult{
		StartTime: time.Now(),
		Output:    make(map[string]any),
		Variables: make(map[string]any),
		Records:   make([]*ExecutionRecord, 0),
		Metrics:   &WorkflowMetrics{},
		PathTaken: make([]string, 0),
	}
	w.mu.Unlock()

	w.emitEvent("workflow_started", "", map[string]any{
		"type": w.config.Type,
		"name": w.config.Name,
	})

	ctx, cancel := context.WithTimeout(w.executionCtx, w.config.Timeout)
	defer cancel()

	var err error
	switch w.config.Type {
	case LinearWorkflow, ConditionalWorkflow, LoopWorkflow, ParallelForkJoin, StateMachine:
		err = w.executeGraph(ctx, initialInput)
	default:
		err = fmt.Errorf("unsupported workflow type: %s", w.config.Type)
	}

	now := time.Now()
	w.mu.Lock()
	if err != nil {
		w.status = WfStatusFailed
		w.result.Error = err
	} else if ctx.Err() == context.DeadlineExceeded {
		w.status = WfStatusFailed
		w.result.Error = fmt.Errorf("workflow timeout")
	} else {
		w.status = WfStatusCompleted
	}
	w.result.Status = w.status
	w.result.EndTime = now
	w.result.Duration = now.Sub(w.result.StartTime)
	varCopy := make(map[string]any)
	for k, v := range w.variables {
		varCopy[k] = v
	}
	w.result.Variables = varCopy
	w.mu.Unlock()

	w.emitEvent("workflow_completed", "", map[string]any{
		"status":   w.status,
		"duration": w.result.Duration,
	})

	return w.result, err
}
