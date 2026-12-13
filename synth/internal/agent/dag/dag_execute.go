package dag

// 本文件从 dag.go 拆分而来，包含 DAG 工作流的执行入口（Run）与重试策略。
//
// 执行内核：Run 把当前定义编译为 stategraph.Graph[dagState] 后执行
// （编译细节见 dag_graph.go）。原「ready 集合 + 每节点 goroutine + 手工入边
// 评估」的拓扑循环已删除；调度、并发、终止与循环保护统一交给状态图内核。

import (
	"context"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/core"
)

// Run 执行 DAG 工作流。
//
// 语义与旧拓扑循环保持一致：
//   - 同一轮就绪的节点并发执行，全部完成后才推进下一轮；
//   - 有入边的节点在全部入边判定后执行：无任何活跃入边时记为 Skipped；
//   - 条件边在源节点完成后评估一次，源节点被跳过或失败时该边不活跃；
//   - 节点执行失败只记入 DAGResult.Failed，不中断无关分支。
func (d *DAGWorkflow) Run(ctx context.Context, input string) (*DAGResult, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return d.runOnGraph(ctx, input)
}

// executeWithRetry 带重试的节点执行
func (d *DAGWorkflow) executeWithRetry(ctx context.Context, node *DAGNode, input string) (*core.Response, int, error) {
	policy := node.RetryPolicy
	if policy == nil || policy.MaxRetries <= 0 {
		resp, err := node.Agent.Run(ctx, core.UserMessage(input))
		return resp, 0, err
	}

	var lastErr error
	var resp *core.Response
	delay := policy.Delay

	for attempt := 0; attempt <= policy.MaxRetries; attempt++ {
		if attempt > 0 {
			if policy.OnRetry != nil {
				policy.OnRetry(attempt, lastErr)
			}
			select {
			case <-ctx.Done():
				return nil, attempt - 1, ctx.Err()
			case <-time.After(delay):
			}
			delay = time.Duration(float64(delay) * policy.Backoff)
		}

		resp, lastErr = node.Agent.Run(ctx, core.UserMessage(input))
		if lastErr == nil {
			return resp, attempt, nil
		}
	}

	return resp, policy.MaxRetries, lastErr
}
