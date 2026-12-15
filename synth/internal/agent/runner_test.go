package agent

import (
	"context"
	"fmt"
	"path/filepath"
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
	runner.locksMu.Lock()
	remainingLocks := len(runner.sessionLocks)
	runner.locksMu.Unlock()
	if remainingLocks != 0 {
		t.Fatalf("所有会话完成后 sessionLocks 应被回收，实际残留 %d", remainingLocks)
	}
}

func TestRunnerSessionLocksNoLeak(t *testing.T) {
	g := stategraph.New[loopGraphState]("leak-check-graph").
		AddNode("echo", func(_ context.Context, s loopGraphState) (loopGraphState, error) {
			return s, nil
		}).
		SetEntry("echo")
	ga := NewGraphAgent[loopGraphState](
		"leak-check-ga",
		g,
		func(m Message) loopGraphState { return loopGraphState{Input: m.Content} },
		func(s loopGraphState) string { return s.Input },
	)
	runner := NewRunner(ga)

	const sessions = 200
	var wg sync.WaitGroup
	wg.Add(sessions * 2)
	for i := 0; i < sessions; i++ {
		sid := fmt.Sprintf("ephemeral-%d", i)
		go func(id string) {
			defer wg.Done()
			if _, err := runner.Run(context.Background(), id, UserMessage("hi")); err != nil {
				t.Errorf("Run(%s) 失败: %v", id, err)
			}
		}(sid)
		go func(id string) {
			defer wg.Done()
			for _, err := range runner.EventsSeq(context.Background(), id, UserMessage("stream")) {
				if err != nil {
					t.Errorf("EventsSeq(%s) 失败: %v", id, err)
					return
				}
			}
		}(sid)
	}
	wg.Wait()

	runner.locksMu.Lock()
	leaked := len(runner.sessionLocks)
	runner.locksMu.Unlock()
	if leaked != 0 {
		t.Fatalf("sessionLocks 发生内存泄漏：期望 0，实际 %d", leaked)
	}
}

func TestSQLiteSessionHistoryStore_MemoryAndFilePersistence(t *testing.T) {
	ctx := context.Background()

	// 1. 内存模式 (:memory:)
	memStore, err := NewSQLiteSessionHistoryStore(":memory:")
	if err != nil {
		t.Fatalf("NewSQLiteSessionHistoryStore(:memory:) 失败: %v", err)
	}
	defer memStore.Close()

	if err := memStore.Append(ctx, "s1", UserMessage("u1"), Message{Role: RoleAssistant, Content: "a1"}); err != nil {
		t.Fatalf("Append 失败: %v", err)
	}
	msgs, err := memStore.Load(ctx, "s1")
	if err != nil || len(msgs) != 2 || msgs[0].Content != "u1" || msgs[1].Content != "a1" {
		t.Fatalf("Load 结果异常: msgs=%+v err=%v", msgs, err)
	}
	if err := memStore.Clear(ctx, "s1"); err != nil {
		t.Fatalf("Clear 失败: %v", err)
	}
	if after, err := memStore.Load(ctx, "s1"); err != nil || len(after) != 0 {
		t.Fatalf("Clear 后应为空: msgs=%+v err=%v", after, err)
	}

	// 2. 文件路径持久化（关闭并重新打开后数据仍在）
	dbPath := filepath.Join(t.TempDir(), "runner_history.db")
	fileStore1, err := NewSQLiteSessionHistoryStore(dbPath)
	if err != nil {
		t.Fatalf("NewSQLiteSessionHistoryStore(file) 失败: %v", err)
	}
	mock := llm.NewMockLLM(t)
	mock.WithResponse("persisted-reply")
	agt, err := NewAgent("sqlite-runner-agent", "", mock, WithMaxTurns(2))
	if err != nil {
		t.Fatalf("NewAgent 失败: %v", err)
	}
	runner1 := NewRunner(agt, WithRunnerHistoryStore(fileStore1))
	if _, err := runner1.Run(ctx, "persist-s1", UserMessage("hello-sqlite")); err != nil {
		t.Fatalf("runner1.Run 失败: %v", err)
	}
	if err := fileStore1.Close(); err != nil {
		t.Fatalf("fileStore1.Close 失败: %v", err)
	}

	fileStore2, err := NewSQLiteSessionHistoryStore(dbPath)
	if err != nil {
		t.Fatalf("重新打开 SQLiteSessionHistoryStore 失败: %v", err)
	}
	defer fileStore2.Close()
	persisted, err := fileStore2.Load(ctx, "persist-s1")
	if err != nil || len(persisted) != 2 || persisted[0].Content != "hello-sqlite" || persisted[1].Content != "persisted-reply" {
		t.Fatalf("持久化恢复异常: msgs=%+v err=%v", persisted, err)
	}
}

func TestSQLiteSessionHistoryStore_Concurrency(t *testing.T) {
	ctx := context.Background()
	store, err := NewSQLiteSessionHistoryStore(filepath.Join(t.TempDir(), "conc.db"))
	if err != nil {
		t.Fatalf("创建 SQLite store 失败: %v", err)
	}
	defer store.Close()

	const workers = 16
	const perWorker = 10
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func(id int) {
			defer wg.Done()
			sid := fmt.Sprintf("w-%d", id%4)
			for i := 0; i < perWorker; i++ {
				if err := store.Append(ctx, sid, UserMessage(fmt.Sprintf("m-%d-%d", id, i))); err != nil {
					t.Errorf("并发 Append 失败: %v", err)
					return
				}
				if _, err := store.Load(ctx, sid); err != nil {
					t.Errorf("并发 Load 失败: %v", err)
					return
				}
			}
		}(w)
	}
	wg.Wait()

	total := 0
	for s := 0; s < 4; s++ {
		msgs, err := store.Load(ctx, fmt.Sprintf("w-%d", s))
		if err != nil {
			t.Fatalf("Load(w-%d) 失败: %v", s, err)
		}
		total += len(msgs)
	}
	if total != workers*perWorker {
		t.Fatalf("并发写入总条数=%d，期望 %d", total, workers*perWorker)
	}
}
