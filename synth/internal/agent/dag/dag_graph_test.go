package dag

// dag_graph_test.go — DAG 经 StateGraph 执行后的补充测试。
//
// 覆盖收敛路径上必须逐条对齐的语义：
//   - 条件扇出多命中（同一源的两个条件边同时为 true，目标同轮并发执行）；
//   - 并发就绪节点确实并发执行（屏障验证，不用时序假设）；
//   - 跳过沿条件边传播、无条件的后继仍执行；
//   - 失败节点不阻断无关分支；
//   - 多入边在不同层级汇聚时，目标等待全部入边源判定后才执行一次；
//   - 重试次数与 OnRetry 回调次数；被跳过的节点不触发 hooks。

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/core"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/hooks"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/lifecycle"
)

func TestDAGWorkflow_ConditionalFanOutMultipleTargets(t *testing.T) {
	dag := NewDAGWorkflow()

	_ = dag.AddNode(&DAGNode{ID: "source", Agent: &mockAgentForOrch{name: "Source", output: "s"}})
	_ = dag.AddNode(&DAGNode{ID: "left", Agent: &mockAgentForOrch{name: "Left", output: "l"}})
	_ = dag.AddNode(&DAGNode{ID: "right", Agent: &mockAgentForOrch{name: "Right", output: "r"}})

	always := func(context.Context, *DAGNodeResult) bool { return true }
	_ = dag.AddEdge(DAGEdge{From: "source", To: "left", Condition: always})
	_ = dag.AddEdge(DAGEdge{From: "source", To: "right", Condition: always})

	result, err := dag.Run(context.Background(), "input")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for _, id := range []string{"source", "left", "right"} {
		nr := result.NodeResults[id]
		if nr == nil {
			t.Fatalf("missing result for %q", id)
		}
		if nr.Skipped {
			t.Errorf("node %q should not be skipped", id)
		}
	}
	if result.NodeResults["left"].Output != "l" || result.NodeResults["right"].Output != "r" {
		t.Errorf("outputs = %q/%q, want l/r",
			result.NodeResults["left"].Output, result.NodeResults["right"].Output)
	}
	if result.Succeeded != 3 || result.Skipped != 0 || result.Failed != 0 {
		t.Errorf("counts = (ok=%d skip=%d fail=%d), want (3,0,0)",
			result.Succeeded, result.Skipped, result.Failed)
	}
	orderIdx := orderIndex(result.Order)
	if orderIdx["source"] >= orderIdx["left"] || orderIdx["source"] >= orderIdx["right"] {
		t.Errorf("source must precede fan-out targets: %v", result.Order)
	}
}

func TestDAGWorkflow_ReadyNodesRunConcurrently(t *testing.T) {
	started := &atomic.Int32{}
	release := make(chan struct{})
	branchAgent := func(name string) core.Agent {
		return &barrierAgent{name: name, output: "out-" + name, started: started, release: release}
	}

	dag := NewDAGWorkflow()
	_ = dag.AddNode(&DAGNode{ID: "root", Agent: &mockAgentForOrch{name: "Root", output: "r"}})
	_ = dag.AddNode(&DAGNode{ID: "a", Agent: branchAgent("a")})
	_ = dag.AddNode(&DAGNode{ID: "b", Agent: branchAgent("b")})
	_ = dag.AddEdge(DAGEdge{From: "root", To: "a"})
	_ = dag.AddEdge(DAGEdge{From: "root", To: "b"})

	result, err := dag.Run(context.Background(), "input")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Failed != 0 {
		for id, nr := range result.NodeResults {
			if nr.Error != nil {
				t.Errorf("node %q failed: %v（同轮就绪节点必须并发执行）", id, nr.Error)
			}
		}
	}
	if result.Succeeded != 3 {
		t.Errorf("Succeeded = %d, want 3", result.Succeeded)
	}
}

