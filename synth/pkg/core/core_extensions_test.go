package core_test

import (
	"context"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core"
)

func TestCoreStateGraphGraphAgentAndRunner(t *testing.T) {
	type st struct {
		Text  string `json:"text"`
		Steps int    `json:"steps"`
	}

	g := core.NewStateGraph[st]("core-smoke").
		AddNode("echo", func(_ context.Context, s st) (st, error) {
			s.Steps++
			s.Text = "core:" + s.Text
			return s, nil
		}).
		SetEntry("echo")

	var events []core.StateGraphStepEventKind
	ctx := core.WithStateGraphStepObserver(context.Background(), func(ev core.StateGraphStepEvent) {
		events = append(events, ev.Kind)
	})

	ga := core.NewGraphAgent[st](
		"core-ga",
		g,
		func(m core.Message) st { return st{Text: m.Content} },
		func(s st) string { return s.Text },
	)

	memStore := core.NewMemorySessionHistoryStore()
	runner := core.NewRunner(ga, core.WithRunnerHistoryStore(memStore), core.WithRunnerMaxHistory(4))
	resp, err := runner.Run(ctx, "s1", core.UserMessage("hi"))
	if err != nil {
		t.Fatalf("Runner.Run 失败: %v", err)
	}
	if resp.Content != "core:hi" {
		t.Fatalf("resp.Content = %q, want %q", resp.Content, "core:hi")
	}
	if len(events) != 2 || events[0] != core.StateGraphStepNodeStart || events[1] != core.StateGraphStepNodeComplete {
		t.Fatalf("节点观测事件异常: %v", events)
	}
	hist, err := runner.History(ctx, "s1")
	if err != nil || len(hist) != 2 {
		t.Fatalf("History 异常: hist=%+v err=%v", hist, err)
	}

	sqliteStore, err := core.NewSQLiteSessionHistoryStore(":memory:")
	if err != nil {
		t.Fatalf("NewSQLiteSessionHistoryStore 失败: %v", err)
	}
	defer sqliteStore.Close()
	sqliteRunner := core.NewRunner(ga, core.WithRunnerHistoryStore(sqliteStore))
	if _, err := sqliteRunner.Run(context.Background(), "sq1", core.UserMessage("ping")); err != nil {
		t.Fatalf("SQLite Runner.Run 失败: %v", err)
	}
	sqHist, err := sqliteRunner.History(context.Background(), "sq1")
	if err != nil || len(sqHist) != 2 || sqHist[1].Content != "core:ping" {
		t.Fatalf("SQLite History 异常: hist=%+v err=%v", sqHist, err)
	}
}
