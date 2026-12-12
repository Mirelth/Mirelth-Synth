// workflow_graph_test.go — StateGraph 执行内核的补充测试。
//
// 覆盖编译路径上新增/需要固化的行为：
//   - 并行分叉的单分支与多分支合并前缀（单分支不经过 MergeFunc）；
//   - 并行分支失败降级为 "{节点ID}_error" 而不使整个工作流失败；
//   - 循环达到 MaxIterations 时正常结束（原语义：不报错）；
//   - 有环图由状态图 max-steps 兜底终止；
//   - 暂停/恢复在节点边界生效；
//   - 不可 JSON 序列化的状态返回 ErrStateNotSerializable。
package workflow

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/stategraph"
)

// captureInput 用 CustomLogic 记录节点实际收到的输入（并发安全）。
type captureInput struct {
	mu   sync.Mutex
	seen map[string]any
}

func (c *captureInput) logic(_ context.Context, input map[string]any) (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = make(map[string]any)
	}
	for k, v := range input {
		c.seen[k] = v
	}
	return map[string]any{"captured": true}, nil
}

func (c *captureInput) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.seen[key]
	return v, ok
}

func TestWorkflowGraph_ParallelSingleBranchPrefixesOutput(t *testing.T) {
	wf := NewWorkflowExecution(WorkflowConfig{
		Type: ParallelForkJoin,
		Name: "test-parallel-single",
	})

	_ = wf.AddNode(&WorkflowNode{ID: "fork", Name: "分叉", Type: ParallelNode})
	_ = wf.AddNode(&WorkflowNode{
		ID:    "only",
		Name:  "唯一分支",
		Type:  TaskNode,
		Agent: &mockAgent{name: "Only", response: "分支输出"},
	})
	join := &captureInput{}
	_ = wf.AddNode(&WorkflowNode{
		ID: "join", Name: "合并", Type: TaskNode,
		Agent:  &mockAgent{name: "Join"},
		Config: &NodeConfig{CustomLogic: join.logic},
	})

	_ = wf.AddTransition(&Transition{From: "fork", To: "only"})
	_ = wf.AddTransition(&Transition{From: "only", To: "join"})
	_ = wf.SetStartNode("fork")

	result, err := wf.Execute(map[string]any{"seed": "value"})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.Status != WfStatusCompleted {
		t.Fatalf("status = %s, want completed", result.Status)
	}

	content, ok := join.get("only_content")
	if !ok {
		t.Fatalf("join input missing prefixed key only_content: %v", join.seen)
	}
	if content != "分支输出" {
		t.Fatalf("only_content = %v, want 分支输出", content)
	}
	if _, ok := join.get("content"); ok {
		t.Fatalf("join input should not contain unprefixed key: %v", join.seen)
	}

	// fork 是透传节点，不产生执行记录；only 与 join 各一条。
	for _, record := range result.Records {
		if record.NodeID == "fork" {
			t.Fatalf("fork node must not produce an execution record")
		}
	}
	if len(result.Records) != 2 {
		t.Fatalf("records = %d, want 2", len(result.Records))
	}
}

func TestWorkflowGraph_ParallelBranchErrorDoesNotFailWorkflow(t *testing.T) {
	wf := NewWorkflowExecution(WorkflowConfig{
		Type: ParallelForkJoin,
		Name: "test-parallel-err",
	})

	_ = wf.AddNode(&WorkflowNode{ID: "fork", Name: "分叉", Type: ParallelNode})
	_ = wf.AddNode(&WorkflowNode{
		ID:    "ok",
		Name:  "成功分支",
		Type:  TaskNode,
		Agent: &mockAgent{name: "OK", response: "ok"},
	})
	_ = wf.AddNode(&WorkflowNode{
		ID:    "bad",
		Name:  "失败分支",
		Type:  TaskNode,
		Agent: &mockAgent{name: "Bad", response: "never", failCount: 999},
	})
	join := &captureInput{}
	_ = wf.AddNode(&WorkflowNode{
		ID: "join", Name: "合并", Type: TaskNode,
		Agent:  &mockAgent{name: "Join"},
		Config: &NodeConfig{CustomLogic: join.logic},
	})

	_ = wf.AddTransition(&Transition{From: "fork", To: "ok"})
	_ = wf.AddTransition(&Transition{From: "fork", To: "bad"})
	_ = wf.AddTransition(&Transition{From: "ok", To: "join"})
	_ = wf.AddTransition(&Transition{From: "bad", To: "join"})
	_ = wf.SetStartNode("fork")

	result, err := wf.Execute(map[string]any{})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.Status != WfStatusCompleted {
		t.Fatalf("status = %s, want completed", result.Status)
	}
	// 原实现把分支错误写进合并输入（而不是 result.Output）；
	// 失败分支不阻断工作流，错误以 bad_error 键交给下游节点。
	if _, ok := join.get("bad_error"); !ok {
		t.Fatalf("join input missing bad_error: %v", join.seen)
	}
	if _, ok := join.get("ok_content"); !ok {
		t.Fatalf("join input missing ok_content: %v", join.seen)
	}
}

