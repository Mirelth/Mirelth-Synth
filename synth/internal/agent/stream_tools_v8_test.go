package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/llm"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/tools"
)

func TestReActAgent_EventsSeq_StreamWithToolsAndThinking(t *testing.T) {
	var round atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if round.Add(1) == 1 {
			frames := []string{
				`data: {"choices":[{"delta":{"reasoning_content":"need echo"}}]}`,
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"tc_1","type":"function","function":{"name":"echo","arguments":"{\"msg\":"}}]}}]}`,
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"hi\"}"}}]},"finish_reason":"tool_calls"}]}`,
				`data: [DONE]`,
			}
			for _, f := range frames {
				_, _ = w.Write([]byte(f + "\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
			}
			return
		}
		frames := []string{
			`data: {"choices":[{"delta":{"content":"done: hi"},"finish_reason":"stop"}]}`,
			`data: [DONE]`,
		}
		for _, f := range frames {
			_, _ = w.Write([]byte(f + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	provider, err := llm.NewOpenAIProvider(llm.Config{APIKey: "k", BaseURL: srv.URL, Model: "gpt-4o-mini"})
	if err != nil {
		t.Fatal(err)
	}

	reg := tools.NewRegistry()
	_ = reg.Register(&simpleFuncTool{
		name: "echo",
		fn: func(ctx context.Context, args json.RawMessage) (*tools.Result, error) {
			return tools.NewResult(string(args)), nil
		},
	})

	ag := newReActAgent(ReActConfig{
		Name:         "StreamToolAgent",
		SystemPrompt: "sys",
		Model:        provider,
		MaxTurns:     5,
	})
	ag.WithToolkit(reg)

	var gotThinking, gotDelta, gotToolCall, gotToolResult, gotToken, gotComplete bool
	for ev, iterErr := range ag.EventsSeq(context.Background(), UserMessage("run echo")) {
		if iterErr != nil {
			t.Fatalf("EventsSeq error: %v", iterErr)
		}
		switch ev.Type {
		case StreamEventThinking:
			if ev.Content == "need echo" {
				gotThinking = true
			}
		case StreamEventToolCallDelta:
			gotDelta = true
		case StreamEventToolCall:
			gotToolCall = true
		case StreamEventToolResult:
			gotToolResult = true
		case StreamEventToken:
			if ev.Content == "done: hi" {
				gotToken = true
			}
		case StreamEventComplete:
			gotComplete = true
		}
	}

	if !gotThinking || !gotDelta || !gotToolCall || !gotToolResult || !gotToken || !gotComplete {
		t.Fatalf("missing expected events: thinking=%v delta=%v call=%v result=%v token=%v complete=%v",
			gotThinking, gotDelta, gotToolCall, gotToolResult, gotToken, gotComplete)
	}
}