func TestDAGWorkflow_SkipPropagatesThroughConditionalEdges(t *testing.T) {
	dag := NewDAGWorkflow()
	_ = dag.AddNode(&DAGNode{ID: "a", Agent: &mockAgentForOrch{name: "A", output: "a"}})
	_ = dag.AddNode(&DAGNode{ID: "b", Agent: &mockAgentForOrch{name: "B", output: "b"}})
	_ = dag.AddNode(&DAGNode{ID: "c", Agent: &mockAgentForOrch{name: "C", output: "c"}})

	_ = dag.AddEdge(DAGEdge{From: "a", To: "b", Condition: func(context.Context, *DAGNodeResult) bool {
		return false
	}})
	_ = dag.AddEdge(DAGEdge{From: "b", To: "c", Condition: func(context.Context, *DAGNodeResult) bool {
		return true
	}})

	hm := hooks.NewHookManager()
	var mu sync.Mutex
	var fired int
	hm.Register(hooks.HookBeforeDAGNode, func(context.Context, *hooks.HookContext) error {
		mu.Lock()
		fired++
		mu.Unlock()
		return nil
	})
	hm.Register(hooks.HookAfterDAGNode, func(context.Context, *hooks.HookContext) error {
		mu.Lock()
		fired++
		mu.Unlock()
		return nil
	})
	dag.SetHooks(hm)

	result, err := dag.Run(context.Background(), "input")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.NodeResults["b"].Skipped {
		t.Error("b should be skipped (conditional edge returned false)")
	}
	if !result.NodeResults["c"].Skipped {
		t.Error("c should be skipped (its only conditional in-edge comes from a skipped node)")
	}
	if result.Succeeded != 1 || result.Skipped != 2 || result.Failed != 0 {
		t.Errorf("counts = (ok=%d skip=%d fail=%d), want (1,2,0)",
			result.Succeeded, result.Skipped, result.Failed)
	}
	orderIdx := orderIndex(result.Order)
	if orderIdx["a"] >= orderIdx["b"] || orderIdx["b"] >= orderIdx["c"] {
		t.Errorf("skipped nodes must keep execution order a<b<c: %v", result.Order)
	}
	mu.Lock()
	defer mu.Unlock()
	if fired != 2 {
		t.Errorf("hooks fired %d times, want 2 (only the executed node)", fired)
	}
}

func TestDAGWorkflow_UnconditionalEdgeRunsAfterSkippedSource(t *testing.T) {
	dag := NewDAGWorkflow()
	_ = dag.AddNode(&DAGNode{ID: "a", Agent: &mockAgentForOrch{name: "A", output: "a"}})
	_ = dag.AddNode(&DAGNode{ID: "b", Agent: &mockAgentForOrch{name: "B", output: "b"}})
	_ = dag.AddNode(&DAGNode{ID: "c", Agent: &mockAgentForOrch{name: "C", output: "c"}})
	_ = dag.AddNode(&DAGNode{ID: "d", Agent: &mockAgentForOrch{name: "D", output: "d"}})

	_ = dag.AddEdge(DAGEdge{From: "a", To: "b", Condition: func(context.Context, *DAGNodeResult) bool {
		return false
	}})
	_ = dag.AddEdge(DAGEdge{From: "a", To: "c"})
	_ = dag.AddEdge(DAGEdge{From: "b", To: "d"})

	result, err := dag.Run(context.Background(), "input")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.NodeResults["b"].Skipped {
		t.Error("b should be skipped")
	}
	if result.NodeResults["c"].Skipped {
		t.Error("c should run via the unconditional edge")
	}
	if result.NodeResults["d"].Skipped {
		t.Error("d should run via the unconditional edge from a skipped source")
	}
	if result.Succeeded != 3 || result.Skipped != 1 || result.Failed != 0 {
		t.Errorf("counts = (ok=%d skip=%d fail=%d), want (3,1,0)",
			result.Succeeded, result.Skipped, result.Failed)
	}
}

