package dag

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/core"
)

type stubDAGAgent struct {
	name string
	out  string
}

func (a *stubDAGAgent) Run(_ context.Context, _ core.Message) (*core.Response, error) {
	return &core.Response{Content: a.out}, nil
}
func (a *stubDAGAgent) StreamRun(_ context.Context, _ core.Message) (<-chan core.StreamEvent, error) {
	ch := make(chan core.StreamEvent)
	close(ch)
	return ch, nil
}
func (a *stubDAGAgent) Stop()                  {}
func (a *stubDAGAgent) Stats() core.AgentStats { return core.AgentStats{} }
func (a *stubDAGAgent) Name() string           { return a.name }

func TestDAGWorkflow_StateGraphCarriesRealMergedState(t *testing.T) {
	wf := NewDAGWorkflow()
	_ = wf.AddNode(&DAGNode{ID: "a", Agent: &stubDAGAgent{name: "a", out: "out-a"}})
	_ = wf.AddNode(&DAGNode{ID: "b", Agent: &stubDAGAgent{name: "b", out: "out-b"}})
	_ = wf.AddNode(&DAGNode{ID: "join", Agent: &stubDAGAgent{name: "join", out: "out-join"}})
	_ = wf.AddEdge(DAGEdge{From: "a", To: "join"})
	_ = wf.AddEdge(DAGEdge{From: "b", To: "join"})

	r := &dagRun{
		workflow: wf,
		ctx:      context.Background(),
		input:    "go",
		nodes:    wf.nodes,
		edges:    wf.edges,
		in:       map[string][]int{"a": nil, "b": nil, "join": {0, 1}},
		out:      map[string][]int{"a": {0}, "b": {1}, "join": nil},
		active:   make([]bool, 2),
		result: &DAGResult{
			NodeResults: make(map[string]*DAGNodeResult, 3),
			TotalNodes:  3,
		},
	}

	runRes, err := r.compile("fanout").Run(context.Background(), "dag-real-state", dagState{
		Nodes: make(map[string]dagNodeSnapshot),
	})
	if err != nil {
		t.Fatalf("DAG StateGraph.Run failed: %v", err)
	}
	finalState := runRes.State
	if len(finalState.Nodes) != 3 || len(finalState.Order) != 3 {
		t.Fatalf("expected 3 merged nodes & order in dagState, got %+v", finalState)
	}
	if finalState.Nodes["a"].Output != "out-a" || finalState.Nodes["b"].Output != "out-b" || finalState.Nodes["join"].Output != "out-join" {
		t.Fatalf("unexpected node outputs in dagState: %+v", finalState.Nodes)
	}

	raw, err := json.Marshal(finalState)
	if err != nil {
		t.Fatalf("json.Marshal(dagState) failed: %v", err)
	}
	var rt dagState
	if err := json.Unmarshal(raw, &rt); err != nil {
		t.Fatalf("json.Unmarshal(dagState) failed: %v", err)
	}
	if len(rt.Nodes) != 3 {
		t.Fatalf("dagState JSON round-trip mismatch: %+v", rt)
	}
}
