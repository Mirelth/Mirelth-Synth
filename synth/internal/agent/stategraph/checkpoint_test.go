package stategraph

import (
	"context"
	"errors"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/persist"
)

func TestCheckpointsListHistoryInSequenceOrder(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := New[testState]("linear").
		AddNode("a", startNode("a")).
		AddNode("b", startNode("b")).
		AddNode("c", startNode("c")).
		AddEdge("a", "b").AddEdge("b", "c").
		SetEntry("a").
		WithCheckpointStore(store)
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-history", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	infos, err := g.Checkpoints(context.Background(), "run-history")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}
	// 入口 + 每个超步边界 + 完成，共 4 个。
	if len(infos) != 4 {
		t.Fatalf("len(infos) = %d, want 4 (%+v)", len(infos), infos)
	}
	for i, info := range infos {
		if info.Seq != i {
			t.Fatalf("infos[%d].Seq = %d, want %d", i, info.Seq, i)
		}
		if info.RunID != "run-history" {
			t.Fatalf("RunID = %q", info.RunID)
		}
		if info.ID == "" {
			t.Fatalf("infos[%d].ID empty", i)
		}
		if i > 0 && info.ID == infos[i-1].ID {
			t.Fatalf("infos[%d].ID = %q not unique", i, info.ID)
		}
	}
	if infos[3].Status != RunStatusCompleted {
		t.Fatalf("last Status = %q, want completed", infos[3].Status)
	}
	if infos[3].ID != res.CheckpointID {
		t.Fatalf("last ID = %q, result CheckpointID = %q", infos[3].ID, res.CheckpointID)
	}
	if !equalStrings(infos[1].Frontier, []string{"b"}) {
		t.Fatalf("infos[1].Frontier = %v, want [b]", infos[1].Frontier)
	}
}

func TestCheckpointsIgnoresForeignRowsAndEmptyRun(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	// 同一 session 下的非 StateGraph 行（无 GraphState）必须被跳过。
	if err := store.Save(context.Background(), &persist.AgentState{
		AgentID: "other-agent", SessionID: "run-foreign", Status: "running",
	}); err != nil {
		t.Fatalf("Save foreign: %v", err)
	}

	g := New[testState]("g").AddNode("a", startNode("a")).SetEntry("a").WithCheckpointStore(store)
	infos, err := g.Checkpoints(context.Background(), "run-foreign")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}
	if len(infos) != 0 {
		t.Fatalf("infos = %+v, want empty", infos)
	}
	infos, err = g.Checkpoints(context.Background(), "run-absent")
	if err != nil || len(infos) != 0 {
		t.Fatalf("absent run: infos=%+v err=%v", infos, err)
	}
}

// ===== Time-Travel：Fork 回放 =====

func TestForkFromIntermediateCheckpointReplaysInNewRun(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	build := func() *Graph[testState] {
		return New[testState]("linear").
			AddNode("a", startNode("a")).
			AddNode("b", startNode("b")).
			AddNode("c", startNode("c")).
			AddEdge("a", "b").AddEdge("b", "c").
			SetEntry("a").
			WithCheckpointStore(store)
	}
	g := build()
	mustValidate(t, g)

	original, err := g.Run(context.Background(), "run-origin", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	before, err := g.Checkpoints(context.Background(), "run-origin")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}

	// 从 a 执行完、b 待执行的 checkpoint 分叉。
	from := before[1]
	if !equalStrings(from.Frontier, []string{"b"}) {
		t.Fatalf("source frontier = %v", from.Frontier)
	}
	forked, err := g.Fork(context.Background(), from.ID, "run-fork")
	if err != nil {
		t.Fatalf("Fork() error = %v", err)
	}
	if forked.Status != RunStatusCompleted {
		t.Fatalf("forked Status = %q, want completed", forked.Status)
	}
	if !equalStrings(forked.State.Steps, []string{"a", "b", "c"}) {
		t.Fatalf("forked Steps = %v", forked.State.Steps)
	}
	if forked.RunID != "run-fork" {
		t.Fatalf("forked RunID = %q", forked.RunID)
	}
	if !equalStrings(forked.Executed, []string{"b", "c"}) {
		t.Fatalf("forked Executed = %v, want replay from b", forked.Executed)
	}

	// 原 run 的 checkpoint 历史不新增、不改写。
	after, err := g.Checkpoints(context.Background(), "run-origin")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("original history changed: before=%d after=%d", len(before), len(after))
	}
	for i := range before {
		if before[i].ID != after[i].ID || before[i].Status != after[i].Status {
			t.Fatalf("original checkpoint[%d] changed: %+v -> %+v", i, before[i], after[i])
		}
	}
	if original.CheckpointID != after[len(after)-1].ID {
		t.Fatalf("original terminal checkpoint changed")
	}

	// fork 自己的历史必须从头记录并标记来源。
	history, err := g.Checkpoints(context.Background(), "run-fork")
	if err != nil {
		t.Fatalf("fork Checkpoints() error = %v", err)
	}
	if len(history) == 0 || history[0].ForkedFrom != from.ID {
		t.Fatalf("forked history = %+v", history)
	}
}

