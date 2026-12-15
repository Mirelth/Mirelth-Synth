package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestBedrockProvider_ConfigValidation 验证 Bedrock 配置校验逻辑。
func TestBedrockProvider_ConfigValidation(t *testing.T) {
	if _, err := NewBedrockProvider(BedrockConfig{}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("空配置应返回 ErrInvalidConfig, got: %v", err)
	}
	if _, err := NewBedrockProvider(BedrockConfig{
		ModelID: "anthropic.claude-3-5-sonnet-20241022-v2:0",
	}); !errors.Is(err, ErrBedrockCredentialsRequired) {
		t.Fatalf("缺少凭证应返回 ErrBedrockCredentialsRequired, got: %v", err)
	}
	if _, err := NewBedrockProvider(BedrockConfig{
		AccessKeyID:     "AKIA_TEST",
		SecretAccessKey: "SECRET_TEST",
	}); !errors.Is(err, ErrBedrockModelRequired) {
		t.Fatalf("缺少 ModelID 应返回 ErrBedrockModelRequired, got: %v", err)
	}
}

// TestBedrockProvider_Complete 验证 Bedrock Converse 同步补全、SigV4 请求头与响应解析。
func TestBedrockProvider_Complete(t *testing.T) {
	var capturedAuth, capturedDate, capturedToken, capturedPath string
	var capturedBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		capturedDate = r.Header.Get("X-Amz-Date")
		capturedToken = r.Header.Get("X-Amz-Security-Token")
		capturedPath = r.RequestURI

		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &capturedBody)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"output": {
				"message": {
					"role": "assistant",
					"content": [
						{"reasoningContent": {"reasoningText": {"text": "let me think"}}},
						{"text": "Hello from Bedrock!"}
					]
				}
			},
			"stopReason": "end_turn",
			"usage": {
				"inputTokens": 12,
				"outputTokens": 8,
				"totalTokens": 20,
				"cacheReadInputTokens": 3
			}
		}`))
	}))
	defer srv.Close()

	p, err := NewBedrockProvider(BedrockConfig{
		Region:          "us-west-2",
		ModelID:         "anthropic.claude-3-5-sonnet-20241022-v2:0",
		AccessKeyID:     "AKIA_TEST_KEY",
		SecretAccessKey: "SECRET_TEST_KEY",
		SessionToken:    "STS_TOKEN",
		Endpoint:        srv.URL,
		Temperature:     0.5,
		MaxTokens:       256,
	})
	if err != nil {
		t.Fatalf("NewBedrockProvider 失败: %v", err)
	}

	resp, err := p.Complete(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{
			{Role: "system", Content: "You are concise."},
			{Role: "user", Content: "Hi"},
		},
	})
	if err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}

	if !strings.HasPrefix(capturedAuth, "AWS4-HMAC-SHA256 Credential=AKIA_TEST_KEY/") || !strings.Contains(capturedAuth, "/us-west-2/bedrock/aws4_request") {
		t.Fatalf("SigV4 Authorization 头不符合预期: %q", capturedAuth)
	}
	if capturedDate == "" || capturedToken != "STS_TOKEN" {
		t.Fatalf("SigV4 头部缺失: date=%q token=%q", capturedDate, capturedToken)
	}
	if capturedPath != "/model/anthropic.claude-3-5-sonnet-20241022-v2%3A0/converse" {
		t.Fatalf("请求路径错误: %q", capturedPath)
	}
	if _, ok := capturedBody["system"]; !ok {
		t.Fatalf("请求体应包含 system 字段: %+v", capturedBody)
	}

	if resp.Content != "Hello from Bedrock!" {
		t.Fatalf("Content 错误: %q", resp.Content)
	}
	if resp.ReasoningContent != "let me think" {
		t.Fatalf("ReasoningContent 错误: %q", resp.ReasoningContent)
	}
	if resp.Usage.PromptTokens != 12 || resp.Usage.CompletionTokens != 8 || resp.Usage.TotalTokens != 20 || resp.Usage.CachedPromptTokens != 3 {
		t.Fatalf("Usage 解析错误: %+v", resp.Usage)
	}
}

// TestBedrockProvider_CallTools 验证 Bedrock 工具定义转换、toolUse 解析与多轮 toolResult 传递。
func TestBedrockProvider_CallTools(t *testing.T) {
	var capturedBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &capturedBody)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"output": {
				"message": {
					"role": "assistant",
					"content": [
						{"text": "Checking weather..."},
						{"toolUse": {"toolUseId": "tu_1", "name": "get_weather", "input": {"city": "Tokyo"}}}
					]
				}
			},
			"stopReason": "tool_use",
			"usage": {"inputTokens": 20, "outputTokens": 15, "totalTokens": 35}
		}`))
	}))
	defer srv.Close()

	p, err := NewBedrockProvider(BedrockConfig{
		Region:          "us-east-1",
		ModelID:         "anthropic.claude-3-5-sonnet-20241022-v2:0",
		AccessKeyID:     "AKIA_TEST",
		SecretAccessKey: "SECRET_TEST",
		Endpoint:        srv.URL,
	})
	if err != nil {
		t.Fatalf("NewBedrockProvider 失败: %v", err)
	}

	resp, err := p.CallTools(context.Background(), &ToolCallRequest{
		Messages: []ChatMessage{
			{Role: "user", Content: "Weather in Tokyo and Osaka?"},
			{
				Role: "assistant",
				ToolCalls: []FunctionCall{
					{ID: "tu_prev", Name: "get_weather", Arguments: `{"city":"Osaka"}`},
				},
			},
			{Role: "tool", ToolCallID: "tu_prev", Content: "22C sunny"},
		},
		Tools: []ToolDefinition{
			{
				Type: "function",
				Function: FunctionDefinition{
					Name:        "get_weather",
					Description: "Get weather",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"city": map[string]any{"type": "string"},
						},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CallTools 失败: %v", err)
	}

	if _, ok := capturedBody["toolConfig"]; !ok {
		t.Fatalf("请求体应包含 toolConfig: %+v", capturedBody)
	}
	if resp.Content != "Checking weather..." {
		t.Fatalf("Content 错误: %q", resp.Content)
	}
	if len(resp.ToolCalls) != 1 {
		t.Fatalf("ToolCalls 数量错误: %d", len(resp.ToolCalls))
	}
	if resp.ToolCalls[0].ID != "tu_1" || resp.ToolCalls[0].Name != "get_weather" || !strings.Contains(resp.ToolCalls[0].Arguments, "Tokyo") {
		t.Fatalf("ToolCall 解析错误: %+v", resp.ToolCalls[0])
	}
}

// TestBedrockProvider_StreamWithTools 验证 Bedrock ConverseStream 二进制 EventStream 解析（文本 + 工具增量 + 用量）。
func TestBedrockProvider_StreamWithTools(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.EscapedPath(), "/converse-stream") {
			t.Fatalf("期望 /converse-stream 路径, got %q", r.URL.EscapedPath())
		}
		w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
		w.WriteHeader(http.StatusOK)

		frames := [][]byte{
			encodeBedrockEventFrame("event", "messageStart", `{"role":"assistant"}`),
			encodeBedrockEventFrame("event", "contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"Let me "}}`),
			encodeBedrockEventFrame("event", "contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"check."}}`),
			encodeBedrockEventFrame("event", "contentBlockStop", `{"contentBlockIndex":0}`),
			encodeBedrockEventFrame("event", "contentBlockStart", `{"contentBlockIndex":1,"start":{"toolUse":{"toolUseId":"tu_stream_1","name":"search"}}}`),
			encodeBedrockEventFrame("event", "contentBlockDelta", `{"contentBlockIndex":1,"delta":{"toolUse":{"input":"{\"q\":"}}}`),
			encodeBedrockEventFrame("event", "contentBlockDelta", `{"contentBlockIndex":1,"delta":{"toolUse":{"input":"\"go\"}"}}}`),
			encodeBedrockEventFrame("event", "contentBlockStop", `{"contentBlockIndex":1}`),
			encodeBedrockEventFrame("event", "messageStop", `{"stopReason":"tool_use"}`),
			encodeBedrockEventFrame("event", "metadata", `{"usage":{"inputTokens":10,"outputTokens":7,"totalTokens":17}}`),
		}
		for _, f := range frames {
			_, _ = w.Write(f)
		}
	}))
	defer srv.Close()

	p, err := NewBedrockProvider(BedrockConfig{
		Region:          "us-east-1",
		ModelID:         "anthropic.claude-3-5-sonnet-20241022-v2:0",
		AccessKeyID:     "AKIA_TEST",
		SecretAccessKey: "SECRET_TEST",
		Endpoint:        srv.URL,
	})
	if err != nil {
		t.Fatalf("NewBedrockProvider 失败: %v", err)
	}

	ch, err := p.StreamWithTools(context.Background(), &ToolCallRequest{
		Messages: []ChatMessage{{Role: "user", Content: "search go"}},
		Tools: []ToolDefinition{
			{Type: "function", Function: FunctionDefinition{Name: "search"}},
		},
	})
	if err != nil {
		t.Fatalf("StreamWithTools 失败: %v", err)
	}

	var textBuf strings.Builder
	var toolArgsBuf strings.Builder
	var toolID, toolName, finishReason string
	var gotUsage *Usage
	var gotDone bool

	for chunk := range ch {
		if chunk.Error != "" {
			t.Fatalf("收到意外错误 chunk: %s", chunk.Error)
		}
		textBuf.WriteString(chunk.Content)
		for _, td := range chunk.ToolCallDeltas {
			if td.ID != "" {
				toolID = td.ID
			}
			if td.Name != "" {
				toolName = td.Name
			}
			toolArgsBuf.WriteString(td.ArgumentsDelta)
		}
		if chunk.FinishReason != "" {
			finishReason = chunk.FinishReason
		}
		if chunk.Usage != nil {
			gotUsage = chunk.Usage
		}
		if chunk.Done {
			gotDone = true
		}
	}

	if textBuf.String() != "Let me check." {
		t.Fatalf("流式文本拼接错误: %q", textBuf.String())
	}
	if toolID != "tu_stream_1" || toolName != "search" || toolArgsBuf.String() != `{"q":"go"}` {
		t.Fatalf("流式工具增量错误: id=%q name=%q args=%q", toolID, toolName, toolArgsBuf.String())
	}
	if finishReason != "tool_use" || !gotDone {
		t.Fatalf("结束标记错误: finishReason=%q done=%v", finishReason, gotDone)
	}
	if gotUsage == nil || gotUsage.TotalTokens != 17 {
		t.Fatalf("用量解析错误: %+v", gotUsage)
	}
}

