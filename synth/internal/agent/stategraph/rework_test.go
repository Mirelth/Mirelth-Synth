package stategraph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/persist"
)

// approvalStage 构造一个需要定向审批的节点：无决定时中断，有决定时按批准/拒绝返回。
func approvalStage(name string) NodeFunc[testState] {
	return func(ctx context.Context, s testState) (testState, error) {
		d, ok := DecisionFromContext(ctx, name)
		if !ok {
			return s, NewInterrupt("tool_confirm", name+" 需要审批").WithTool(name)
		}
		if !d.Approved {
			return s, fmt.Errorf("%s rejected: %w", name, errDenied)
		}
		s = appendStep(s, name)
		s.Count++
		return s, nil
	}
}

// concurrentApprovalGraph：root 扇出到 a、b，两个节点都要求审批。
func concurrentApprovalGraph(store persist.CheckpointStore) *Graph[testState] {
	return New[testState]("concurrent-approval").
		AddNode("root", startNode("root")).
		AddNode("a", approvalStage("a")).
		AddNode("b", approvalStage("b")).
		AddEdge("root", "a").AddEdge("root", "b").
		SetEntry("root").
		WithMerge(func(base testState, branches []NodeResult[testState]) (testState, error) {
			out := base
			for _, b := range branches {
				out.Steps = append(out.Steps, b.Node)
				out.Count += b.State.Count
			}
			return out, nil
		}).
		WithCheckpointStore(store)
}

// P2-1 回归：单节点原地修改状态后中断，落盘的必须是超步前快照。
func TestInterruptCheckpointKeepsPreSuperstepState(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := New[testState]("snapshot").
		AddNode("mutate", func(_ context.Context, s testState) (testState, error) {
			s.Steps[0] = "LEAKED"
			s.Count = 99
			return s, NewInterrupt("custom", "mutated before interrupt")
		}).
		SetEntry("mutate").
		WithCheckpointStore(store)
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-snapshot", testState{Steps: []string{"orig"}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.Status != RunStatusInterrupted {
		t.Fatalf("Status = %q, want interrupted", res.Status)
	}
	if !equalStrings(res.State.Steps, []string{"orig"}) || res.State.Count != 0 {
		t.Fatalf("返回状态被原地修改污染: %+v", res.State)
	}

	loaded, err := store.Load(context.Background(), res.CheckpointID)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	var payload checkpointPayload
	if err := json.Unmarshal(loaded.GraphState, &payload); err != nil {
		t.Fatalf("decode GraphState: %v", err)
	}
	var graphState testState
	if err := json.Unmarshal(payload.State, &graphState); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if !equalStrings(graphState.Steps, []string{"orig"}) || graphState.Count != 0 {
		t.Fatalf("checkpoint GraphState 被超步内修改污染: %+v", graphState)
	}
}

