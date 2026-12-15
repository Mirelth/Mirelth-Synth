package agent

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/lifecycle"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/stategraph"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/persist"
)

type loopGraphState struct {
	Input   string
	Count   int
	History []string
}

func buildCyclicGraph(t *testing.T, cpStore persist.CheckpointStore) *stategraph.Graph[loopGraphState] {
	t.Helper()
	g := stategraph.New[loopGraphState]("cyclic-review").
		AddNode("draft", func(_ context.Context, s loopGraphState) (loopGraphState, error) {
			s.Count++
			s.History = append(s.History, "draft")
			return s, nil
		}).
		AddNode("approve", func(ctx context.Context, s loopGraphState) (loopGraphState, error) {
			if cpStore != nil {
				if d, ok := stategraph.DecisionFromContext(ctx, "approve"); ok {
					if d.Approved {
						s.History = append(s.History, "approved:"+d.Reason)
					} else {
						s.History = append(s.History, "rejected:"+d.Reason)
					}
					return s, nil
				}
				return s, stategraph.NewInterrupt("human_approval", "需要人工审批")
			}
			s.History = append(s.History, "done")
			return s, nil
		}).
		SetEntry("draft").
		AddConditionalEdge("draft", func(s loopGraphState) string {
			if s.Count < 2 {
				return "draft" // 有环：重写一次
			}
			return "approve"
		}, "draft", "approve")
	if cpStore != nil {
		g.WithCheckpointStore(cpStore)
	}
	return g
}

func TestGraphAgentCyclicRunAndEventsSeq(t *testing.T) {
	g := buildCyclicGraph(t, nil)
	ga := NewGraphAgent[loopGraphState](
		"cyclic-agent",
		g,
		func(m Message) loopGraphState { return loopGraphState{Input: m.Content} },
		func(s loopGraphState) string { return s.Input + ":" + strings.Join(s.History, "->") },
	)

	if ga.Name() != "cyclic-agent" {
		t.Fatalf("Name=%q", ga.Name())
	}

	resp, err := ga.Run(context.Background(), UserMessage("task"))
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if resp.Content != "task:draft->draft->done" {
		t.Fatalf("Content=%q", resp.Content)
	}
	if ga.Stats().Status != lifecycle.StatusCompleted {
		t.Fatalf("Status=%s", ga.Stats().Status)
	}

	// 验证 EventsSeq 与提前 break 取消
	var seen []StreamEventType
	for ev, err := range ga.EventsSeq(context.Background(), UserMessage("stream")) {
		if err != nil {
			t.Fatalf("EventsSeq 错误: %v", err)
		}
		seen = append(seen, ev.Type)
	}
	if len(seen) < 2 || seen[len(seen)-1] != StreamEventComplete {
		t.Fatalf("EventsSeq 事件序列异常: %v", seen)
	}

	// 提前 break
	for _, err := range ga.EventsSeq(context.Background(), UserMessage("early")) {
		if err != nil {
			t.Fatalf("early break 不应报错: %v", err)
		}
		break
	}
}

func TestGraphAgentInterruptResumeAndAGUI(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "cp.db")
	cpStore, err := persist.NewSQLiteCheckpointStore(dsn)
	if err != nil {
		t.Fatalf("NewSQLiteCheckpointStore: %v", err)
	}
	defer cpStore.Close()

	var interrupted []stategraph.PendingInterrupt
	ga := NewGraphAgent[loopGraphState](
		"hitl-graph",
		buildCyclicGraph(t, cpStore),
		func(m Message) loopGraphState { return loopGraphState{Input: m.Content} },
		func(s loopGraphState) string { return s.Input + ":" + strings.Join(s.History, "->") },
		WithGraphRunIDFunc[loopGraphState](func(_ Message) string { return "run-hitl-1" }),
		WithGraphAgentInterruptHandler[loopGraphState](func(p stategraph.PendingInterrupt) {
			interrupted = append(interrupted, p)
		}),
	)

	resp, err := ga.Run(context.Background(), UserMessage("deploy"))
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	p := ga.LastInterrupt()
	if p == nil || len(interrupted) != 1 {
		t.Fatalf("期望触发 1 次 HITL 中断，实际 p=%v len=%d", p, len(interrupted))
	}
	if !strings.Contains(resp.Content, p.CheckpointID) {
		t.Fatalf("中断响应应包含 checkpointID=%q，实际 %q", p.CheckpointID, resp.Content)
	}

	resumed, err := ga.Resume(context.Background(), p.CheckpointID, stategraph.Decision{
		Approved: true,
		Reason:   "ok",
	})
	if err != nil {
		t.Fatalf("Resume 失败: %v", err)
	}
	if resumed.Content != "deploy:draft->draft->approved:ok" {
		t.Fatalf("Resume 输出异常: %q", resumed.Content)
	}

	// 验证可直接接入 NewAGUIHandler
	simpleGraph := buildCyclicGraph(t, nil)
	aguiAgent := NewGraphAgent[loopGraphState](
		"agui-graph",
		simpleGraph,
		func(m Message) loopGraphState { return loopGraphState{Input: m.Content} },
		func(s loopGraphState) string { return "AGUI:" + s.Input },
	)
	handler := NewAGUIHandler(aguiAgent)
	body := `{"threadId":"t1","runId":"r1","messages":[{"id":"m1","role":"user","content":"hello"}]}`
	req := httptest.NewRequest(http.MethodPost, "/agui", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("AGUI HTTP status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "AGUI:hello") {
		t.Fatalf("AGUI SSE 未包含预期输出: %s", rec.Body.String())
	}
}

func TestGraphAgentStopCancelsRun(t *testing.T) {
	started := make(chan struct{})
	g := stategraph.New[loopGraphState]("slow-graph").
		AddNode("wait", func(ctx context.Context, s loopGraphState) (loopGraphState, error) {
			close(started)
			<-ctx.Done()
			return s, ctx.Err()
		}).
		SetEntry("wait")

	ga := NewGraphAgent[loopGraphState](
		"slow-agent",
		g,
		func(m Message) loopGraphState { return loopGraphState{Input: m.Content} },
		func(s loopGraphState) string { return s.Input },
	)

	errCh := make(chan error, 1)
	go func() {
		_, err := ga.Run(context.Background(), UserMessage("block"))
		errCh <- err
	}()

	<-started
	ga.Stop()

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("Stop 后 Run 应返回取消错误")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop 未能及时取消 GraphAgent.Run")
	}
}
