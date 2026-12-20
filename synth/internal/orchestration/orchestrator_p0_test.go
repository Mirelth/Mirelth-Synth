package orchestration

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent"
)

type errAgent struct {
	name string
	err  error
	wait time.Duration
}

func (a *errAgent) Run(ctx context.Context, _ agent.Message) (*agent.Response, error) {
	if a.wait > 0 {
		select {
		case <-time.After(a.wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if a.err != nil {
		return nil, a.err
	}
	return &agent.Response{Content: "ok"}, nil
}

func (a *errAgent) StreamRun(_ context.Context, _ agent.Message) (<-chan agent.StreamEvent, error) {
	ch := make(chan agent.StreamEvent)
	close(ch)
	return ch, nil
}
func (a *errAgent) Stop()                   {}
func (a *errAgent) Stats() agent.AgentStats { return agent.AgentStats{} }
func (a *errAgent) Name() string            { return a.name }

func TestOrchestrator_Execute_ErrorNotClobbered(t *testing.T) {
	orch := NewOrchestrator(OrchestratorConfig{
		Name: "err-orch",
		Mode: SequentialMode,
	})
	_ = orch.AddStep(&AgentStep{
		ID:    "s1",
		Name:  "fail-step",
		Agent: &errAgent{name: "fail", err: errors.New("boom")},
	})

	res, err := orch.Execute(context.Background(), map[string]any{})
	if err == nil {
		t.Fatalf("Execute() err = nil, want non-nil")
	}
	if res == nil || res.Error == nil {
		t.Fatalf("Execute() result.Error = nil, want non-nil (res=%+v)", res)
	}
}

func TestOrchestrator_Execute_TimeoutApplied(t *testing.T) {
	orch := NewOrchestrator(OrchestratorConfig{
		Name:    "timeout-orch",
		Mode:    SequentialMode,
		Timeout: 30 * time.Millisecond,
	})
	_ = orch.AddStep(&AgentStep{
		ID:    "s1",
		Name:  "slow-step",
		Agent: &errAgent{name: "slow", wait: 500 * time.Millisecond},
	})

	start := time.Now()
	_, err := orch.Execute(context.Background(), map[string]any{})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("Execute() expected timeout error, got nil")
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("Execute() took %v, expected <= 300ms timeout cancellation", elapsed)
	}
}

func TestOrchestrator_ConcurrentAddStepAndExport(t *testing.T) {
	orch := NewOrchestrator(OrchestratorConfig{
		Name: "race-orch",
		Mode: SequentialMode,
	})
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_ = orch.AddStep(&AgentStep{
				ID:    fmt.Sprintf("step-%d", idx),
				Name:  "ok",
				Agent: &errAgent{name: "ok"},
			})
			_, _ = orch.Export()
		}(i)
	}
	wg.Wait()
}
