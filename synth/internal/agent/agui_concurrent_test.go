package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/llm"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/tools"
)

type slowConcurrentMock struct {
	delay   time.Duration
	calls   atomic.Int32
	lastReq sync.Map
}

func (m *slowConcurrentMock) Complete(ctx context.Context, req *llm.CompletionRequest) (*llm.CompletionResponse, error) {
	id := m.calls.Add(1)
	time.Sleep(m.delay)
	lastUser := ""
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			lastUser = req.Messages[i].Content
			break
		}
	}
	m.lastReq.Store(id, req.Messages)
	return &llm.CompletionResponse{
		ID:      "c1",
		Content: "echo:" + lastUser,
		Role:    "assistant",
	}, nil
}

func (m *slowConcurrentMock) Stream(ctx context.Context, req *llm.CompletionRequest) (<-chan llm.Chunk, error) {
	id := m.calls.Add(1)
	m.lastReq.Store(id, req.Messages)
	ch := make(chan llm.Chunk, 2)
	go func() {
		defer close(ch)
		time.Sleep(m.delay)
		lastUser := ""
		for i := len(req.Messages) - 1; i >= 0; i-- {
			if req.Messages[i].Role == "user" {
				lastUser = req.Messages[i].Content
				break
			}
		}
		ch <- llm.Chunk{Content: "echo:" + lastUser}
		ch <- llm.Chunk{Done: true}
	}()
	return ch, nil
}

func (m *slowConcurrentMock) CallTools(ctx context.Context, req *llm.ToolCallRequest) (*llm.ToolCallResponse, error) {
	resp, err := m.Complete(ctx, &llm.CompletionRequest{Messages: req.Messages})
	if err != nil {
		return nil, err
	}
	return &llm.ToolCallResponse{Content: resp.Content}, nil
}

func (m *slowConcurrentMock) Info() llm.ModelInfo {
	return llm.ModelInfo{Name: "slow-mock", Provider: "mock", SupportsStreaming: true, SupportsTools: true}
}

func TestAGUIHandler_ConcurrentExecutionNoSerialization(t *testing.T) {
	mock := &slowConcurrentMock{delay: 80 * time.Millisecond}
	reg := tools.NewRegistry()
	_ = reg.Register(&simpleFuncTool{
		name: "noop",
		fn:   func(_ context.Context, _ json.RawMessage) (*tools.Result, error) { return tools.NewResult("ok"), nil },
	})
	base := newReActAgent(ReActConfig{Name: "concurrent-agui", Model: mock, MaxTurns: 3}).WithToolkit(reg)
	h := NewAGUIHandler(base)

	const workers = 12
	start := time.Now()
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			msg := "hello-" + string(rune('a'+idx))
			body, _ := json.Marshal(AGUIRequest{
				ThreadID: "t-" + string(rune('a'+idx)),
				Messages: []AGUIMessage{{Role: "user", Content: msg}},
			})
			req := httptest.NewRequest(http.MethodPost, "/agui", bytes.NewReader(body))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				errCh <- context.DeadlineExceeded
				return
			}
			if !strings.Contains(rec.Body.String(), "echo:"+msg) {
				errCh <- context.Canceled
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent request failed: %v", err)
	}
	elapsed := time.Since(start)
	// 若被 runMu 串行，12 * 80ms = 960ms+；并发应远小于 550ms
	if elapsed >= 550*time.Millisecond {
		t.Fatalf("AGUIHandler serialized requests: 12x80ms took %v (expected concurrent < 550ms)", elapsed)
	}
}

