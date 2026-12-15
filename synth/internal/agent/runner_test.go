package agent

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/stategraph"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/llm"
)

func TestRunnerDrivesReActAndGraphAgent(t *testing.T) {
	ctx := context.Background()

	// 1. 驱动 ReActAgent 并校验多轮历史自动持久化与 maxHistory 截断
	mock := llm.NewMockLLM(t)
	mock.WithResponse("reply-1")
	mock.WithResponse("reply-2")
	mock.WithResponse("reply-3")

	reactAgent, err := NewAgent("react-runner", "", mock, WithMaxTurns(2))
	if err != nil {
		t.Fatalf("NewAgent 失败: %v", err)
	}

	runner := NewRunner(reactAgent, WithRunnerMaxHistory(2))
	if _, err := runner.Run(ctx, "s1", UserMessage("q1")); err != nil {
		t.Fatalf("turn 1 失败: %v", err)
	}
	if _, err := runner.Run(ctx, "s1", UserMessage("q2")); err != nil {
		t.Fatalf("turn 2 失败: %v", err)
	}
	if _, err := runner.Run(ctx, "s1", UserMessage("q3")); err != nil {
		t.Fatalf("turn 3 失败: %v", err)
	}

	hist, err := runner.History(ctx, "s1")
	if err != nil {
		t.Fatalf("History 失败: %v", err)
	}
	if len(hist) != 6 {
		t.Fatalf("3 轮对话应持久化 6 条消息，实际 %d", len(hist))
	}

	// 验证 maxHistory=2 生效：第 3 轮发给 LLM 的历史消息中不应包含 q1
	req := mock.LastRequest().(*llm.CompletionRequest)
	for _, m := range req.Messages {
		if m.Content == "q1" {
			t.Fatal("maxHistory=2 应截断最早的 q1 消息")
		}
	}

	if err := runner.ResetSession(ctx, "s1"); err != nil {
		t.Fatalf("ResetSession 失败: %v", err)
	}
	if histAfter, _ := runner.History(ctx, "s1"); len(histAfter) != 0 {
		t.Fatalf("ResetSession 后历史应为空，实际 %d", len(histAfter))
	}

	// 2. 同一 Runner 抽象驱动 GraphAgent（EventsSeq 流式回写）
	g := stategraph.New[loopGraphState]("echo-graph").
		AddNode("echo", func(_ context.Context, s loopGraphState) (loopGraphState, error) {
			s.Input = "graph:" + s.Input
			return s, nil
		}).
		SetEntry("echo")
	ga := NewGraphAgent[loopGraphState](
		"ga-runner",
		g,
		func(m Message) loopGraphState { return loopGraphState{Input: m.Content} },
		func(s loopGraphState) string { return s.Input },
	)

	gRunner := NewRunner(ga)
	var got string
	for ev, err := range gRunner.EventsSeq(ctx, "gs1", UserMessage("ping")) {
		if err != nil {
			t.Fatalf("EventsSeq 失败: %v", err)
		}
		if ev.Type == StreamEventToken {
			got += ev.Content
		}
	}
	if got != "graph:ping" {
		t.Fatalf("GraphAgent 流式输出=%q", got)
	}
	gHist, _ := gRunner.History(ctx, "gs1")
	if len(gHist) != 2 || gHist[1].Content != "graph:ping" {
		t.Fatalf("EventsSeq 完成后应自动回写历史: %+v", gHist)
	}

	// 提前 break 不应写入残缺回复
	for _, err := range gRunner.EventsSeq(ctx, "gs1", UserMessage("aborted")) {
		if err != nil {
			t.Fatalf("early break 错误: %v", err)
		}
		break
	}
	gHist2, _ := gRunner.History(ctx, "gs1")
	if len(gHist2) != 2 {
		t.Fatalf("提前 break 不应回写历史，实际长度=%d", len(gHist2))
	}
}

func TestRunnerSessionConcurrencyAndIsolation(t *testing.T) {
	var s1InFlight int32
	var totalInFlight int32
	var maxTotalInFlight int32

	g := stategraph.New[loopGraphState]("conc-graph").
		AddNode("work", func(_ context.Context, s loopGraphState) (loopGraphState, error) {
			cur := atomic.AddInt32(&totalInFlight, 1)
			for {
				prev := atomic.LoadInt32(&maxTotalInFlight)
				if cur <= prev || atomic.CompareAndSwapInt32(&maxTotalInFlight, prev, cur) {
					break
				}
			}
			if s.Input == "s1" {
				if n := atomic.AddInt32(&s1InFlight, 1); n != 1 {
					atomic.AddInt32(&s1InFlight, -1)
					atomic.AddInt32(&totalInFlight, -1)
					return s, fmt.Errorf("同一 session s1 并发重入: %d", n)
				}
				time.Sleep(15 * time.Millisecond)
				atomic.AddInt32(&s1InFlight, -1)
			} else {
				time.Sleep(15 * time.Millisecond)
			}
			atomic.AddInt32(&totalInFlight, -1)
			return s, nil
		}).
		SetEntry("work")

	ga := NewGraphAgent[loopGraphState](
		"conc-ga",
		g,
		func(m Message) loopGraphState { return loopGraphState{Input: m.Content} },
		func(s loopGraphState) string { return s.Input },
	)
	runner := NewRunner(ga)

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, err := runner.Run(context.Background(), "s1", UserMessage("s1"))
			if err != nil {
				errs <- err
			}
		}()
		sid := fmt.Sprintf("other-%d", i)
		go func(id string) {
			defer wg.Done()
			_, err := runner.Run(context.Background(), id, UserMessage(id))
			if err != nil {
				errs <- err
			}
		}(sid)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("并发执行失败: %v", err)
	}
	if atomic.LoadInt32(&maxTotalInFlight) < 2 {
		t.Fatalf("跨 session 应允许并发执行，实际 maxTotalInFlight=%d", maxTotalInFlight)
	}
}
