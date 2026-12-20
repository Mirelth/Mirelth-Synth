package stategraph

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// testState 是测试用状态：Steps 记录访问顺序，Count 记录累加值。
type testState struct {
	Steps []string `json:"steps"`
	Count int      `json:"count"`
	Value string   `json:"value"`
}

// appendStep 返回新状态（不修改入参，满足并发分支隔离契约）。
func appendStep(s testState, name string) testState {
	steps := make([]string, 0, len(s.Steps)+1)
	steps = append(steps, s.Steps...)
	steps = append(steps, name)
	s.Steps = steps
	return s
}

// startNode 构造只记录自身名字的节点。
func startNode(name string) NodeFunc[testState] {
	return func(_ context.Context, s testState) (testState, error) {
		return appendStep(s, name), nil
	}
}

func mustValidate(t *testing.T, g *Graph[testState]) {
	t.Helper()
	if err := g.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

// ===== 校验 =====

func TestValidateRejectsIncompleteGraphs(t *testing.T) {
	t.Run("no nodes", func(t *testing.T) {
		if err := New[testState]("g").Validate(); !errors.Is(err, ErrGraphNoNodes) {
			t.Fatalf("error = %v, want ErrGraphNoNodes", err)
		}
	})

	t.Run("empty graph name", func(t *testing.T) {
		g := New[testState]("").AddNode("a", startNode("a")).SetEntry("a")
		if err := g.Validate(); !errors.Is(err, ErrGraphNameEmpty) {
			t.Fatalf("error = %v, want ErrGraphNameEmpty", err)
		}
	})

	t.Run("entry unset", func(t *testing.T) {
		g := New[testState]("g").AddNode("a", startNode("a"))
		if err := g.Validate(); !errors.Is(err, ErrEntryUnset) {
			t.Fatalf("error = %v, want ErrEntryUnset", err)
		}
	})

	t.Run("entry missing", func(t *testing.T) {
		g := New[testState]("g").AddNode("a", startNode("a")).SetEntry("ghost")
		if err := g.Validate(); !errors.Is(err, ErrNodeNotFound) {
			t.Fatalf("error = %v, want ErrNodeNotFound", err)
		}
	})

	t.Run("duplicate node", func(t *testing.T) {
		g := New[testState]("g").
			AddNode("a", startNode("a")).
			AddNode("a", startNode("a")).
			SetEntry("a")
		if err := g.Validate(); !errors.Is(err, ErrNodeDuplicate) {
			t.Fatalf("error = %v, want ErrNodeDuplicate", err)
		}
	})

	t.Run("empty node name", func(t *testing.T) {
		g := New[testState]("g").AddNode("", startNode(""))
		if err := g.Validate(); !errors.Is(err, ErrNodeNameEmpty) {
			t.Fatalf("error = %v, want ErrNodeNameEmpty", err)
		}
	})

	t.Run("edge to unknown node", func(t *testing.T) {
		g := New[testState]("g").AddNode("a", startNode("a")).AddEdge("a", "ghost").SetEntry("a")
		if err := g.Validate(); !errors.Is(err, ErrNodeNotFound) {
			t.Fatalf("error = %v, want ErrNodeNotFound", err)
		}
	})

	t.Run("empty edge endpoint", func(t *testing.T) {
		g := New[testState]("g").AddNode("a", startNode("a")).AddEdge("a", "").SetEntry("a")
		if err := g.Validate(); !errors.Is(err, ErrEdgeEmpty) {
			t.Fatalf("error = %v, want ErrEdgeEmpty", err)
		}
	})

	t.Run("conditional without targets", func(t *testing.T) {
		g := New[testState]("g").AddNode("a", startNode("a")).SetEntry("a").
			AddConditionalEdge("a", func(testState) string { return "a" })
		if err := g.Validate(); !errors.Is(err, ErrConditionalNoTargets) {
			t.Fatalf("error = %v, want ErrConditionalNoTargets", err)
		}
	})

	t.Run("conditional unknown target", func(t *testing.T) {
		g := New[testState]("g").AddNode("a", startNode("a")).SetEntry("a").
			AddConditionalEdge("a", func(testState) string { return "a" }, "a", "ghost")
		if err := g.Validate(); !errors.Is(err, ErrConditionalTargetMissing) {
			t.Fatalf("error = %v, want ErrConditionalTargetMissing", err)
		}
	})

	t.Run("conditional nil router", func(t *testing.T) {
		g := New[testState]("g").AddNode("a", startNode("a")).SetEntry("a").
			AddConditionalEdge("a", nil, "a")
		if err := g.Validate(); !errors.Is(err, ErrRouterNil) {
			t.Fatalf("error = %v, want ErrRouterNil", err)
		}
	})

	t.Run("fan-out without merge", func(t *testing.T) {
		g := New[testState]("g").
			AddNode("root", startNode("root")).
			AddNode("a", startNode("a")).
			AddNode("b", startNode("b")).
			AddEdge("root", "a").AddEdge("root", "b").
			SetEntry("root")
		if err := g.Validate(); !errors.Is(err, ErrMergeRequired) {
			t.Fatalf("error = %v, want ErrMergeRequired", err)
		}
	})
}

func TestAddNodeNilFunc(t *testing.T) {
	g := New[testState]("g").AddNode("a", nil).SetEntry("a")
	if err := g.Validate(); !errors.Is(err, ErrNodeNil) {
		t.Fatalf("error = %v, want ErrNodeNil", err)
	}
}

// ===== 顺序执行与静态边 =====

func TestRunLinearGraph(t *testing.T) {
	g := New[testState]("linear").
		AddNode("a", startNode("a")).
		AddNode("b", startNode("b")).
		AddNode("c", startNode("c")).
		AddEdge("a", "b").AddEdge("b", "c").
		SetEntry("a")
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-linear", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.Status != RunStatusCompleted {
		t.Fatalf("Status = %q, want %q", res.Status, RunStatusCompleted)
	}
	if got, want := res.State.Steps, []string{"a", "b", "c"}; !equalStrings(got, want) {
		t.Fatalf("Steps = %v, want %v", got, want)
	}
	if res.Steps != 3 {
		t.Fatalf("Steps = %d, want 3", res.Steps)
	}
	if len(res.Pending) != 0 {
		t.Fatalf("Pending = %v, want empty", res.Pending)
	}
	if res.CheckpointID != "" {
		t.Fatalf("CheckpointID = %q, want empty without store", res.CheckpointID)
	}
}

