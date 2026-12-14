package persist

import (
	"context"
	"testing"
	"time"
)

func TestDistributedCheckpointStore_DeleteFailsWithoutDeletingWhenLockHeld(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	base, err := InMemoryCheckpointStore()
	if err != nil {
		t.Fatal(err)
	}
	coordA, err := NewFSCoordinator(dir, "node-a", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	coordB, err := NewFSCoordinator(dir, "node-b", time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	dA := NewDistributedCheckpointStore(base, coordA, "node-a")
	dB := NewDistributedCheckpointStore(base, coordB, "node-b")

	if err := dA.Save(ctx, sampleState("agent-lock", "s1")); err != nil {
		t.Fatalf("dA.Save: %v", err)
	}

	// node-b 在 node-a 持锁期间调用 Delete 必须返回错误，且不能删除底层检查点
	if err := dB.Delete(ctx, "agent-lock"); err == nil {
		t.Fatalf("dB.Delete expected lock error, got nil")
	}
	if _, err := base.Load(ctx, "agent-lock"); err != nil {
		t.Fatalf("underlying checkpoint was deleted despite lock held: %v", err)
	}
}