func TestAGUIHandler_MultiTurnHistoryStateAndCORS(t *testing.T) {
	mock := &slowConcurrentMock{delay: 5 * time.Millisecond}
	base := newReActAgent(ReActConfig{Name: "multiturn-agui", SystemPrompt: "sys", Model: mock, MaxTurns: 3})
	h := NewAGUIHandler(base, WithAGUICORS("https://app.example.com"))

	// 1. OPTIONS 预检请求
	optReq := httptest.NewRequest(http.MethodOptions, "/agui", nil)
	optReq.Header.Set("Origin", "https://app.example.com")
	optRec := httptest.NewRecorder()
	h.ServeHTTP(optRec, optReq)
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for OPTIONS, got %d", optRec.Code)
	}
	if optRec.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Fatalf("expected CORS allow origin, got %q", optRec.Header().Get("Access-Control-Allow-Origin"))
	}

	// 2. 多轮历史 + State 快照与线程隔离持久
	payload := AGUIRequest{
		ThreadID: "thread-mt",
		Messages: []AGUIMessage{
			{Role: "user", Content: "turn-1"},
			{Role: "assistant", Content: "resp-1"},
			{Role: "user", Content: "turn-2"},
		},
		State: map[string]any{"step": "audit"},
	}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/agui", bytes.NewReader(body))
	req.Header.Set("Origin", "https://app.example.com")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	respText := rec.Body.String()
	if !strings.Contains(respText, string(AGUIEventStateSnapshot)) || !strings.Contains(respText, `"step":"audit"`) {
		t.Fatalf("expected STATE_SNAPSHOT with merged state, got: %s", respText)
	}

	// 验证传给 LLM 的消息保留了完整多轮上下文
	v, ok := mock.lastReq.Load(int32(1))
	if !ok {
		t.Fatal("missing captured LLM messages")
	}
	msgs := v.([]llm.ChatMessage)
	var foundTurn1, foundResp1, foundTurn2 bool
	for _, m := range msgs {
		if m.Role == "user" && m.Content == "turn-1" {
			foundTurn1 = true
		}
		if m.Role == "assistant" && m.Content == "resp-1" {
			foundResp1 = true
		}
		if m.Role == "user" && m.Content == "turn-2" {
			foundTurn2 = true
		}
	}
	if !foundTurn1 || !foundResp1 || !foundTurn2 {
		t.Fatalf("multi-turn history was dropped! got messages: %+v", msgs)
	}
}

func TestAGUIHandler_ThinkingAndToolDeltaFrames(t *testing.T) {
	// 第一轮返回 thinking + 流式 tool_call delta；第二轮返回最终答案
	var round atomic.Int32
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if round.Add(1) == 1 {
			_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{"reasoning_content":"pondering"}}]}` + "\n\n"))
			_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"tc_9","type":"function","function":{"name":"ping","arguments":"{\"a\":"}}]}}]}` + "\n\n"))
			_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]},"finish_reason":"tool_calls"}]}` + "\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{"content":"all good"},"finish_reason":"stop"}]}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv2.Close()

	p, err := llm.NewOpenAIProvider(llm.Config{APIKey: "k", BaseURL: srv2.URL, Model: "gpt-4o-mini"})
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	_ = reg.Register(&simpleFuncTool{
		name: "ping",
		fn:   func(_ context.Context, _ json.RawMessage) (*tools.Result, error) { return tools.NewResult("pong"), nil },
	})
	ag := newReActAgent(ReActConfig{Name: "stream-agui", Model: p, MaxTurns: 4}).WithToolkit(reg)
	h := NewAGUIHandler(ag)

	body, _ := json.Marshal(AGUIRequest{
		ThreadID: "t-delta",
		Messages: []AGUIMessage{{Role: "user", Content: "go"}},
	})
	req := httptest.NewRequest(http.MethodPost, "/agui", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	out := rec.Body.String()
	for _, want := range []string{
		string(AGUIEventThinkingStart),
		string(AGUIEventThinkingContent),
		string(AGUIEventThinkingEnd),
		string(AGUIEventToolCallStart),
		string(AGUIEventToolCallArgs),
		string(AGUIEventToolCallEnd),
		string(AGUIEventToolCallResult),
		string(AGUIEventTextMessageContent),
		string(AGUIEventRunFinished),
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing expected AG-UI frame %s in:\n%s", want, out)
		}
	}
}
