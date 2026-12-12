package synth

import (
	"context"
	"errors"
	"testing"
)

// publicState 是 pkg 层 StateGraph 用例的状态类型。
type publicState struct {
	Steps []string `json:"steps"`
}

func appendPublicStep(s publicState, node string) publicState {
	steps := make([]string, 0, len(s.Steps)+1)
	steps = append(steps, s.Steps...)
	steps = append(steps, node)
	s.Steps = steps
	return s
}

func TestStateGraphPublicAPIDurableHITL(t *testing.T) {
	store, err := InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := NewStateGraph[publicState]("public-graph").
		AddNode("plan", func(_ context.Context, s publicState) (publicState, error) {
			return appendPublicStep(s, "plan"), nil
		}).
		AddNode("deploy", func(ctx context.Context, s publicState) (publicState, error) {
			d, ok := StateGraphDecisionFromContext(ctx, "deploy")
			if !ok {
				return s, NewStateGraphInterrupt("tool_confirm", "高危工具需要审批").WithTool("kubectl")
			}
			if !d.Approved {
				return s, errors.New("rejected")
			}
			return appendPublicStep(s, "deploy"), nil
		}).
		AddEdge("plan", "deploy").
		SetEntry("plan").
		WithCheckpointStore(store)

	res, err := g.Run(context.Background(), "run-public", publicState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !res.Interrupted() {
		t.Fatalf("Status = %q, want interrupted", res.Status)
	}
	pending := res.PendingInterrupt()
	if pending == nil || pending.Node != "deploy" || pending.Tool != "kubectl" {
		t.Fatalf("pending = %+v", pending)
	}

	event := StateGraphInterruptEvent(*pending)
	if event.Type != AGUIEventStateGraphInterrupt {
		t.Fatalf("event.Type = %q", event.Type)
	}
	if event.RunID != "run-public" || event.StepName != "deploy" || event.MessageID != pending.CheckpointID {
		t.Fatalf("event = %+v", event)
	}
	if event.ThreadID != "run-public" || event.ToolCallName != "kubectl" {
		t.Fatalf("event = %+v", event)
	}

	done, err := g.Resume(context.Background(), pending.CheckpointID, StateGraphDecision{Approved: true})
	if err != nil {
		t.Fatalf("Resume() error = %v", err)
	}
	if done.Status != StateGraphStatusCompleted {
		t.Fatalf("Status = %q, want completed", done.Status)
	}
	if len(done.State.Steps) != 2 || done.State.Steps[1] != "deploy" {
		t.Fatalf("Steps = %v", done.State.Steps)
	}
}

func TestStateGraphPublicForkAndCheckpoints(t *testing.T) {
	store, err := InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := NewStateGraph[publicState]("public-linear").
		AddNode("a", func(_ context.Context, s publicState) (publicState, error) {
			return appendPublicStep(s, "a"), nil
		}).
		AddNode("b", func(_ context.Context, s publicState) (publicState, error) {
			return appendPublicStep(s, "b"), nil
		}).
		AddEdge("a", "b").
		SetEntry("a").
		WithCheckpointStore(store)

	res, err := g.Run(context.Background(), "run-public-fork", publicState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	history, err := g.Checkpoints(context.Background(), "run-public-fork")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}
	if len(history) != 3 {
		t.Fatalf("history = %+v", history)
	}
	if history[2].ID != res.CheckpointID {
		t.Fatalf("terminal checkpoint mismatch")
	}

	forked, err := g.Fork(context.Background(), history[1].ID, "run-public-fork-b")
	if err != nil {
		t.Fatalf("Fork() error = %v", err)
	}
	if len(forked.State.Steps) != 2 || forked.State.Steps[0] != "a" {
		t.Fatalf("forked Steps = %v", forked.State.Steps)
	}
}