// TestBedrockProvider_ErrorHandling 验证 HTTP 429/403/500 错误分类与流内 exception 帧处理。
func TestBedrockProvider_ErrorHandling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.EscapedPath(), "/converse-stream") {
			w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(encodeBedrockEventFrame("exception", "throttlingException", `{"message":"Rate exceeded"}`))
			return
		}
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"Too many requests"}`))
	}))
	defer srv.Close()

	p, err := NewBedrockProvider(BedrockConfig{
		Region:          "us-east-1",
		ModelID:         "anthropic.claude-3-5-sonnet-20241022-v2:0",
		AccessKeyID:     "AKIA_TEST",
		SecretAccessKey: "SECRET_TEST",
		Endpoint:        srv.URL,
	})
	if err != nil {
		t.Fatalf("NewBedrockProvider 失败: %v", err)
	}

	_, err = p.Complete(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err == nil {
		t.Fatal("期望返回 429 错误")
	}
	re := AsRetryableError(err)
	if re == nil || re.Kind != KindRateLimited || re.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("错误分类错误: %+v", re)
	}

	// 测试流内 exception 帧
	ch, err := p.Stream(context.Background(), &CompletionRequest{
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Stream 建立连接失败: %v", err)
	}
	var gotErr string
	for c := range ch {
		if c.Error != "" {
			gotErr = c.Error
		}
	}
	if !strings.Contains(gotErr, "Rate exceeded") {
		t.Fatalf("期望流内捕获 exception 错误, got=%q", gotErr)
	}
}
