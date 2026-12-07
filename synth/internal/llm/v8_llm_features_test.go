package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAI_StreamWithTools_DeltasReasoningAndCachedUsage(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &captured)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		frames := []string{
			`data: {"choices":[{"delta":{"reasoning_content":"think "}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"go.mod\"}"}}]},"finish_reason":"tool_calls"}]}`,
			`data: {"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":25,"total_tokens":125,"prompt_tokens_details":{"cached_tokens":80},"completion_tokens_details":{"reasoning_tokens":10}}}`,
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

	p, err := NewOpenAIProvider(Config{APIKey: "k", BaseURL: srv.URL, Model: "o3-mini"})
	if err != nil {
		t.Fatal(err)
	}
	var tsp ToolStreamProvider = p
	ch, err := tsp.StreamWithTools(context.Background(), &ToolCallRequest{
		Messages: []ChatMessage{{Role: "user", Content: "check go.mod"}},
		Tools: []ToolDefinition{{
			Type:     "function",
			Function: FunctionDefinition{Name: "read_file", Description: "read", Parameters: map[string]any{"type": "object"}},
		}},
		Thinking: &ThinkingConfig{Enabled: true, Effort: "medium"},
	})
	if err != nil {
		t.Fatalf("StreamWithTools failed: %v", err)
	}

	var reasoning strings.Builder
	var argsBuf strings.Builder
	var callName, callID, finish string
	var gotUsage *Usage
	for c := range ch {
		if c.Error != "" {
			t.Fatalf("unexpected stream error: %s", c.Error)
		}
		if c.ReasoningDelta != "" {
			reasoning.WriteString(c.ReasoningDelta)
		}
		for _, d := range c.ToolCallDeltas {
			if d.ID != "" {
				callID = d.ID
			}
			if d.Name != "" {
				callName = d.Name
			}
			argsBuf.WriteString(d.ArgumentsDelta)
		}
		if c.FinishReason != "" {
			finish = c.FinishReason
		}
		if c.Usage != nil {
			gotUsage = c.Usage
		}
	}

	if captured["reasoning_effort"] != "medium" {
		t.Fatalf("expected reasoning_effort=medium, got %v", captured["reasoning_effort"])
	}
	if reasoning.String() != "think " {
		t.Fatalf("unexpected reasoning: %q", reasoning.String())
	}
	if callID != "call_1" || callName != "read_file" || argsBuf.String() != `{"path":"go.mod"}` {
		t.Fatalf("unexpected tool deltas: id=%s name=%s args=%s", callID, callName, argsBuf.String())
	}
	if finish != "tool_calls" {
		t.Fatalf("unexpected finish_reason: %q", finish)
	}
	if gotUsage == nil || gotUsage.CachedPromptTokens != 80 || gotUsage.ReasoningTokens != 10 {
		t.Fatalf("unexpected usage: %+v", gotUsage)
	}
}