func TestDAGWorkflow_FailedNodeDoesNotBlockUnrelatedBranch(t *testing.T) {
	dag := NewDAGWorkflow()
	_ = dag.AddNode(&DAGNode{ID: "a", Agent: &failingAgent{err: errors.New("boom")}})
	_ = dag.AddNode(&DAGNode{ID: "cond", Agent: &mockAgentForOrch{name: "Cond", output: "cond"}})
	_ = dag.AddNode(&DAGNode{ID: "ok", Agent: &mockAgentForOrch{name: "OK", output: "ok"}})

	_ = dag.AddEdge(DAGEdge{From: "a", To: "cond", Condition: func(context.Context, *DAGNodeResult) bool {
		return true
	}})
	_ = dag.AddEdge(DAGEdge{From: "a", To: "ok"})

	result, err := dag.Run(context.Background(), "input")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.NodeResults["a"].Error == nil {
		t.Fatal("a should have failed")
	}
	if !result.NodeResults["cond"].Skipped {
		t.Error("conditional successor of a failed node should be skipped")
	}
	if result.NodeResults["ok"].Skipped {
		t.Error("unconditional successor of a failed node should still run")
	}
	if result.Failed != 1 || result.Succeeded != 1 || result.Skipped != 1 {
		t.Errorf("counts = (ok=%d skip=%d fail=%d), want (1,1,1)",
			result.Succeeded, result.Skipped, result.Failed)
	}
}

func TestDAGWorkflow_MultiLevelJoinWaitsForAllInputs(t *testing.T) {
	var bCalls, cCalls atomic.Int32

	dag := NewDAGWorkflow()
	_ = dag.AddNode(&DAGNode{ID: "a", Agent: &mockAgentForOrch{name: "A", output: "a"}})
	_ = dag.AddNode(&DAGNode{ID: "b", Agent: &countingAgent{name: "b", output: "b", calls: &bCalls}})
	_ = dag.AddNode(&DAGNode{ID: "c", Agent: &countingAgent{name: "c", output: "c", calls: &cCalls}})
	_ = dag.AddEdge(DAGEdge{From: "a", To: "b"})
	_ = dag.AddEdge(DAGEdge{From: "a", To: "c"})
	_ = dag.AddEdge(DAGEdge{From: "b", To: "c"})

	result, err := dag.Run(context.Background(), "input")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if bCalls.Load() != 1 {
		t.Errorf("b calls = %d, want 1", bCalls.Load())
	}
	if cCalls.Load() != 1 {
		t.Errorf("c calls = %d, want 1 (c 只能执行一次)", cCalls.Load())
	}
	if result.NodeResults["c"].Skipped {
		t.Error("c should run after both a and b completed")
	}
	orderIdx := orderIndex(result.Order)
	if orderIdx["b"] >= orderIdx["c"] {
		t.Errorf("c must wait for b: %v", result.Order)
	}
}

