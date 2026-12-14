package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpenAISSE_PreservesTrailingUsageAfterStop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"hello"},"finish_reason":null}]}`)
		fmt.Fprintln(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`)
		fmt.Fprintln(w, `data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
		fmt.Fprintln(w, `data: [DONE]`)
	}))
	defer srv.Close()

	p, err := NewOpenAIProvider(Config{APIKey: "k", BaseURL: srv.URL, Model: "gpt-4o"})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := p.Stream(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	var gotUsage *Usage
	for c := range ch {
		if c.Usage != nil && c.Usage.TotalTokens > 0 {
			gotUsage = c.Usage
		}
	}
	if gotUsage == nil || gotUsage.TotalTokens != 15 {
		t.Fatalf("trailing usage after finish_reason=stop was dropped: got %+v", gotUsage)
	}
}

func TestGemini_MultiTurnToolCallingAndHeaderAuth(t *testing.T) {
	var seenHeaderKey, seenQueryKey string
	var capturedBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHeaderKey = r.Header.Get("x-goog-api-key")
		seenQueryKey = r.URL.Query().Get("key")
		_ = json.NewDecoder(r.Body).Decode(&capturedBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"candidates":[{"content":{"parts":[
				{"functionCall":{"name":"search","args":{"q":"a"}}},
				{"functionCall":{"name":"search","args":{"q":"b"}}}
			]}}],
			"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":5,"totalTokenCount":10}
		}`))
	}))
	defer srv.Close()

	p, err := NewGeminiProvider(Config{APIKey: "secret-g-key", BaseURL: srv.URL, Model: "gemini-2.5-flash"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := p.CallTools(context.Background(), &ToolCallRequest{
		Messages: []ChatMessage{
			{Role: "user", Content: "search twice"},
			{Role: "assistant", ToolCalls: []FunctionCall{{ID: "fc1", Name: "search", Arguments: `{"q":"init"}`}}},
			{Role: "tool", ToolCallID: "fc1", Content: `{"hits":1}`},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if seenHeaderKey != "secret-g-key" || seenQueryKey != "" {
		t.Fatalf("expected x-goog-api-key header auth without ?key= query; got header=%q query=%q", seenHeaderKey, seenQueryKey)
	}
	if len(resp.ToolCalls) != 2 || resp.ToolCalls[0].ID == resp.ToolCalls[1].ID {
		t.Fatalf("expected 2 distinct tool call IDs, got %+v", resp.ToolCalls)
	}

	raw, _ := json.Marshal(capturedBody["contents"])
	s := string(raw)
	if !containsAll(s, `"functionCall"`, `"functionResponse"`) {
		t.Fatalf("expected functionCall and functionResponse in Gemini contents, got %s", s)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		found := false
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func TestAnthropicStream_SignatureDeltaAndErrorFrame(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_abc"}}`)
		fmt.Fprintln(w, `data: {"type":"error","error":{"type":"overloaded_error","message":"upstream overloaded"}}`)
	}))
	defer srv.Close()

	p, err := NewAnthropicProvider(Config{APIKey: "k", BaseURL: srv.URL, Model: "claude-sonnet-4-5"})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := p.Stream(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var gotErr string
	for c := range ch {
		if c.Error != "" {
			gotErr = c.Error
		}
	}
	if !containsAll(gotErr, "upstream overloaded") {
		t.Fatalf("Chunk.Error = %q, want upstream overloaded message preserved", gotErr)
	}
}

func TestResilientProvider_HalfOpenSingleProbe(t *testing.T) {
	rp, err := NewResilientProvider(&dummyFailProvider{}, ResilientConfig{
		CircuitThreshold:    1,
		CircuitRecoverAfter: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	rp.state.Store(int32(circuitOpen))
	rp.lastFail.Store(time.Now().Add(-20 * time.Millisecond).UnixNano())

	var allowed atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := rp.checkCircuit(); err == nil {
				allowed.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := allowed.Load(); got != 1 {
		t.Fatalf("half-open allowed %d concurrent probes, want exactly 1", got)
	}
}

type dummyFailProvider struct{}

func (dummyFailProvider) Complete(context.Context, *CompletionRequest) (*CompletionResponse, error) {
	return nil, errors.New("fail")
}
func (dummyFailProvider) Stream(context.Context, *CompletionRequest) (<-chan Chunk, error) {
	return nil, errors.New("fail")
}
func (dummyFailProvider) CallTools(context.Context, *ToolCallRequest) (*ToolCallResponse, error) {
	return nil, errors.New("fail")
}
func (dummyFailProvider) Info() ModelInfo { return ModelInfo{Name: "dummy"} }
