package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestVertexProvider_ConfigValidation 验证 Vertex AI 配置校验与默认值填充。
func TestVertexProvider_ConfigValidation(t *testing.T) {
	if _, err := NewVertexProvider(VertexConfig{}); !errors.Is(err, ErrVertexProjectRequired) {
		t.Fatalf("缺少 ProjectID 应返回 ErrVertexProjectRequired, got: %v", err)
	}
	if _, err := NewVertexProvider(VertexConfig{ProjectID: "my-proj"}); !errors.Is(err, ErrVertexCredentialsRequired) {
		t.Fatalf("缺少凭证应返回 ErrVertexCredentialsRequired, got: %v", err)
	}

	p, err := NewVertexProvider(VertexConfig{
		ProjectID:   "my-proj",
		AccessToken: "ya29.test",
	})
	if err != nil {
		t.Fatalf("NewVertexProvider 失败: %v", err)
	}
	if p.config.Location != "us-central1" || p.config.Model != "gemini-2.0-flash" || p.config.Publisher != "google" {
		t.Fatalf("默认值填充错误: %+v", p.config)
	}
	if p.config.BaseURL != "https://us-central1-aiplatform.googleapis.com" {
		t.Fatalf("默认 BaseURL 错误: %q", p.config.BaseURL)
	}
	if info := p.Info(); info.Provider != "vertex" || !info.SupportsTools || !info.SupportsStreaming {
		t.Fatalf("ModelInfo 不符合预期: %+v", info)
	}
}

// TestVertexProvider_Complete 验证 Vertex AI generateContent 同步补全与 Bearer 鉴权。
func TestVertexProvider_Complete(t *testing.T) {
	var capturedAuth, capturedPath string
	var capturedBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		capturedPath = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &capturedBody)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"candidates": [{
				"content": {
					"role": "model",
					"parts": [
						{"text": "thinking step", "thought": true},
						{"text": "Hello from Vertex!"}
					]
				},
				"finishReason": "STOP"
			}],
			"usageMetadata": {
				"promptTokenCount": 14,
				"candidatesTokenCount": 9,
				"totalTokenCount": 23,
				"thoughtsTokenCount": 4
			}
		}`))
	}))
	defer srv.Close()

	p, err := NewVertexProvider(VertexConfig{
		ProjectID:   "proj-123",
		Location:    "asia-east1",
		Model:       "gemini-2.5-flash",
		AccessToken: "ya29.static-token",
		BaseURL:     srv.URL,
	})
	if err != nil {
		t.Fatalf("NewVertexProvider 失败: %v", err)
	}

	resp, err := p.Complete(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{
			{Role: "system", Content: "Be helpful."},
			{Role: "user", Content: "Hi"},
		},
		Thinking: &ThinkingConfig{Enabled: true, BudgetTokens: 1024},
	})
	if err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}

	if capturedAuth != "Bearer ya29.static-token" {
		t.Fatalf("Authorization 头错误: %q", capturedAuth)
	}
	wantPath := "/v1/projects/proj-123/locations/asia-east1/publishers/google/models/gemini-2.5-flash:generateContent"
	if capturedPath != wantPath {
		t.Fatalf("请求路径错误:\n got: %q\nwant: %q", capturedPath, wantPath)
	}
	if _, ok := capturedBody["systemInstruction"]; !ok {
		t.Fatalf("请求体应包含 systemInstruction: %+v", capturedBody)
	}
	if resp.Content != "Hello from Vertex!" || resp.ReasoningContent != "thinking step" {
		t.Fatalf("响应解析错误: %+v", resp)
	}
	if resp.Usage.TotalTokens != 23 || resp.Usage.ReasoningTokens != 4 {
		t.Fatalf("Usage 解析错误: %+v", resp.Usage)
	}
}

// TestVertexProvider_TokenProvider 验证动态 TokenProvider 回调与错误传播。
func TestVertexProvider_TokenProvider(t *testing.T) {
	var callCount atomic.Int32
	var lastAuth string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]}}]}`))
	}))
	defer srv.Close()

	p, err := NewVertexProvider(VertexConfig{
		ProjectID: "proj-1",
		BaseURL:   srv.URL,
		TokenProvider: func(ctx context.Context) (string, error) {
			n := callCount.Add(1)
			return fmt.Sprintf("dynamic-tok-%d", n), nil
		},
	})
	if err != nil {
		t.Fatalf("NewVertexProvider 失败: %v", err)
	}

	if _, err := p.Complete(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{{Role: "user", Content: "1"}},
	}); err != nil {
		t.Fatalf("第一次 Complete 失败: %v", err)
	}
	if lastAuth != "Bearer dynamic-tok-1" {
		t.Fatalf("期望使用 dynamic-tok-1, got %q", lastAuth)
	}

	if _, err := p.Complete(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{{Role: "user", Content: "2"}},
	}); err != nil {
		t.Fatalf("第二次 Complete 失败: %v", err)
	}
	if lastAuth != "Bearer dynamic-tok-2" {
		t.Fatalf("期望每次调用刷新 Token, got %q", lastAuth)
	}

	// TokenProvider 返回错误时应直接失败且不发 HTTP 请求
	pErr, _ := NewVertexProvider(VertexConfig{
		ProjectID: "proj-1",
		BaseURL:   srv.URL,
		TokenProvider: func(ctx context.Context) (string, error) {
			return "", errors.New("metadata server unavailable")
		},
	})
	if _, err := pErr.Complete(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{{Role: "user", Content: "3"}},
	}); err == nil || !strings.Contains(err.Error(), "metadata server unavailable") {
		t.Fatalf("期望透传 TokenProvider 错误, got: %v", err)
	}
}