func TestOpenAI_ResponsesAPI(t *testing.T) {
	var hitPath string
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &captured)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"resp_1",
			"model":"gpt-4o",
			"output":[
				{"type":"reasoning","summary":[{"type":"summary_text","text":"checked step 1"}]},
				{"type":"function_call","call_id":"fc_1","name":"scan","arguments":"{\"dir\":\".\"}"},
				{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}
			],
			"usage":{"input_tokens":50,"output_tokens":12,"total_tokens":62,"input_tokens_details":{"cached_tokens":40},"output_tokens_details":{"reasoning_tokens":5}}
		}`))
	}))
	defer srv.Close()

	p, err := NewOpenAIProvider(Config{APIKey: "k", BaseURL: srv.URL, Model: "gpt-4o"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := p.CallTools(context.Background(), &ToolCallRequest{
		Messages: []ChatMessage{
			{Role: "system", Content: "be concise"},
			{Role: "user", Content: "scan repo"},
		},
		Tools: []ToolDefinition{{
			Type:     "function",
			Function: FunctionDefinition{Name: "scan", Description: "scan", Parameters: map[string]any{"type": "object"}},
		}},
		Thinking:        &ThinkingConfig{Enabled: true, Effort: "high"},
		UseResponsesAPI: true,
	})
	if err != nil {
		t.Fatalf("CallTools ResponsesAPI failed: %v", err)
	}
	if hitPath != "/responses" {
		t.Fatalf("expected /responses endpoint, got %s", hitPath)
	}
	if captured["instructions"] != "be concise" {
		t.Fatalf("expected instructions, got %v", captured["instructions"])
	}
	if resp.Content != "done" || resp.ReasoningContent != "checked step 1" {
		t.Fatalf("unexpected content/reasoning: %+v", resp)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "fc_1" || resp.ToolCalls[0].Name != "scan" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if resp.Usage.CachedPromptTokens != 40 || resp.Usage.ReasoningTokens != 5 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
}

func TestAnthropic_CachingThinkingAndStreamWithTools(t *testing.T) {
	var completeReq map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		if payload["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			frames := []string{
				`data: {"type":"message_start","message":{"usage":{"input_tokens":120,"cache_read_input_tokens":90,"cache_creation_input_tokens":30}}}`,
				`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"stepA"}}`,
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_xyz"}}`,
				`data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"calc"}}`,
				`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"x\":1}"}}`,
				`data: {"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`,
				`data: {"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"ok"}}`,
				`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":15}}`,
				`data: {"type":"message_stop"}`,
			}
			for _, f := range frames {
				_, _ = w.Write([]byte(f + "\n\n"))
			}
			return
		}
		completeReq = payload
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"msg_1",
			"model":"claude-sonnet-4-20250514",
			"content":[
				{"type":"thinking","thinking":"deep","signature":"sig_1"},
				{"type":"text","text":"answer"}
			],
			"usage":{"input_tokens":20,"output_tokens":10,"cache_read_input_tokens":12,"cache_creation_input_tokens":8}
		}`))
	}))
	defer srv.Close()

	p, err := NewAnthropicProvider(Config{APIKey: "k", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := p.Complete(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{
			{Role: "system", Content: "sys", CacheControl: &CacheControl{Type: "ephemeral"}},
			{Role: "assistant", Content: "prev", ReasoningContent: "r0", ThinkingSignature: "sig0"},
			{Role: "user", Content: "hi", CacheControl: &CacheControl{Type: "ephemeral"}},
		},
		Thinking: &ThinkingConfig{Enabled: true, BudgetTokens: 2048},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "answer" || resp.ReasoningContent != "deep" || resp.ThinkingSignature != "sig_1" {
		t.Fatalf("unexpected complete resp: %+v", resp)
	}
	if resp.Usage.CachedPromptTokens != 12 || resp.Usage.CacheCreationTokens != 8 {
		t.Fatalf("unexpected cache usage: %+v", resp.Usage)
	}
	if completeReq["thinking"] == nil || completeReq["system"] == nil {
		t.Fatalf("expected thinking and structured system block, got %v", completeReq)
	}

	var tsp ToolStreamProvider = p
	ch, err := tsp.StreamWithTools(context.Background(), &ToolCallRequest{
		Messages: []ChatMessage{{Role: "user", Content: "go"}},
		Tools:    []ToolDefinition{{Type: "function", Function: FunctionDefinition{Name: "calc"}}},
		Thinking: &ThinkingConfig{Enabled: true, BudgetTokens: 1024},
	})
	if err != nil {
		t.Fatal(err)
	}

	var thinking, text, args string
	var cachedRead, cachedCreate int
	for c := range ch {
		thinking += c.ReasoningDelta
		text += c.Content
		for _, d := range c.ToolCallDeltas {
			args += d.ArgumentsDelta
		}
		if c.Usage != nil {
			if c.Usage.CachedPromptTokens > 0 {
				cachedRead = c.Usage.CachedPromptTokens
			}
			if c.Usage.CacheCreationTokens > 0 {
				cachedCreate = c.Usage.CacheCreationTokens
			}
		}
	}
	if thinking != "stepA" || text != "ok" || args != `{"x":1}` {
		t.Fatalf("unexpected stream output: thinking=%q text=%q args=%q", thinking, text, args)
	}
	if cachedRead != 90 || cachedCreate != 30 {
		t.Fatalf("unexpected stream cache usage: read=%d create=%d", cachedRead, cachedCreate)
	}
}

func TestGemini_ThinkingCacheAndStreamWithTools(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "streamGenerateContent") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(`data: {"candidates":[{"content":{"parts":[{"thought":true,"text":"plan "},{"text":"hi"},{"functionCall":{"name":"lookup","args":{"k":"v"}}}]}}]}` + "\n\n"))
			_, _ = w.Write([]byte(`data: {"candidates":[{"content":{"parts":[]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":50,"candidatesTokenCount":10,"totalTokenCount":60,"cachedContentTokenCount":25,"thoughtsTokenCount":4}}` + "\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"thought":true,"text":"hmm"},{"text":"hello"}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5,"totalTokenCount":15,"cachedContentTokenCount":7,"thoughtsTokenCount":2}}`))
	}))
	defer srv.Close()

	p, err := NewGeminiProvider(Config{APIKey: "k", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := p.Complete(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "hello" || resp.ReasoningContent != "hmm" || resp.Usage.CachedPromptTokens != 7 || resp.Usage.ReasoningTokens != 2 {
		t.Fatalf("unexpected gemini complete: %+v", resp)
	}

	var tsp ToolStreamProvider = p
	ch, err := tsp.StreamWithTools(context.Background(), &ToolCallRequest{
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		Tools:    []ToolDefinition{{Type: "function", Function: FunctionDefinition{Name: "lookup"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var think, text, toolName string
	var cached int
	for c := range ch {
		think += c.ReasoningDelta
		text += c.Content
		for _, d := range c.ToolCallDeltas {
			toolName = d.Name
		}
		if c.Usage != nil && c.Usage.CachedPromptTokens > 0 {
			cached = c.Usage.CachedPromptTokens
		}
	}
	if think != "plan " || text != "hi" || toolName != "lookup" || cached != 25 {
		t.Fatalf("unexpected gemini stream: think=%q text=%q tool=%q cached=%d", think, text, toolName, cached)
	}
}

func TestResilientProvider_ImplementsToolStreamProvider(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}` + "\n\n"))
		_, _ = w.Write([]byte(`data: [DONE]` + "\n\n"))
	}))
	defer srv.Close()

	inner, err := NewOpenAIProvider(Config{APIKey: "k", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	rp, err := NewResilientProvider(inner, DefaultResilientConfig())
	if err != nil {
		t.Fatal(err)
	}
	var tsp ToolStreamProvider = rp
	ch, err := tsp.StreamWithTools(context.Background(), &ToolCallRequest{
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out string
	for c := range ch {
		out += c.Content
	}
	if out != "ok" {
		t.Fatalf("expected ok, got %q", out)
	}
}