func TestWorkflowGraph_LoopStopsAtMaxIterationsWithoutError(t *testing.T) {
	wf := NewWorkflowExecution(WorkflowConfig{
		Type:          LoopWorkflow,
		Name:          "test-loop-limit",
		MaxIterations: 4,
	})

	_ = wf.AddNode(&WorkflowNode{
		ID:    "spin",
		Name:  "自旋",
		Type:  TaskNode,
		Agent: &mockAgent{name: "Spin", response: "tick"},
	})
	_ = wf.AddTransition(&Transition{From: "spin", To: "spin"})
	_ = wf.SetStartNode("spin")

	result, err := wf.Execute(map[string]any{"data": "x"})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.Status != WfStatusCompleted {
		t.Fatalf("status = %s, want completed", result.Status)
	}
	if got := result.Metrics.Iterations.Load(); got != 4 {
		t.Fatalf("iterations = %d, want 4", got)
	}
	if len(result.Records) != 4 {
		t.Fatalf("records = %d, want 4", len(result.Records))
	}
}

func TestWorkflowGraph_CycleStopsAtMaxSteps(t *testing.T) {
	wf := NewWorkflowExecution(WorkflowConfig{
		Type:          LinearWorkflow,
		Name:          "test-cycle",
		MaxIterations: 3,
	})

	_ = wf.AddNode(&WorkflowNode{ID: "a", Name: "A", Type: TaskNode, Agent: &mockAgent{name: "A", response: "a"}})
	_ = wf.AddNode(&WorkflowNode{ID: "b", Name: "B", Type: TaskNode, Agent: &mockAgent{name: "B", response: "b"}})
	_ = wf.AddTransition(&Transition{From: "a", To: "b"})
	_ = wf.AddTransition(&Transition{From: "b", To: "a"})
	_ = wf.SetStartNode("a")

	result, err := wf.Execute(map[string]any{})
	if err == nil {
		t.Fatalf("Execute error = nil, want max steps error")
	}
	if !errors.Is(err, stategraph.ErrMaxStepsExceeded) {
		t.Fatalf("error = %v, want ErrMaxStepsExceeded", err)
	}
	if result.Status != WfStatusFailed {
		t.Fatalf("status = %s, want failed", result.Status)
	}
}

func TestWorkflowGraph_PauseResumeAtNodeBoundary(t *testing.T) {
	ready := make(chan struct{})
	release := make(chan struct{})

	wf := NewWorkflowExecution(WorkflowConfig{
		Type:    LinearWorkflow,
		Name:    "test-pause-resume",
		Timeout: 10 * time.Second,
	})

	_ = wf.AddNode(&WorkflowNode{
		ID:    "blocking",
		Name:  "阻塞节点",
		Type:  TaskNode,
		Agent: &mockAgent{name: "Blocking"},
		Config: &NodeConfig{CustomLogic: func(_ context.Context, _ map[string]any) (map[string]any, error) {
			close(ready)
			<-release
			return map[string]any{"step": "one"}, nil
		}},
	})
	_ = wf.AddNode(&WorkflowNode{ID: "after", Name: "后续节点", Type: TaskNode, Agent: &mockAgent{name: "After", response: "done"}})
	_ = wf.AddTransition(&Transition{From: "blocking", To: "after"})
	_ = wf.SetStartNode("blocking")

	done := make(chan struct{})
	var (
		result *WorkflowResult
		err    error
	)
	go func() {
		defer close(done)
		result, err = wf.Execute(map[string]any{})
	}()

	<-ready
	wf.Pause()
	if status := wf.GetStatus(); status != WfStatusPaused {
		t.Fatalf("status after Pause = %s, want paused", status)
	}

	close(release)

	// 节点完成后应停在 checkPause（未 Resume 前不得跑完）。
	select {
	case <-done:
		t.Fatalf("workflow finished while paused")
	case <-time.After(100 * time.Millisecond):
	}

	if err := wf.Resume(); err != nil {
		t.Fatalf("Resume error: %v", err)
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("workflow did not finish after Resume")
	}

	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.Status != WfStatusCompleted {
		t.Fatalf("status = %s, want completed", result.Status)
	}
	if len(result.PathTaken) != 2 || result.PathTaken[0] != "blocking" || result.PathTaken[1] != "after" {
		t.Fatalf("path = %v, want [blocking after]", result.PathTaken)
	}
}