// P2-2：a、b 同时中断后，分两次定向批准必须收敛到 completed。
func TestConcurrentInterruptsConvergeWithTargetedDecisions(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := concurrentApprovalGraph(store)
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-targeted", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.Status != RunStatusInterrupted || len(res.Pending) != 2 {
		t.Fatalf("res = %+v, want 2 pending", res)
	}
	if res.Pending[0].Node != "a" || res.Pending[1].Node != "b" {
		t.Fatalf("pending = %+v, want sorted [a b]", res.Pending)
	}

	// 只批准 a：b 仍 pending，a 的决定必须随 checkpoint 持久化。
	first, err := g.Resume(context.Background(), res.CheckpointID, Decision{Approved: true, Node: "a", Reason: "ok-a"})
	if err != nil {
		t.Fatalf("Resume(a) error = %v", err)
	}
	if first.Status != RunStatusInterrupted {
		t.Fatalf("first Status = %q, want interrupted", first.Status)
	}
	if p := first.PendingInterrupt(); p == nil || p.Node != "b" {
		t.Fatalf("pending after approving a = %+v", first.Pending)
	}
	if !equalStrings(first.State.Steps, []string{"root"}) {
		t.Fatalf("中断超步不应合并已成功分支: %v", first.State.Steps)
	}
	infos, err := g.Checkpoints(context.Background(), "run-targeted")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}
	last := infos[len(infos)-1]
	if last.Status != RunStatusInterrupted || len(last.Committed) != 1 {
		t.Fatalf("last checkpoint = %+v, want committed {a}", last)
	}
	if d, ok := last.Committed["a"]; !ok || !d.Approved || d.Reason != "ok-a" {
		t.Fatalf("Committed[a] = %+v, want approved ok-a", last.Committed["a"])
	}

	// 再批准 b：a 的已批准决定从 checkpoint 注入，必须完成而不是 ping-pong。
	done, err := g.Resume(context.Background(), first.CheckpointID, Decision{Approved: true, Node: "b"})
	if err != nil {
		t.Fatalf("Resume(b) error = %v", err)
	}
	if done.Status != RunStatusCompleted {
		t.Fatalf("second Status = %q, want completed (pending=%+v)", done.Status, done.Pending)
	}
	if !equalStrings(done.State.Steps, []string{"root", "a", "b"}) || done.State.Count != 2 {
		t.Fatalf("done.State = %+v", done.State)
	}
}

// P2-2 批量入口：一次提交 a、b 两个方向决定，直接完成。
func TestResumeDecisionsBatchCompletesConcurrentInterrupts(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := concurrentApprovalGraph(store)
	mustValidate(t, g)
	res, err := g.Run(context.Background(), "run-batch", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	done, err := g.ResumeDecisions(context.Background(), res.CheckpointID, []Decision{
		{Approved: true, Node: "a"},
		{Approved: true, Node: "b"},
	})
	if err != nil {
		t.Fatalf("ResumeDecisions() error = %v", err)
	}
	if done.Status != RunStatusCompleted || done.Steps != 5 {
		t.Fatalf("done = %+v, want completed with steps=5", done)
	}
	if !equalStrings(done.State.Steps, []string{"root", "a", "b"}) {
		t.Fatalf("Steps = %v", done.State.Steps)
	}

	// 指向非 pending 节点的定向决定必须是显式错误，而非静默忽略。
	res2, err := g.Run(context.Background(), "run-batch-2", testState{})
	if err != nil {
		t.Fatalf("Run() #2 error = %v", err)
	}
	if _, err := g.ResumeDecisions(context.Background(), res2.CheckpointID, []Decision{{Approved: true, Node: "zzz"}}); !errors.Is(err, ErrDecisionNodeNotPending) {
		t.Fatalf("ResumeDecisions(zzz) error = %v, want ErrDecisionNodeNotPending", err)
	}
}

// Fork 必须拒绝已有历史的 newRunID，避免 INSERT OR REPLACE 覆盖/混淆历史。
func TestForkRejectsExistingRunHistory(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := New[testState]("linear").
		AddNode("a", startNode("a")).
		AddNode("b", startNode("b")).
		AddEdge("a", "b").
		SetEntry("a").
		WithCheckpointStore(store)
	mustValidate(t, g)
	if _, err := g.Run(context.Background(), "run-origin-dup", testState{}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	infos, err := g.Checkpoints(context.Background(), "run-origin-dup")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}

	if _, err := g.Fork(context.Background(), infos[0].ID, "run-fork-dup"); err != nil {
		t.Fatalf("first Fork() error = %v", err)
	}
	if _, err := g.Fork(context.Background(), infos[0].ID, "run-fork-dup"); !errors.Is(err, ErrForkRunExists) {
		t.Fatalf("second Fork() error = %v, want ErrForkRunExists", err)
	}
}

// completed 源 Fork：不执行任何节点，生成带 ForkedFrom 的终态 checkpoint。
func TestForkFromCompletedCheckpoint(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := New[testState]("linear").
		AddNode("a", startNode("a")).
		AddNode("b", startNode("b")).
		AddEdge("a", "b").
		SetEntry("a").
		WithCheckpointStore(store)
	mustValidate(t, g)

	origin, err := g.Run(context.Background(), "run-completed", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	forked, err := g.Fork(context.Background(), origin.CheckpointID, "run-completed-fork")
	if err != nil {
		t.Fatalf("Fork() error = %v", err)
	}
	if forked.Status != RunStatusCompleted {
		t.Fatalf("forked Status = %q", forked.Status)
	}
	if !equalStrings(forked.State.Steps, []string{"a", "b"}) {
		t.Fatalf("forked State = %+v", forked.State)
	}
	if len(forked.Executed) != 0 {
		t.Fatalf("completed fork Executed = %v, want empty (本 run 未执行节点)", forked.Executed)
	}
	infos, err := g.Checkpoints(context.Background(), "run-completed-fork")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}
	if len(infos) != 1 || infos[0].Status != RunStatusCompleted || infos[0].ForkedFrom != origin.CheckpointID {
		t.Fatalf("forked history = %+v", infos)
	}
}

// WithCheckpointStore 与 WithStepCheckpoints 的调用顺序不得影响语义。
func TestStepCheckpointsOptionIsOrderInsensitive(t *testing.T) {
	for name, build := range map[string]func(persist.CheckpointStore) *Graph[testState]{
		"store-then-option": func(store persist.CheckpointStore) *Graph[testState] {
			return newInterruptGraph().WithCheckpointStore(store).WithStepCheckpoints(false)
		},
		"option-then-store": func(store persist.CheckpointStore) *Graph[testState] {
			return newInterruptGraph().WithStepCheckpoints(false).WithCheckpointStore(store)
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, err := persist.InMemoryCheckpointStore()
			if err != nil {
				t.Fatalf("InMemoryCheckpointStore: %v", err)
			}
			defer store.Close()

			g := build(store)
			mustValidate(t, g)
			res, err := g.Run(context.Background(), "run-order-"+name, testState{})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			infos, err := g.Checkpoints(context.Background(), "run-order-"+name)
			if err != nil {
				t.Fatalf("Checkpoints() error = %v", err)
			}
			if len(infos) != 1 || infos[0].Status != RunStatusInterrupted {
				t.Fatalf("infos = %+v, want only interrupted checkpoint", infos)
			}
			if res.CheckpointID != infos[0].ID {
				t.Fatalf("CheckpointID = %q, want %q", res.CheckpointID, infos[0].ID)
			}
		})
	}
}

