package orchestration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestPipeline_StateGraphCarriesRealState(t *testing.T) {
	p := NewPipeline(5 * time.Second)
	_ = p.AddStage(&Stage{
		Name:    "s1",
		Handler: func(_ context.Context, in string) (string, error) { return in + "-s1", nil },
	})
	_ = p.AddStage(&Stage{
		Name:    "s2",
		Handler: func(_ context.Context, in string) (string, error) { return in + "-s2", nil },
	})

	r := &pipelineRun{
		pipeline: p,
		ctx:      context.Background(),
		stages:   p.stages,
		input:    "init",
	}
	runRes, err := r.compile().Run(context.Background(), "pipeline-real-state", pipelineState{Input: "init"})
	if err != nil {
		t.Fatalf("StateGraph.Run failed: %v", err)
	}
	finalState := runRes.State
	if finalState.Input != "init-s1-s2" || len(finalState.Results) != 2 {
		t.Fatalf("unexpected pipelineState: %+v", finalState)
	}
	raw, err := json.Marshal(finalState)
	if err != nil {
		t.Fatalf("json.Marshal(pipelineState) failed: %v", err)
	}
	var roundTrip pipelineState
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatalf("json.Unmarshal(pipelineState) failed: %v", err)
	}
	if roundTrip.Input != finalState.Input || len(roundTrip.Results) != 2 {
		t.Fatalf("pipelineState JSON round-trip mismatch: %+v", roundTrip)
	}

	// 验证 ErrorAbort 时 state.Aborted=true 且条件边终止后续阶段
	pAbort := NewPipeline(5 * time.Second)
	_ = pAbort.AddStage(&Stage{
		Name:    "fail",
		OnError: ErrorAbort,
		Handler: func(context.Context, string) (string, error) { return "", errors.New("boom") },
	})
	_ = pAbort.AddStage(&Stage{
		Name:    "never",
		Handler: func(context.Context, string) (string, error) { return "should-not-run", nil },
	})
	rAbort := &pipelineRun{pipeline: pAbort, ctx: context.Background(), stages: pAbort.stages, input: "x"}
	abortRes, err := rAbort.compile().Run(context.Background(), "pipeline-abort-state", pipelineState{Input: "x"})
	if err != nil {
		t.Fatalf("StateGraph.Run failed: %v", err)
	}
	abortedState := abortRes.State
	if !abortedState.Aborted || len(abortedState.Results) != 1 || abortedState.ErrMsg == "" {
		t.Fatalf("expected abortedState with 1 result, got %+v", abortedState)
	}
}