func TestRunRejectsEmptyRunID(t *testing.T) {
	g := New[testState]("g").AddNode("a", startNode("a")).SetEntry("a")
	if _, err := g.Run(context.Background(), "", testState{}); !errors.Is(err, ErrRunIDEmpty) {
		t.Fatalf("error = %v, want ErrRunIDEmpty", err)
	}
}

func TestRunRejectsUnknownRouterTarget(t *testing.T) {
	g := New[testState]("cond").
		AddNode("a", startNode("a")).
		AddNode("b", startNode("b")).
		SetEntry("a").
		AddConditionalEdge("a", func(testState) string { return "ghost" }, "b")
	mustValidate(t, g)

	if _, err := g.Run(context.Background(), "run-router", testState{}); !errors.Is(err, ErrRouterTargetUnknown) {
		t.Fatalf("error = %v, want ErrRouterTargetUnknown", err)
	}
}

// ===== 条件边 =====

func TestConditionalEdgeRoutesDeterministically(t *testing.T) {
	router := func(s testState) string {
		if s.Count >= 10 {
			return "big"
		}
		return "small"
	}
	build := func() *Graph[testState] {
		return New[testState]("cond").
			AddNode("start", startNode("start")).
			AddNode("small", startNode("small")).
			AddNode("big", startNode("big")).
			SetEntry("start").
			AddConditionalEdge("start", router, "small", "big")
	}

	for _, tc := range []struct {
		name  string
		count int
		want  []string
	}{
		{name: "small", count: 0, want: []string{"start", "small"}},
		{name: "big", count: 10, want: []string{"start", "big"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := build()
			mustValidate(t, g)
			res, err := g.Run(context.Background(), "run-cond-"+tc.name, testState{Count: tc.count})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if !equalStrings(res.State.Steps, tc.want) {
				t.Fatalf("Steps = %v, want %v", res.State.Steps, tc.want)
			}
		})
	}
}

