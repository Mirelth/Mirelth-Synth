package stategraph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/persist"
)

// deployNode 模拟高危工具节点：未获得人工批准则中断。
func deployNode(approvedValue string) NodeFunc[testState] {
	return func(ctx context.Context, s testState) (testState, error) {
		if d, ok := DecisionFromContext(ctx, "deploy"); ok {
			if !d.Approved {
				return s, fmt.Errorf("deploy rejected: %s: %w", d.Reason, errDenied)
			}
			s = appendStep(s, "deploy")
			s.Value = approvedValue
			return s, nil
		}
		return s, NewInterrupt("tool_confirm", "高危工具需要人工审批").WithTool("kubectl")
	}
}

var errDenied = errors.New("denied by human")

func newInterruptGraph() *Graph[testState] {
	return New[testState]("deploy-graph").
		AddNode("plan", startNode("plan")).
		AddNode("deploy", deployNode("approved")).
		AddNode("notify", startNode("notify")).
		AddEdge("plan", "deploy").
		AddEdge("deploy", "notify").
		SetEntry("plan")
}

func TestRunInterruptPersistsCheckpointAndExposesPending(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	var notified []PendingInterrupt
	g := newInterruptGraph().
		WithCheckpointStore(store).
		WithOnInterrupt(func(p PendingInterrupt) { notified = append(notified, p) })
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-hitl", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.Status != RunStatusInterrupted {
		t.Fatalf("Status = %q, want interrupted", res.Status)
	}
	if !res.Interrupted() {
		t.Fatal("Interrupted() = false, want true")
	}
	p := res.PendingInterrupt()
	if p == nil {
		t.Fatal("PendingInterrupt() = nil")
	}
	if p.Node != "deploy" || p.Reason != "tool_confirm" || p.Tool != "kubectl" {
		t.Fatalf("pending = %+v", p)
	}
	if p.RunID != "run-hitl" || p.CheckpointID == "" || p.CheckpointID != res.CheckpointID {
		t.Fatalf("pending ids = run:%q checkpoint:%q result:%q", p.RunID, p.CheckpointID, res.CheckpointID)
	}
	if p.Seq != 2 {
		t.Fatalf("pending Seq = %d, want 2", p.Seq)
	}
	// 中断超步不应用任何分支状态：状态应停留在 plan 之后。
	if !equalStrings(res.State.Steps, []string{"plan"}) {
		t.Fatalf("interrupted State.Steps = %v, want [plan]", res.State.Steps)
	}
	if len(notified) != 1 || notified[0].Node != "deploy" {
		t.Fatalf("onInterrupt notified = %+v", notified)
	}

	// checkpoint 必须真的落盘。
	if _, err := store.Load(context.Background(), res.CheckpointID); err != nil {
		t.Fatalf("Load(%q) error = %v", res.CheckpointID, err)
	}
}

func TestResumeApprovedCompletesRun(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := newInterruptGraph().WithCheckpointStore(store)
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-resume", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	done, err := g.Resume(context.Background(), res.CheckpointID, Decision{Approved: true, Reason: "ok"})
	if err != nil {
		t.Fatalf("Resume() error = %v", err)
	}
	if done.Status != RunStatusCompleted {
		t.Fatalf("Status = %q, want completed", done.Status)
	}
	if !equalStrings(done.State.Steps, []string{"plan", "deploy", "notify"}) {
		t.Fatalf("Steps = %v", done.State.Steps)
	}
	if done.State.Value != "approved" {
		t.Fatalf("Value = %q, want approved", done.State.Value)
	}
	if done.RunID != "run-resume" {
		t.Fatalf("RunID = %q, want same run", done.RunID)
	}
	// 中断超步在 Resume 时完整重放（plan 1 + deploy 中断 1 + deploy 重放 1 + notify 1）。
	if done.Steps != 4 {
		t.Fatalf("Steps = %d, want 4", done.Steps)
	}
}

func TestResumeRejectedReturnsNodeError(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := newInterruptGraph().WithCheckpointStore(store)
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-reject", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	_, err = g.Resume(context.Background(), res.CheckpointID, Decision{Approved: false, Reason: "too risky"})
	if !errors.Is(err, errDenied) {
		t.Fatalf("Resume() error = %v, want errDenied", err)
	}
}

func TestResumeRequiresInterruptedCheckpoint(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := New[testState]("plain").
		AddNode("a", startNode("a")).
		SetEntry("a").
		WithCheckpointStore(store)
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-plain", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if _, err := g.Resume(context.Background(), res.CheckpointID, Decision{Approved: true}); !errors.Is(err, ErrResumeNotInterrupted) {
		t.Fatalf("Resume() error = %v, want ErrResumeNotInterrupted", err)
	}
}

func TestInterruptWithoutStoreFails(t *testing.T) {
	g := newInterruptGraph()
	mustValidate(t, g)

	_, err := g.Run(context.Background(), "run-nostore", testState{})
	if !errors.Is(err, ErrCheckpointStoreRequired) {
		t.Fatalf("Run() error = %v, want ErrCheckpointStoreRequired", err)
	}
}

