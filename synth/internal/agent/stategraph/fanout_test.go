// 条件扇出（FanOutRouter）的补充测试：
//   - 多个目标可同时命中（同一超步并发执行，按名字排序合并）；
//   - 空切片 / nil 表示不产生后继（提前终止）；
//   - 未知目标返回 ErrRouterTargetUnknown（声明集合仍是唯一合法返回值域）；
//   - 编译期校验：nil 路由器、未声明目标、未声明任何目标；
//   - 单目标条件扇出与既有条件边行为一致；重复目标去重。
package stategraph

import (
	"context"
	"errors"
	"testing"
)

// fanOutGraph 构造 root -> {b, c} 的条件扇出图；merge 按分支名排序追加步骤。
func fanOutGraph(router FanOutRouter[testState], targets ...string) *Graph[testState] {
	return New[testState]("fanout").
		AddNode("root", startNode("root")).
		AddNode("b", startNode("b")).
		AddNode("c", startNode("c")).
		SetEntry("root").
		AddConditionalFanOutEdge("root", router, targets...).
		WithMerge(func(base testState, branches []NodeResult[testState]) (testState, error) {
			out := base
			for _, branch := range branches {
				out.Steps = append(out.Steps, branch.Node)
			}
			return out, nil
		})
}

func TestConditionalFanOutRoutesAllMatchedTargets(t *testing.T) {
	g := fanOutGraph(func(testState) []string { return []string{"b", "c"} }, "b", "c")
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-fanout-all", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.Status != RunStatusCompleted {
		t.Fatalf("Status = %q, want completed", res.Status)
	}
	// 两个目标同属一个超步，merge 按节点名字典序收到 [b c]。
	if got, want := res.State.Steps, []string{"root", "b", "c"}; !equalStrings(got, want) {
		t.Fatalf("Steps = %v, want %v", got, want)
	}
	if res.Steps != 3 {
		t.Fatalf("Steps count = %d, want 3", res.Steps)
	}
}

func TestConditionalFanOutSingleTargetMatchesConditionalEdge(t *testing.T) {
	g := fanOutGraph(func(testState) []string { return []string{"b"} }, "b", "c")
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-fanout-single", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got, want := res.State.Steps, []string{"root", "b"}; !equalStrings(got, want) {
		t.Fatalf("Steps = %v, want %v", got, want)
	}
}

func TestConditionalFanOutEmptyTargetsStopRun(t *testing.T) {
	for _, tc := range []struct {
		name   string
		router FanOutRouter[testState]
	}{
		{name: "nil slice", router: func(testState) []string { return nil }},
		{name: "empty slice", router: func(testState) []string { return []string{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := fanOutGraph(tc.router, "b", "c")
			mustValidate(t, g)

			res, err := g.Run(context.Background(), "run-fanout-stop-"+tc.name, testState{})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if got, want := res.State.Steps, []string{"root"}; !equalStrings(got, want) {
				t.Fatalf("Steps = %v, want %v", got, want)
			}
			if res.Status != RunStatusCompleted {
				t.Fatalf("Status = %q, want completed", res.Status)
			}
		})
	}
}

func TestConditionalFanOutRejectsUnknownTarget(t *testing.T) {
	g := fanOutGraph(func(testState) []string { return []string{"b", "ghost"} }, "b", "c")
	mustValidate(t, g)

	if _, err := g.Run(context.Background(), "run-fanout-ghost", testState{}); !errors.Is(err, ErrRouterTargetUnknown) {
		t.Fatalf("Run() error = %v, want ErrRouterTargetUnknown", err)
	}
}

func TestConditionalFanOutIgnoresEmptyEntries(t *testing.T) {
	g := fanOutGraph(func(testState) []string { return []string{"", "b"} }, "b", "c")
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-fanout-empty-entry", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got, want := res.State.Steps, []string{"root", "b"}; !equalStrings(got, want) {
		t.Fatalf("Steps = %v, want %v", got, want)
	}
}

func TestConditionalFanOutDeduplicatesTargets(t *testing.T) {
	g := fanOutGraph(func(testState) []string { return []string{"b", "b"} }, "b", "c")
	mustValidate(t, g)

	res, err := g.Run(context.Background(), "run-fanout-dup", testState{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got, want := res.State.Steps, []string{"root", "b"}; !equalStrings(got, want) {
		t.Fatalf("Steps = %v, want %v", got, want)
	}
	if res.Steps != 2 {
		t.Fatalf("Steps count = %d, want 2", res.Steps)
	}
}

func TestConditionalFanOutMultipleTargetsRequireMerge(t *testing.T) {
	g := New[testState]("fanout-no-merge").
		AddNode("root", startNode("root")).
		AddNode("b", startNode("b")).
		AddNode("c", startNode("c")).
		SetEntry("root").
		AddConditionalFanOutEdge("root", func(testState) []string { return []string{"b", "c"} }, "b", "c")
	// 编译期无法预知动态命中数，单条条件边不构成静态扇出。
	mustValidate(t, g)

	if _, err := g.Run(context.Background(), "run-fanout-no-merge", testState{}); !errors.Is(err, ErrMergeRequired) {
		t.Fatalf("Run() error = %v, want ErrMergeRequired", err)
	}
}

func TestConditionalFanOutValidation(t *testing.T) {
	t.Run("nil router", func(t *testing.T) {
		g := New[testState]("g").
			AddNode("a", startNode("a")).
			SetEntry("a").
			AddConditionalFanOutEdge("a", nil, "a")
		if err := g.Validate(); !errors.Is(err, ErrRouterNil) {
			t.Fatalf("Validate() error = %v, want ErrRouterNil", err)
		}
	})

	t.Run("no targets", func(t *testing.T) {
		g := New[testState]("g").
			AddNode("a", startNode("a")).
			SetEntry("a").
			AddConditionalFanOutEdge("a", func(testState) []string { return nil })
		if err := g.Validate(); !errors.Is(err, ErrConditionalNoTargets) {
			t.Fatalf("Validate() error = %v, want ErrConditionalNoTargets", err)
		}
	})

	t.Run("declared target missing", func(t *testing.T) {
		g := New[testState]("g").
			AddNode("a", startNode("a")).
			SetEntry("a").
			AddConditionalFanOutEdge("a", func(testState) []string { return []string{"a"} }, "a", "ghost")
		if err := g.Validate(); !errors.Is(err, ErrConditionalTargetMissing) {
			t.Fatalf("Validate() error = %v, want ErrConditionalTargetMissing", err)
		}
	})
}