func TestDAGWorkflow_RetryPolicyReportsAttempts(t *testing.T) {
	agent := &retryableTestAgent{maxFail: 2, output: "success-after-retry"}
	var mu sync.Mutex
	var attempts []int

	dag := NewDAGWorkflow()
	_ = dag.AddNode(&DAGNode{
		ID:    "retry",
		Agent: agent,
		RetryPolicy: &RetryPolicy{
			MaxRetries: 3,
			Delay:      time.Millisecond,
			Backoff:    1.0,
			OnRetry: func(attempt int, err error) {
				mu.Lock()
				attempts = append(attempts, attempt)
				mu.Unlock()
				if err == nil {
					t.Error("OnRetry must receive the previous failure")
				}
			},
		},
	})

	result, err := dag.Run(context.Background(), "input")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	nr := result.NodeResults["retry"]
	if nr.Error != nil {
		t.Fatalf("unexpected error: %v", nr.Error)
	}
	if nr.Retries != 2 {
		t.Errorf("Retries = %d, want 2", nr.Retries)
	}
	if nr.Output != "success-after-retry" {
		t.Errorf("Output = %q", nr.Output)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(attempts) != 2 || attempts[0] != 1 || attempts[1] != 2 {
		t.Errorf("OnRetry attempts = %v, want [1 2]", attempts)
	}
	if result.Succeeded != 1 || result.Failed != 0 {
		t.Errorf("counts = (ok=%d fail=%d), want (1,0)", result.Succeeded, result.Failed)
	}
}

func TestDAGWorkflow_RetryExhaustedCountsAsFailure(t *testing.T) {
	agent := &retryableTestAgent{maxFail: 99, output: "never"}

	dag := NewDAGWorkflow()
	_ = dag.AddNode(&DAGNode{
		ID:          "always-fail",
		Agent:       agent,
		RetryPolicy: &RetryPolicy{MaxRetries: 2, Delay: time.Millisecond, Backoff: 1.0},
	})

	result, err := dag.Run(context.Background(), "input")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	nr := result.NodeResults["always-fail"]
	if nr.Error == nil {
		t.Fatal("expected failure after retry exhaustion")
	}
	if nr.Retries != 2 {
		t.Errorf("Retries = %d, want 2", nr.Retries)
	}
	if agent.callCount != 3 {
		t.Errorf("agent calls = %d, want 3 (1 + 2 retries)", agent.callCount)
	}
	if result.Failed != 1 || result.Succeeded != 0 {
		t.Errorf("counts = (ok=%d fail=%d), want (0,1)", result.Succeeded, result.Failed)
	}
}

// ===== 测试替身 =====

// barrierAgent 等到同轮另一个分支也启动后才返回；顺序执行会超时失败。
type barrierAgent struct {
	name    string
	output  string
	started *atomic.Int32
	release chan struct{}
}

func (a *barrierAgent) Run(_ context.Context, _ core.Message) (*core.Response, error) {
	if a.started.Add(1) == 2 {
		close(a.release)
	}
	select {
	case <-a.release:
		return &core.Response{Content: a.output}, nil
	case <-time.After(2 * time.Second):
		return nil, fmt.Errorf("branch %q did not run concurrently", a.name)
	}
}

func (a *barrierAgent) StreamRun(_ context.Context, _ core.Message) (<-chan core.StreamEvent, error) {
	ch := make(chan core.StreamEvent, 1)
	ch <- core.StreamEvent{Type: core.StreamEventComplete, Content: a.output}
	close(ch)
	return ch, nil
}

func (a *barrierAgent) Stop() {}

func (a *barrierAgent) Stats() core.AgentStats {
	return core.AgentStats{Status: lifecycle.StatusIdle}
}

func (a *barrierAgent) Name() string { return a.name }

// countingAgent 记录自身执行次数。
type countingAgent struct {
	name   string
	output string
	calls  *atomic.Int32
}

func (a *countingAgent) Run(_ context.Context, _ core.Message) (*core.Response, error) {
	a.calls.Add(1)
	return &core.Response{Content: a.output}, nil
}

func (a *countingAgent) StreamRun(_ context.Context, _ core.Message) (<-chan core.StreamEvent, error) {
	ch := make(chan core.StreamEvent, 1)
	ch <- core.StreamEvent{Type: core.StreamEventComplete, Content: a.output}
	close(ch)
	return ch, nil
}

func (a *countingAgent) Stop() {}

func (a *countingAgent) Stats() core.AgentStats {
	return core.AgentStats{Status: lifecycle.StatusIdle}
}

func (a *countingAgent) Name() string { return a.name }

// failingAgent 始终返回固定错误。
type failingAgent struct {
	err error
}

func (a *failingAgent) Run(_ context.Context, _ core.Message) (*core.Response, error) {
	return nil, a.err
}

func (a *failingAgent) StreamRun(_ context.Context, _ core.Message) (<-chan core.StreamEvent, error) {
	return nil, a.err
}

func (a *failingAgent) Stop() {}

func (a *failingAgent) Stats() core.AgentStats {
	return core.AgentStats{Status: lifecycle.StatusIdle}
}

func (a *failingAgent) Name() string { return "failing" }

// orderIndex 把 Order 转成 id -> 下标。
func orderIndex(order []string) map[string]int {
	idx := make(map[string]int, len(order))
	for i, id := range order {
		idx[id] = i
	}
	return idx
}