func TestForkFromInterruptedCheckpointKeepsApprovalPending(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := newInterruptGraph().WithCheckpointStore(store)
	mustValidate(t, g)

	original, err := g.Run(context.Background(), "run-origin-hitl", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	forked, err := g.Fork(context.Background(), original.CheckpointID, "run-fork-hitl")
	if err != nil {
		t.Fatalf("Fork() error = %v", err)
	}
	if forked.Status != RunStatusInterrupted {
		t.Fatalf("forked Status = %q, want interrupted", forked.Status)
	}
	if forked.CheckpointID == original.CheckpointID {
		t.Fatal("fork reused original checkpoint id")
	}
	if forked.PendingInterrupt() == nil || forked.PendingInterrupt().Node != "deploy" {
		t.Fatalf("forked pending = %+v", forked.Pending)
	}
	if forked.PendingInterrupt().CheckpointID != forked.CheckpointID {
		t.Fatalf("pending checkpoint = %q, want %q", forked.PendingInterrupt().CheckpointID, forked.CheckpointID)
	}

	// 批准 fork，原 run 仍保持 interrupted（不受影响）。
	done, err := g.Resume(context.Background(), forked.CheckpointID, Decision{Approved: true})
	if err != nil {
		t.Fatalf("Resume(fork) error = %v", err)
	}
	if done.Status != RunStatusCompleted {
		t.Fatalf("fork Status = %q, want completed", done.Status)
	}
	origin, err := store.Load(context.Background(), original.CheckpointID)
	if err != nil {
		t.Fatalf("Load(origin) error = %v", err)
	}
	if origin.Status != string(RunStatusInterrupted) {
		t.Fatalf("origin status = %q, want interrupted", origin.Status)
	}
}

func TestForkValidation(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := New[testState]("g").AddNode("a", startNode("a")).SetEntry("a").WithCheckpointStore(store)
	mustValidate(t, g)
	res, err := g.Run(context.Background(), "run-fork-val", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if _, err := g.Fork(context.Background(), res.CheckpointID, ""); !errors.Is(err, ErrRunIDEmpty) {
		t.Fatalf("empty run id error = %v", err)
	}
	if _, err := g.Fork(context.Background(), res.CheckpointID, "run-fork-val"); !errors.Is(err, ErrForkSameRun) {
		t.Fatalf("same run error = %v", err)
	}
	if _, err := g.Fork(context.Background(), "missing-checkpoint", "run-x"); !errors.Is(err, persist.ErrCheckpointNotFound) {
		t.Fatalf("missing checkpoint error = %v", err)
	}

	noStore := New[testState]("g").AddNode("a", startNode("a")).SetEntry("a")
	if _, err := noStore.Fork(context.Background(), res.CheckpointID, "run-y"); !errors.Is(err, ErrCheckpointStoreRequired) {
		t.Fatalf("no store error = %v", err)
	}
}

func TestResumeOnForkedRunContinuesOwnLineage(t *testing.T) {
	store, err := persist.InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	g := newInterruptGraph().WithCheckpointStore(store)
	mustValidate(t, g)

	original, err := g.Run(context.Background(), "run-origin-2", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	forked, err := g.Fork(context.Background(), original.CheckpointID, "run-fork-2")
	if err != nil {
		t.Fatalf("Fork() error = %v", err)
	}
	done, err := g.Resume(context.Background(), forked.CheckpointID, Decision{Approved: true})
	if err != nil {
		t.Fatalf("Resume() error = %v", err)
	}
	if done.RunID != "run-fork-2" {
		t.Fatalf("RunID = %q", done.RunID)
	}
	history, err := g.Checkpoints(context.Background(), "run-fork-2")
	if err != nil {
		t.Fatalf("Checkpoints() error = %v", err)
	}
	if len(history) < 2 {
		t.Fatalf("fork history = %+v", history)
	}
	origin, err := g.Checkpoints(context.Background(), "run-origin-2")
	if err != nil {
		t.Fatalf("origin Checkpoints() error = %v", err)
	}
	if len(origin) != 3 {
		t.Fatalf("origin history = %+v, want untouched (entry + plan + interrupt)", origin)
	}
	if origin[len(origin)-1].Status != RunStatusInterrupted {
		t.Fatalf("origin last status = %q", origin[len(origin)-1].Status)
	}
}