func TestWorkflowGraph_StateNotSerializable(t *testing.T) {
	t.Run("initial input", func(t *testing.T) {
		wf := NewWorkflowExecution(WorkflowConfig{Type: LinearWorkflow, Name: "test-serialize-input"})
		_ = wf.AddNode(&WorkflowNode{ID: "n", Name: "n", Type: TaskNode, Agent: &mockAgent{name: "N"}})
		_ = wf.SetStartNode("n")

		_, err := wf.Execute(map[string]any{"bad": make(chan int)})
		if !errors.Is(err, ErrStateNotSerializable) {
			t.Fatalf("error = %v, want ErrStateNotSerializable", err)
		}
	})

	t.Run("node output", func(t *testing.T) {
		wf := NewWorkflowExecution(WorkflowConfig{Type: LinearWorkflow, Name: "test-serialize-output"})
		_ = wf.AddNode(&WorkflowNode{
			ID: "n", Name: "n", Type: TaskNode,
			Agent: &mockAgent{name: "N"},
			Config: &NodeConfig{CustomLogic: func(context.Context, map[string]any) (map[string]any, error) {
				return map[string]any{"fn": func() {}}, nil
			}},
		})
		_ = wf.SetStartNode("n")

		result, err := wf.Execute(map[string]any{})
		if !errors.Is(err, ErrStateNotSerializable) {
			t.Fatalf("error = %v, want ErrStateNotSerializable", err)
		}
		if result.Status != WfStatusFailed {
			t.Fatalf("status = %s, want failed", result.Status)
		}
	})
}

func TestWorkflowGraph_CancelInterruptsRunningNode(t *testing.T) {
	entered := make(chan struct{})

	wf := NewWorkflowExecution(WorkflowConfig{
		Type:    LinearWorkflow,
		Name:    "test-cancel",
		Timeout: 10 * time.Second,
	})

	_ = wf.AddNode(&WorkflowNode{
		ID:    "wait",
		Name:  "等待取消",
		Type:  TaskNode,
		Agent: &mockAgent{name: "Wait"},
		Config: &NodeConfig{CustomLogic: func(ctx context.Context, _ map[string]any) (map[string]any, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		}},
	})
	_ = wf.SetStartNode("wait")

	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		_, err = wf.Execute(map[string]any{})
	}()

	<-entered
	wf.Cancel()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("workflow did not stop after Cancel")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	// 原实现：Cancel 先把状态置为 cancelled，Execute 收尾时因 err != nil 覆盖为 failed。
	if status := wf.GetStatus(); status != WfStatusFailed {
		t.Fatalf("status = %s, want failed", status)
	}
}

func TestWorkflowGraph_StateMachineMaxIterationsError(t *testing.T) {
	wf := NewWorkflowExecution(WorkflowConfig{
		Type:          StateMachine,
		Name:          "test-sm-limit",
		MaxIterations: 2,
	})

	_ = wf.AddNode(&WorkflowNode{ID: "s", Name: "自旋状态", Type: TaskNode, Agent: &mockAgent{name: "S", response: "tick"}})
	_ = wf.AddTransition(&Transition{From: "s", To: "s"})
	_ = wf.SetStartNode("s")

	result, err := wf.Execute(map[string]any{})
	if err == nil {
		t.Fatalf("Execute error = nil, want state machine max iterations error")
	}
	if !strings.Contains(err.Error(), "state machine exceeded max iterations (2)") {
		t.Fatalf("error = %v, want preserved state machine max iterations message", err)
	}
	if result.Status != WfStatusFailed {
		t.Fatalf("status = %s, want failed", result.Status)
	}
	if len(result.Records) != 2 {
		t.Fatalf("records = %d, want 2", len(result.Records))
	}
}

func TestWorkflowGraph_ParallelBranchesRunConcurrently(t *testing.T) {
	barrier := make(chan struct{})
	var (
		mu      sync.Mutex
		arrived int
	)
	branchLogic := func(name string) func(context.Context, map[string]any) (map[string]any, error) {
		return func(context.Context, map[string]any) (map[string]any, error) {
			mu.Lock()
			arrived++
			if arrived == 2 {
				close(barrier)
			}
			mu.Unlock()

			select {
			case <-barrier:
				return map[string]any{"who": name}, nil
			case <-time.After(2 * time.Second):
				return nil, errors.New("branches did not run concurrently")
			}
		}
	}

	wf := NewWorkflowExecution(WorkflowConfig{Type: ParallelForkJoin, Name: "test-parallel-concurrent"})
	_ = wf.AddNode(&WorkflowNode{ID: "fork", Name: "分叉", Type: ParallelNode})
	_ = wf.AddNode(&WorkflowNode{
		ID: "a", Name: "A", Type: TaskNode, Agent: &mockAgent{name: "A"},
		Config: &NodeConfig{CustomLogic: branchLogic("a")},
	})
	_ = wf.AddNode(&WorkflowNode{
		ID: "b", Name: "B", Type: TaskNode, Agent: &mockAgent{name: "B"},
		Config: &NodeConfig{CustomLogic: branchLogic("b")},
	})
	_ = wf.AddTransition(&Transition{From: "fork", To: "a"})
	_ = wf.AddTransition(&Transition{From: "fork", To: "b"})
	_ = wf.SetStartNode("fork")

	result, err := wf.Execute(map[string]any{})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.Status != WfStatusCompleted {
		t.Fatalf("status = %s, want completed", result.Status)
	}
	// 状态图扇出的合并结果以分支前缀区分，与执行完成顺序无关。
	if _, ok := result.Output["a_who"]; !ok {
		t.Fatalf("missing a_who in output: %v", result.Output)
	}
	if _, ok := result.Output["b_who"]; !ok {
		t.Fatalf("missing b_who in output: %v", result.Output)
	}
}