// TestVertexProvider_CallTools 验证 Vertex AI 工具定义与多轮 functionCall/functionResponse。
func TestVertexProvider_CallTools(t *testing.T) {
	var capturedBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &capturedBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"candidates": [{
				"content": {
					"role": "model",
					"parts": [
						{"text": "Calling tool"},
						{"functionCall": {"name": "lookup", "args": {"id": "42"}}}
					]
				}
			}],
			"usageMetadata": {"promptTokenCount": 10, "candidatesTokenCount": 6, "totalTokenCount": 16}
		}`))
	}))
	defer srv.Close()

	p, err := NewVertexProvider(VertexConfig{
		ProjectID:   "proj-tools",
		AccessToken: "tok",
		BaseURL:     srv.URL,
	})
	if err != nil {
		t.Fatalf("NewVertexProvider 失败: %v", err)
	}

	resp, err := p.CallTools(context.Background(), &ToolCallRequest{
		Messages: []ChatMessage{
			{Role: "user", Content: "lookup 41 and 42"},
			{Role: "assistant", ToolCalls: []FunctionCall{{ID: "fc_1", Name: "lookup", Arguments: `{"id":"41"}`}}},
			{Role: "tool", ToolCallID: "fc_1", Content: "found 41"},
		},
		Tools: []ToolDefinition{
			{
				Type: "function",
				Function: FunctionDefinition{
					Name:        "lookup",
					Description: "Lookup item",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"id": map[string]any{"type": "string"},
						},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CallTools 失败: %v", err)
	}

	if _, ok := capturedBody["tools"]; !ok {
		t.Fatalf("请求体应包含 tools: %+v", capturedBody)
	}
	if resp.Content != "Calling tool" || len(resp.ToolCalls) != 1 {
		t.Fatalf("ToolCallResponse 解析错误: %+v", resp)
	}
	if resp.ToolCalls[0].Name != "lookup" || !strings.Contains(resp.ToolCalls[0].Arguments, "42") {
		t.Fatalf("ToolCall 内容错误: %+v", resp.ToolCalls[0])
	}
}

// TestVertexProvider_StreamWithTools 验证 Vertex AI SSE 流式文本、思考与工具调用解析。
func TestVertexProvider_StreamWithTools(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.RequestURI, ":streamGenerateContent?alt=sse") {
			t.Fatalf("期望 :streamGenerateContent?alt=sse, got %q", r.RequestURI)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		events := []string{
			`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"plan...","thought":true}]}}]}`,
			`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Hello "}]}}]}`,
			`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"world"},{"functionCall":{"name":"ping","args":{"host":"127.0.0.1"}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":4,"totalTokenCount":9}}`,
		}
		for _, ev := range events {
			_, _ = w.Write([]byte(ev + "\n\n"))
		}
	}))
	defer srv.Close()

	p, err := NewVertexProvider(VertexConfig{
		ProjectID:   "proj-stream",
		AccessToken: "tok",
		BaseURL:     srv.URL,
	})
	if err != nil {
		t.Fatalf("NewVertexProvider 失败: %v", err)
	}

	ch, err := p.StreamWithTools(context.Background(), &ToolCallRequest{
		Messages: []ChatMessage{{Role: "user", Content: "ping"}},
		Tools:    []ToolDefinition{{Type: "function", Function: FunctionDefinition{Name: "ping"}}},
	})
	if err != nil {
		t.Fatalf("StreamWithTools 失败: %v", err)
	}

	var textBuf, thinkBuf strings.Builder
	var toolDeltas []ToolCallDelta
	var gotDone bool
	var gotUsage *Usage

	for chunk := range ch {
		if chunk.Error != "" {
			t.Fatalf("收到意外错误 chunk: %s", chunk.Error)
		}
		textBuf.WriteString(chunk.Content)
		thinkBuf.WriteString(chunk.ReasoningDelta)
		toolDeltas = append(toolDeltas, chunk.ToolCallDeltas...)
		if chunk.Usage != nil {
			gotUsage = chunk.Usage
		}
		if chunk.Done {
			gotDone = true
		}
	}

	if thinkBuf.String() != "plan..." {
		t.Fatalf("ReasoningDelta 错误: %q", thinkBuf.String())
	}
	if textBuf.String() != "Hello world" {
		t.Fatalf("流式文本错误: %q", textBuf.String())
	}
	if len(toolDeltas) != 1 || toolDeltas[0].Name != "ping" || !strings.Contains(toolDeltas[0].ArgumentsDelta, "127.0.0.1") {
		t.Fatalf("流式工具调用错误: %+v", toolDeltas)
	}
	if !gotDone || gotUsage == nil || gotUsage.TotalTokens != 9 {
		t.Fatalf("结束标记或用量错误: done=%v usage=%+v", gotDone, gotUsage)
	}
}

// TestVertexProvider_ErrorHandling 验证 Vertex AI HTTP 401 鉴权错误分类。
func TestVertexProvider_ErrorHandling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":401,"message":"invalid bearer token","status":"UNAUTHENTICATED"}}`))
	}))
	defer srv.Close()

	p, err := NewVertexProvider(VertexConfig{
		ProjectID:   "proj-err",
		AccessToken: "expired",
		BaseURL:     srv.URL,
	})
	if err != nil {
		t.Fatalf("NewVertexProvider 失败: %v", err)
	}

	_, err = p.Complete(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err == nil {
		t.Fatal("期望返回 401 错误")
	}
	re := AsRetryableError(err)
	if re == nil || re.Kind != KindAuthError || re.IsRetryable() {
		t.Fatalf("错误分类错误: %+v", re)
	}
}