// WithPayload 构造时校验 JSON；引擎对直接赋值字段的非法 payload 也有兜底。
func TestWithPayloadValidatesJSON(t *testing.T) {
	intr, err := NewInterrupt("custom", "bad").WithPayload(json.RawMessage(`{"broken"`))
	if !errors.Is(err, ErrInvalidPayload) || intr != nil {
		t.Fatalf("invalid payload: intr=%v err=%v", intr, err)
	}
	ok, err := NewInterrupt("custom", "ok").WithPayload(json.RawMessage(`{"k":1}`))
	if err != nil || ok == nil || string(ok.Payload) != `{"k":1}` {
		t.Fatalf("valid payload: intr=%v err=%v", ok, err)
	}
	if _, err := NewInterrupt("custom", "empty").WithPayload(nil); err != nil {
		t.Fatalf("empty payload err = %v", err)
	}

	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := New[testState]("bad-payload").
		AddNode("bad", func(context.Context, testState) (testState, error) {
			// 绕过构造器直接赋值，引擎必须在落盘前拒绝。
			return testState{}, &Interrupt{Reason: "custom", Payload: json.RawMessage(`{`)}
		}).
		SetEntry("bad").
		WithCheckpointStore(store)
	mustValidate(t, g)
	if _, err := g.Run(context.Background(), "run-bad-payload", testState{}); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("Run() error = %v, want ErrInvalidPayload", err)
	}
}