func TestConditionalEdgeEmptyTargetStopsRun(t *testing.T) {
	g := New[testState]("cond-stop").
		AddNode("a", startNode("a")).
		AddNode("b", startNode("b")).
		SetEntry("a").
		AddConditionalEdge("a", func(testState) string { return "" }, "b")
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-stop", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !equalStrings(res.State.Steps, []string{"a"}) {
		t.Fatalf("Steps = %v, want [a]", res.State.Steps)
	}
	if res.Status != RunStatusCompleted {
		t.Fatalf("Status = %q, want completed", res.Status)
	}
}

// ===== 并发扇出与确定性合并 =====

func TestFanOutRunsConcurrentlyAndMergesDeterministically(t *testing.T) {
	var started atomic.Int32
	barrier := make(chan struct{})
	waitForAll := func() error {
		if started.Add(1) == 3 {
			close(barrier)
		}
		select {
		case <-barrier:
			return nil
		case <-time.After(2 * time.Second):
			return errors.New("branches did not run concurrently")
		}
	}

	mergeSeen := make([][]string, 0, 8)
	var mergeMu sync.Mutex
	merge := func(base testState, branches []NodeResult[testState]) (testState, error) {
		names := make([]string, len(branches))
		sum := base.Count
		out := base
		for i, b := range branches {
			names[i] = b.Node
			sum += b.State.Count
			out.Steps = append(out.Steps, b.Node)
		}
		out.Steps = append(out.Steps, "merge")
		mergeMu.Lock()
		mergeSeen = append(mergeSeen, names)
		mergeMu.Unlock()
		out.Count = sum
		return out, nil
	}

	branch := func(name string, n int) NodeFunc[testState] {
		return func(_ context.Context, s testState) (testState, error) {
			if err := waitForAll(); err != nil {
				return s, err
			}
			s = appendStep(s, name)
			s.Count += n
			return s, nil
		}
	}

	// 故意按未排序顺序声明静态边，验证引擎按节点名固定排序。
	build := func() *Graph[testState] {
		return New[testState]("fan").
			AddNode("root", func(_ context.Context, s testState) (testState, error) {
				return appendStep(s, "root"), nil
			}).
			AddNode("c", branch("c", 3)).
			AddNode("a", branch("a", 1)).
			AddNode("b", branch("b", 2)).
			AddEdge("root", "c").AddEdge("root", "a").AddEdge("root", "b").
			SetEntry("root").
			WithMerge(merge)
	}

	var first []string
	for i := 0; i < 5; i++ {
		started.Store(0)
		barrier = make(chan struct{})
		g := build()
		mustValidate(t, g)
		res, err := g.Run(context.Background(), fmt.Sprintf("run-fan-%d", i), testState{})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if res.State.Count != 6 {
			t.Fatalf("Count = %d, want 6", res.State.Count)
		}
		// root 之后三个分支按名字排序进入 merge，merge 之后再无后继。
		want := []string{"root", "a", "b", "c", "merge"}
		if !equalStrings(res.State.Steps, want) {
			t.Fatalf("Steps = %v, want %v", res.State.Steps, want)
		}
		if first == nil {
			first = append([]string{}, res.State.Steps...)
		} else if !equalStrings(first, res.State.Steps) {
			t.Fatalf("non-deterministic merge: first=%v now=%v", first, res.State.Steps)
		}
	}

	mergeMu.Lock()
	defer mergeMu.Unlock()
	for _, names := range mergeSeen {
		if !equalStrings(names, []string{"a", "b", "c"}) {
			t.Fatalf("merge branches = %v, want sorted [a b c]", names)
		}
	}
}

func TestFanOutRunnerErrorIsDeterministic(t *testing.T) {
	boom := errors.New("boom")
	build := func() *Graph[testState] {
		return New[testState]("fan-err").
			AddNode("root", startNode("root")).
			AddNode("a", func(context.Context, testState) (testState, error) { return testState{}, boom }).
			AddNode("b", func(context.Context, testState) (testState, error) { return testState{}, errors.New("other") }).
			AddEdge("root", "b").AddEdge("root", "a").
			SetEntry("root").
			WithMerge(func(base testState, branches []NodeResult[testState]) (testState, error) {
				return base, nil
			})
	}
	g := build()
	mustValidate(t, g)
	// 分支按名字排序，a 的错误先于 b，必须稳定返回 boom。
	for i := 0; i < 10; i++ {
		_, err := g.Run(context.Background(), fmt.Sprintf("run-fan-err-%d", i), testState{})
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want boom", err)
		}
	}
}

