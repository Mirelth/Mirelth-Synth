package pool

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestDefaultTenantQuota_AllowsTasks(t *testing.T) {
	q := DefaultTenantQuota()
	if q.Burst <= 0 {
		t.Fatalf("DefaultTenantQuota().Burst = %d, want > 0", q.Burst)
	}

	p := NewPool(PoolConfig{MaxConcurrency: 2})
	defer p.Close()
	p.SetModel(fakeProvider{})
	p.EnableTenantRegistry(NewTenantRegistry(nil, q))

	res, err := p.SubmitForTenant(context.Background(), "tenant-a", TaskConfig{
		ID:     "t-default-quota-1",
		Title:  "ok",
		Prompt: "hi",
	})
	if err != nil {
		t.Fatalf("SubmitForTenant with DefaultTenantQuota failed: %v", err)
	}
	if res == nil || res.Status != PoolTaskCompleted {
		t.Fatalf("unexpected task result: %+v", res)
	}

	// 手动构造仅设 MaxTasksPerMinute 的 TenantQuota 也应有默认 Burst 兜底
	entry := NewTenantEntry(TenantQuota{MaxConcurrency: 2, MaxTasksPerMinute: 60})
	if err := entry.tryAcquire(time.Now()); err != nil {
		t.Fatalf("NewTenantEntry without explicit Burst should allow first task, got: %v", err)
	}
	entry.release()
}

func TestPool_ConcurrentDispatchAndClose(t *testing.T) {
	for iter := 0; iter < 5; iter++ {
		p := NewPool(PoolConfig{MaxConcurrency: 4})
		p.SetModel(fakeProvider{})

		var wg sync.WaitGroup
		for g := 0; g < 6; g++ {
			wg.Add(1)
			go func(gid int) {
				defer wg.Done()
				for k := 0; k < 3; k++ {
					_, _ = p.Dispatch(context.Background(), []TaskConfig{
						{ID: fmt.Sprintf("it-%d-g-%d-k-%d-a", iter, gid, k), Title: "a", Prompt: "a"},
						{ID: fmt.Sprintf("it-%d-g-%d-k-%d-b", iter, gid, k), Title: "b", Prompt: "b"},
					})
				}
			}(g)
		}

		time.Sleep(2 * time.Millisecond)
		p.Close()
		wg.Wait()
	}
}