func TestStepCheckpointsDisabledStillPersistsInterrupt(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := newInterruptGraph().WithCheckpointStore(store).WithStepCheckpoints(false)
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-no-steps", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.Status != RunStatusInterrupted {
		t.Fatalf("Status = %q, want interrupted", res.Status)
	}
	infos, err := g.Checkpoints(context.Background(), "run-no-steps")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}
	if len(infos) != 1 || infos[0].Status != RunStatusInterrupted {
		t.Fatalf("infos = %+v, want only the interrupted checkpoint", infos)
	}

	done, err := g.Resume(context.Background(), res.CheckpointID, Decision{Approved: true})
	if err != nil {
		t.Fatalf("Resume() error = %v", err)
	}
	if done.Status != RunStatusCompleted || done.CheckpointID == "" {
		t.Fatalf("done = %+v", done)
	}
	infos, err = g.Checkpoints(context.Background(), "run-no-steps")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}
	if len(infos) != 2 || infos[1].Status != RunStatusCompleted {
		t.Fatalf("infos = %+v, want interrupt + completed", infos)
	}
}

func TestResumeRejectsCheckpointFromAnotherGraph(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := newInterruptGraph().WithCheckpointStore(store)
	mustValidate(t, g)
	res, err := g.Run(context.Background(), "run-mismatch", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	other := newInterruptGraph().WithCheckpointStore(store)
	other.name = "another-graph"
	if _, err := other.Resume(context.Background(), res.CheckpointID, Decision{Approved: true}); !errors.Is(err, ErrGraphMismatch) {
		t.Fatalf("Resume() error = %v, want ErrGraphMismatch", err)
	}
}

func TestWrappedInterruptIsDetected(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := New[testState]("wrapped").
		AddNode("a", func(context.Context, testState) (testState, error) {
			intr, err := NewInterrupt("custom", "wrapped").WithPayload(json.RawMessage(`{"k":1}`))
			if err != nil {
				return testState{}, err
			}
			return testState{}, fmt.Errorf("node a: %w", intr)
		}).
		SetEntry("a").
		WithCheckpointStore(store)
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-wrapped", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.Status != RunStatusInterrupted || res.PendingInterrupt() == nil {
		t.Fatalf("result = %+v", res)
	}
	if string(res.PendingInterrupt().Payload) != `{"k":1}` {
		t.Fatalf("Payload = %s", res.PendingInterrupt().Payload)
	}
}

func TestInterruptAgainAfterResumeKeepsPending(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	// 节点第一次中断，第二次（收到决定后）再次中断，验证幂等重放。
	attempts := 0
	g := New[testState]("double").
		AddNode("gate", func(ctx context.Context, s testState) (testState, error) {
			attempts++
			if attempts < 3 {
				return s, NewInterrupt("tool_confirm", "again")
			}
			s = appendStep(s, "gate")
			return s, nil
		}).
		SetEntry("gate").
		WithCheckpointStore(store)
	mustValidate(t, g)

	first, err := g.Run(context.Background(), "run-double", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	second, err := g.Resume(context.Background(), first.CheckpointID, Decision{Approved: true})
	if err != nil {
		t.Fatalf("Resume() error = %v", err)
	}
	if second.Status != RunStatusInterrupted || second.CheckpointID == first.CheckpointID {
		t.Fatalf("second = %+v", second)
	}
	if !equalStrings(second.State.Steps, []string{}) {
		t.Fatalf("state polluted: %v", second.State.Steps)
	}
	third, err := g.Resume(context.Background(), second.CheckpointID, Decision{Approved: true})
	if err != nil {
		t.Fatalf("Resume() #2 error = %v", err)
	}
	if third.Status != RunStatusCompleted || !equalStrings(third.State.Steps, []string{"gate"}) {
		t.Fatalf("third = %+v", third)
	}
}

// ===== 端到端：中断 → 关闭 store 重开 → Resume 完成 =====

func TestDurableHITLSurvivesStoreRestart(t *testing.T) {
	dsn := "file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "graph.db"))

	store, err := persist.NewSQLiteCheckpointStore(dsn)
	if err != nil {
		t.Fatalf("NewSQLiteCheckpointStore: %v", err)
	}
	g := newInterruptGraph().WithCheckpointStore(store)
	mustValidate(t, g)

	interrupted, err := g.Run(context.Background(), "run-restart", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if interrupted.Status != RunStatusInterrupted {
		t.Fatalf("Status = %q, want interrupted", interrupted.Status)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	// 模拟进程重启：全新 store 与全新 graph（无任何内存状态）。
	reopened, err := persist.NewSQLiteCheckpointStore(dsn)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer reopened.Close()

	restarted := newInterruptGraph().WithCheckpointStore(reopened)
	mustValidate(t, restarted)

	infos, err := restarted.Checkpoints(context.Background(), "run-restart")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}
	if len(infos) == 0 || infos[len(infos)-1].ID != interrupted.CheckpointID {
		t.Fatalf("checkpoint history = %+v", infos)
	}

	done, err := restarted.Resume(context.Background(), interrupted.CheckpointID, Decision{Approved: true, Input: json.RawMessage(`{"operator":"alice"}`)})
	if err != nil {
		t.Fatalf("Resume() after restart error = %v", err)
	}
	if done.Status != RunStatusCompleted {
		t.Fatalf("Status = %q, want completed", done.Status)
	}
	if !equalStrings(done.State.Steps, []string{"plan", "deploy", "notify"}) {
		t.Fatalf("Steps = %v", done.State.Steps)
	}
}