func TestFanOutWithConditionalEdgeRequiresMerge(t *testing.T) {
	// 静态边 + 条件边同样构成扇出：编译期必须要求合并函数。
	g := New[testState]("g").
		AddNode("root", startNode("root")).
		AddNode("a", startNode("a")).
		AddNode("b", startNode("b")).
		AddEdge("root", "a").
		AddConditionalEdge("root", func(testState) string { return "b" }, "b").
		SetEntry("root")
	if err := g.Validate(); !errors.Is(err, ErrMergeRequired) {
		t.Fatalf("Validate() error = %v, want ErrMergeRequired", err)
	}
}

// ===== 循环与 max-steps =====

func TestCycleTerminatesThroughConditionalBackEdge(t *testing.T) {
	g := New[testState]("loop").
		AddNode("work", func(_ context.Context, s testState) (testState, error) {
			s = appendStep(s, "work")
			s.Count++
			return s, nil
		}).
		SetEntry("work").
		AddConditionalEdge("work", func(s testState) string {
			if s.Count >= 3 {
				return ""
			}
			return "work"
		}, "work").
		WithMaxSteps(10)
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-loop", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.Steps != 3 || res.State.Count != 3 {
		t.Fatalf("Steps=%d Count=%d, want 3/3", res.Steps, res.State.Count)
	}
}

func TestMaxStepsGuard(t *testing.T) {
	g := New[testState]("loop-forever").
		AddNode("work", func(_ context.Context, s testState) (testState, error) {
			s.Count++
			return s, nil
		}).
		SetEntry("work").
		AddConditionalEdge("work", func(testState) string { return "work" }, "work").
		WithMaxSteps(5)
	mustValidate(t, g)

	_, err := g.Run(context.Background(), "run-max", testState{})
	if !errors.Is(err, ErrMaxStepsExceeded) {
		t.Fatalf("error = %v, want ErrMaxStepsExceeded", err)
	}
}

func TestMaxStepsCountsFanOutBranches(t *testing.T) {
	g := New[testState]("fan-max").
		AddNode("root", startNode("root")).
		AddNode("a", startNode("a")).
		AddNode("b", startNode("b")).
		AddEdge("root", "a").AddEdge("root", "b").
		SetEntry("root").
		WithMerge(func(base testState, branches []NodeResult[testState]) (testState, error) {
			out := base
			for _, b := range branches {
				out.Steps = append(out.Steps, b.State.Steps...)
			}
			return out, nil
		}).
		WithMaxSteps(2)
	mustValidate(t, g)

	// root 一个节点执行后剩余预算 1，而扇出需要 2 个节点 → 超限。
	if _, err := g.Run(context.Background(), "run-fan-max", testState{}); !errors.Is(err, ErrMaxStepsExceeded) {
		t.Fatalf("error = %v, want ErrMaxStepsExceeded", err)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestStepObserverEmitsOrderedEvents(t *testing.T) {
	g := New[testState]("obs-graph").
		AddNode("first", func(_ context.Context, s testState) (testState, error) {
			s.Count++
			return s, nil
		}).
		AddNode("second", func(_ context.Context, s testState) (testState, error) {
			s.Count++
			return s, nil
		}).
		AddConditionalEdge("first", func(s testState) string {
			if s.Count < 2 {
				return "first"
			}
			return "second"
		}, "first", "second").
		SetEntry("first")
	mustValidate(t, g)

	var events []StepEvent
	ctx := WithStepObserver(context.Background(), func(ev StepEvent) {
		events = append(events, ev)
	})
	if _, err := g.Run(ctx, "run-obs", testState{}); err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	want := []string{
		"node_start:first",
		"node_complete:first",
		"node_start:first",
		"node_complete:first",
		"node_start:second",
		"node_complete:second",
	}
	got := make([]string, 0, len(events))
	for _, ev := range events {
		got = append(got, string(ev.Kind)+":"+ev.Node)
	}
	if !equalStrings(got, want) {
		t.Fatalf("观测事件序列不符:\ngot:  %v\nwant: %v", got, want)
	}
}
