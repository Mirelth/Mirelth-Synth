package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
)

const (
	anthropicDefaultBaseURL    = "https://api.anthropic.com"
	anthropicAPIVersion        = "2023-06-01"
	defaultAnthropicMaxContext = 200000
	defaultAnthropicMaxTokens  = 4096
)

// AnthropicProvider 实现 Claude 系列模型调用
//
// v6.x（评估报告 §五.1）：嵌入 BaseProvider 复用共享 HTTP 底座
// （连接池 + 限流响应体 + 统一错误包装），消除重复的 doRequest。
type AnthropicProvider struct {
	config Config
	*BaseProvider
}

// NewAnthropicProvider 创建 Anthropic Claude Provider
func NewAnthropicProvider(cfg Config) (*AnthropicProvider, error) {
	if cfg.APIKey == "" {
		return nil, ErrAPIKeyRequired
	}

	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = anthropicDefaultBaseURL
	}
	cfg.BaseURL = strings.TrimRight(baseURL, "/")

	if cfg.Model == "" {
		cfg.Model = "claude-sonnet-4-20250514"
	}

	return &AnthropicProvider{
		config: cfg,
		// perf-v5 Task 6：共享 transport（连接池复用 + HTTP/2），
		// 统一由 BaseProvider 持有。
		BaseProvider: NewBaseProvider(defaultTimeout),
	}, nil
}

func (p *AnthropicProvider) Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	model := p.resolveModel(req)
	messages, systemVal := p.convertMessagesAny(req.Messages)

	anthReq := anthropicRequest{
		Model:     model,
		Messages:  messages,
		MaxTokens: p.resolveMaxTokens(req),
		System:    systemVal,
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		f32 := float32(*temp)
		anthReq.Temperature = &f32
	}
	if req.Thinking != nil && req.Thinking.Enabled {
		budget := req.Thinking.BudgetTokens
		if budget <= 0 {
			budget = 1024
		}
		anthReq.Thinking = &anthropicThinking{Type: "enabled", BudgetTokens: budget}
	}
	if len(req.Tools) > 0 {
		anthReq.Tools = convertAnthropicTools(req.Tools)
	}

	if req.ResponseFormat != nil {
		tool, choice, ok, err := p.buildStructuredOutputSafe(req.ResponseFormat)
		if err != nil {
			return nil, err
		}
		if ok {
			anthReq.Tools = append(anthReq.Tools, tool)
			anthReq.ToolChoice = &choice
		}
	}

	raw, err := p.doRequest(ctx, "/v1/messages", anthReq)
	if err != nil {
		return nil, err
	}

	var resp anthropicMessagesResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResponseParseFailed, err)
	}

	var textParts []string
	var thinkParts []string
	var thinkSig string
	for _, b := range resp.Content {
		switch b.Type {
		case "text":
			textParts = append(textParts, b.Text)
		case "thinking":
			thinkParts = append(thinkParts, b.Thinking)
			if b.Signature != "" {
				thinkSig = b.Signature
			}
		}
	}

	return &CompletionResponse{
		ID:                resp.ID,
		Model:             model,
		Content:           strings.Join(textParts, ""),
		Role:              "assistant",
		ReasoningContent:  strings.Join(thinkParts, ""),
		ThinkingSignature: thinkSig,
		Usage: Usage{
			PromptTokens:        resp.Usage.InputTokens,
			CompletionTokens:    resp.Usage.OutputTokens,
			TotalTokens:         resp.Usage.InputTokens + resp.Usage.OutputTokens,
			CachedPromptTokens:  resp.Usage.CacheReadInputTokens,
			CacheCreationTokens: resp.Usage.CacheCreationInputTokens,
		},
	}, nil
}

func (p *AnthropicProvider) Stream(ctx context.Context, req *CompletionRequest) (<-chan Chunk, error) {
	model := p.resolveModel(req)
	messages, systemVal := p.convertMessagesAny(req.Messages)

	anthReq := anthropicRequest{
		Model:     model,
		Messages:  messages,
		MaxTokens: p.resolveMaxTokens(req),
		System:    systemVal,
		Stream:    true,
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		f32 := float32(*temp)
		anthReq.Temperature = &f32
	}
	if req.Thinking != nil && req.Thinking.Enabled {
		budget := req.Thinking.BudgetTokens
		if budget <= 0 {
			budget = 1024
		}
		anthReq.Thinking = &anthropicThinking{Type: "enabled", BudgetTokens: budget}
	}
	if len(req.Tools) > 0 {
		anthReq.Tools = convertAnthropicTools(req.Tools)
	}

	return p.streamMessages(ctx, anthReq)
}

// StreamWithTools 支持流式输出文本、Extended Thinking 与工具调用参数 delta。
func (p *AnthropicProvider) StreamWithTools(ctx context.Context, req *ToolCallRequest) (<-chan Chunk, error) {
	model := p.config.Model
	if req.Model != "" {
		model = req.Model
	}
	messages, systemVal := p.convertMessagesAny(req.Messages)
	maxTok := p.resolveMaxTokens(&CompletionRequest{MaxTokens: req.MaxTokens})

	anthReq := anthropicRequest{
		Model:     model,
		Messages:  messages,
		MaxTokens: maxTok,
		System:    systemVal,
		Stream:    true,
		Tools:     convertAnthropicTools(req.Tools),
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		f32 := float32(*temp)
		anthReq.Temperature = &f32
	}
	if req.Thinking != nil && req.Thinking.Enabled {
		budget := req.Thinking.BudgetTokens
		if budget <= 0 {
			budget = 1024
		}
		anthReq.Thinking = &anthropicThinking{Type: "enabled", BudgetTokens: budget}
	}

	return p.streamMessages(ctx, anthReq)
}

func (p *AnthropicProvider) streamMessages(ctx context.Context, anthReq anthropicRequest) (<-chan Chunk, error) {
	headers := map[string]string{
		"x-api-key":         p.config.APIKey,
		"anthropic-version": anthropicAPIVersion,
	}
	resp, err := p.BaseProvider.DoStreamRequest(ctx, p.config.BaseURL+"/v1/messages", headers, anthReq, "anthropic")
	if err != nil {
		return nil, err
	}

	ch := make(chan Chunk, 32)
	go func() {
		defer close(ch)
		defer resp.Body.Close()

		// 跟踪 SSE content_block_start 的块索引到紧凑 tool index 的映射
		blockToToolIdx := make(map[int]int)
		nextToolIdx := 0
		var inputTokens, cacheRead, cacheCreate int

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
		for scanner.Scan() {
			select {
			case <-ctx.Done():
				return
			default:
			}

			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			data := strings.TrimPrefix(line, "data: ")

			var sseEvt anthropicSSEEvent
			if err := json.Unmarshal([]byte(data), &sseEvt); err != nil {
				continue
			}

			var chunk Chunk
			var emit bool
			switch sseEvt.Type {
			case "message_start":
				if sseEvt.Message != nil && sseEvt.Message.Usage != nil {
					u := sseEvt.Message.Usage
					inputTokens = u.InputTokens
					cacheRead = u.CacheReadInputTokens
					cacheCreate = u.CacheCreationInputTokens
					chunk = Chunk{
						Usage: &Usage{
							PromptTokens:        u.InputTokens,
							TotalTokens:         u.InputTokens,
							CachedPromptTokens:  u.CacheReadInputTokens,
							CacheCreationTokens: u.CacheCreationInputTokens,
						},
					}
					emit = true
				}
			case "content_block_start":
				if sseEvt.ContentBlock != nil && sseEvt.ContentBlock.Type == "tool_use" {
					idx := nextToolIdx
					nextToolIdx++
					blockToToolIdx[sseEvt.Index] = idx
					chunk = Chunk{
						ToolCallDeltas: []ToolCallDelta{{
							Index: idx,
							ID:    sseEvt.ContentBlock.ID,
							Name:  sseEvt.ContentBlock.Name,
						}},
					}
					emit = true
				}
			case "content_block_delta":
				if sseEvt.Delta != nil {
					switch sseEvt.Delta.Type {
					case "text", "text_delta":
						if sseEvt.Delta.Text != "" {
							chunk = Chunk{Content: sseEvt.Delta.Text}
							emit = true
						}
					case "thinking_delta":
						if sseEvt.Delta.Thinking != "" {
							chunk = Chunk{ReasoningDelta: sseEvt.Delta.Thinking}
							emit = true
						}
					case "input_json_delta":
						idx := sseEvt.Index
						if mapped, ok := blockToToolIdx[sseEvt.Index]; ok {
							idx = mapped
						}
						if sseEvt.Delta.PartialJSON != "" {
							chunk = Chunk{
								ToolCallDeltas: []ToolCallDelta{{
									Index:          idx,
									ArgumentsDelta: sseEvt.Delta.PartialJSON,
								}},
							}
							emit = true
						}
					}
				}
			case "message_delta":
				if sseEvt.Delta != nil && sseEvt.Delta.StopReason != "" {
					chunk.FinishReason = sseEvt.Delta.StopReason
					emit = true
				}
				if sseEvt.Usage != nil {
					chunk.Usage = &Usage{
						PromptTokens:        inputTokens,
						CompletionTokens:    sseEvt.Usage.OutputTokens,
						TotalTokens:         inputTokens + sseEvt.Usage.OutputTokens,
						CachedPromptTokens:  cacheRead,
						CacheCreationTokens: cacheCreate,
					}
					emit = true
				}
			case "message_stop":
				chunk = Chunk{Done: true}
				emit = true
			case "error":
				errMsg := "provider returned an error frame"
				if sseEvt.Error != nil && sseEvt.Error.Message != "" {
					if sseEvt.Error.Type != "" {
						errMsg = fmt.Sprintf("%s: %s", sseEvt.Error.Type, sseEvt.Error.Message)
					} else {
						errMsg = sseEvt.Error.Message
					}
				}
				chunk = Chunk{Error: errMsg, Done: true}
				emit = true
			}

			if !emit {
				continue
			}
			if !sendChunk(ctx, ch, chunk) {
				return
			}
			if chunk.Done {
				return
			}
		}
		if err := scanner.Err(); err != nil {
			slog.Warn("Anthropic 流式读取错误", "error", err)
		}
		select {
		case ch <- Chunk{Done: true}:
		case <-ctx.Done():
		}
	}()

	return ch, nil
}

func (p *AnthropicProvider) CallTools(ctx context.Context, req *ToolCallRequest) (*ToolCallResponse, error) {
	model := p.config.Model
	if req.Model != "" {
		model = req.Model
	}
	messages, systemVal := p.convertMessagesAny(req.Messages)

	anthReq := anthropicRequest{
		Model:     model,
		Messages:  messages,
		MaxTokens: p.resolveMaxTokens(&CompletionRequest{MaxTokens: req.MaxTokens}),
		System:    systemVal,
		Tools:     convertAnthropicTools(req.Tools),
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		f32 := float32(*temp)
		anthReq.Temperature = &f32
	}
	if req.Thinking != nil && req.Thinking.Enabled {
		budget := req.Thinking.BudgetTokens
		if budget <= 0 {
			budget = 1024
		}
		anthReq.Thinking = &anthropicThinking{Type: "enabled", BudgetTokens: budget}
	}

	raw, err := p.doRequest(ctx, "/v1/messages", anthReq)
	if err != nil {
		return nil, err
	}

	var resp anthropicMessagesResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResponseParseFailed, err)
	}

	result := &ToolCallResponse{
		Usage: Usage{
			PromptTokens:        resp.Usage.InputTokens,
			CompletionTokens:    resp.Usage.OutputTokens,
			TotalTokens:         resp.Usage.InputTokens + resp.Usage.OutputTokens,
			CachedPromptTokens:  resp.Usage.CacheReadInputTokens,
			CacheCreationTokens: resp.Usage.CacheCreationInputTokens,
		},
	}

	var textParts, thinkParts []string
	for _, block := range resp.Content {
		switch block.Type {
		case "text":
			textParts = append(textParts, block.Text)
		case "thinking":
			thinkParts = append(thinkParts, block.Thinking)
			if block.Signature != "" {
				result.ThinkingSignature = block.Signature
			}
		case "tool_use":
			argsStr := ""
			if len(block.Input) > 0 {
				argsStr = strings.TrimSpace(string(block.Input))
				// 若旧 mock 返回 JSON 字符串，做兼容解包
				if strings.HasPrefix(argsStr, `"`) {
					var s string
					if json.Unmarshal(block.Input, &s) == nil {
						argsStr = s
					}
				}
			}
			result.ToolCalls = append(result.ToolCalls, FunctionCall{
				ID:        block.ID,
				Name:      block.Name,
				Arguments: argsStr,
			})
		}
	}
	result.Content = strings.Join(textParts, "")
	result.ReasoningContent = strings.Join(thinkParts, "")

	return result, nil
}

func (p *AnthropicProvider) Info() ModelInfo {
	contextSizes := map[string]int{
		"claude-sonnet-4-20250514":   200000,
		"claude-3-5-sonnet-20241022": 200000,
		"claude-3-5-haiku-20241022":  200000,
		"claude-3-opus-20240229":     200000,
		"claude-3-haiku-20240307":    200000,
	}
	maxCtx := defaultAnthropicMaxContext
	if c, ok := contextSizes[p.config.Model]; ok {
		maxCtx = c
	}
	return ModelInfo{
		Name:              p.config.Model,
		Provider:          "anthropic",
		MaxContext:        maxCtx,
		SupportsTools:     true,
		SupportsStreaming: true,
	}
}

// ===== 内部方法 =====

// doRequest 委托 BaseProvider.DoRequestCustom 复用共享 HTTP 底座。
//
// v6.x：错误封装行为保持不变（NewHTTPError 统一包装），但 HTTP client /
// 响应体限流读取逻辑不再重复实现。
func (p *AnthropicProvider) doRequest(ctx context.Context, path string, body any) (json.RawMessage, error) {
	headers := map[string]string{
		"x-api-key":         p.config.APIKey,
		"anthropic-version": anthropicAPIVersion,
	}
	raw, err := p.BaseProvider.DoRequestCustom(ctx, p.config.BaseURL+path, "POST", headers, body, "anthropic")
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func convertAnthropicTools(tools []ToolDefinition) []anthropicTool {
	out := make([]anthropicTool, len(tools))
	for i, t := range tools {
		out[i] = anthropicTool{
			Name:        t.Function.Name,
			Description: t.Function.Description,
			InputSchema: t.Function.Parameters,
		}
	}
	return out
}

// convertMessages 将通用 ChatMessage 转换为 Anthropic 格式（保留旧签名供单测使用）。
func (p *AnthropicProvider) convertMessages(msgs []ChatMessage) ([]anthropicMessage, string) {
	var systemMsg string
	result := make([]anthropicMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.Role == "system" {
			systemMsg = m.Content
			continue
		}
		result = append(result, anthropicMessage{
			Role:    m.Role,
			Content: m.Content,
		})
	}
	return result, systemMsg
}

// convertMessagesAny 支持 Prompt Caching（cache_control）、Thinking block 与多轮工具结果的转换。
func (p *AnthropicProvider) convertMessagesAny(msgs []ChatMessage) ([]anthropicMessage, any) {
	var systemBlocks []map[string]any
	var systemStr string
	hasStructuredSystem := false

	result := make([]anthropicMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.Role == "system" {
			if m.CacheControl != nil {
				hasStructuredSystem = true
				systemBlocks = append(systemBlocks, map[string]any{
					"type":          "text",
					"text":          m.Content,
					"cache_control": m.CacheControl,
				})
			} else {
				systemStr = m.Content
				systemBlocks = append(systemBlocks, map[string]any{
					"type": "text",
					"text": m.Content,
				})
			}
			continue
		}

		if m.Role == "tool" {
			block := map[string]any{
				"type":        "tool_result",
				"tool_use_id": m.ToolCallID,
				"content":     m.Content,
			}
			if m.IsToolError {
				block["is_error"] = true
			}
			if m.CacheControl != nil {
				block["cache_control"] = m.CacheControl
			}
			result = append(result, anthropicMessage{
				Role:    "user",
				Content: []map[string]any{block},
			})
			continue
		}

		if m.CacheControl == nil && m.ReasoningContent == "" && len(m.ToolCalls) == 0 {
			result = append(result, anthropicMessage{
				Role:    m.Role,
				Content: m.Content,
			})
			continue
		}

		var blocks []map[string]any
		if m.Role == "assistant" && m.ReasoningContent != "" {
			tb := map[string]any{
				"type":     "thinking",
				"thinking": m.ReasoningContent,
			}
			if m.ThinkingSignature != "" {
				tb["signature"] = m.ThinkingSignature
			}
			blocks = append(blocks, tb)
		}
		if m.Content != "" || len(m.ToolCalls) == 0 {
			b := map[string]any{
				"type": "text",
				"text": m.Content,
			}
			if m.CacheControl != nil {
				b["cache_control"] = m.CacheControl
			}
			blocks = append(blocks, b)
		}
		for _, tc := range m.ToolCalls {
			var inputObj any = map[string]any{}
			if tc.Arguments != "" {
				_ = json.Unmarshal([]byte(tc.Arguments), &inputObj)
			}
			blocks = append(blocks, map[string]any{
				"type":  "tool_use",
				"id":    tc.ID,
				"name":  tc.Name,
				"input": inputObj,
			})
		}
		result = append(result, anthropicMessage{
			Role:    m.Role,
			Content: blocks,
		})
	}

	if hasStructuredSystem {
		return result, systemBlocks
	}
	if systemStr != "" {
		return result, systemStr
	}
	return result, nil
}

func (p *AnthropicProvider) resolveModel(req *CompletionRequest) string {
	if req != nil && req.Model != "" {
		return req.Model
	}
	return p.config.Model
}

func (p *AnthropicProvider) resolveMaxTokens(req *CompletionRequest) int {
	if req != nil && req.MaxTokens > 0 {
		return req.MaxTokens
	}
	if p.config.MaxTokens > 0 {
		return p.config.MaxTokens
	}
	return defaultAnthropicMaxTokens
}

// buildStructuredOutputSafe 构建结构化输出 tool（perf-v6 round 4 Task 1），
// 对所有 ResponseFormat 形态安全（P0 修复）。
//
// 语义矩阵：
//   - rf == nil 或 Type == text：不注入（ok=false, err=nil）；
//   - Type == json_object 且 JSONSchema == nil：Anthropic 无原生 json_object
//     模式，注入通用兜底 tool（宽松 object schema）保证结构化意图不丢失，
//     不再像旧实现那样 nil deref panic；
//   - Type == json_schema 且 JSONSchema == nil：调用方错误，返回明确 error；
//   - JSONSchema != nil：按 schema 构建（原行为）。
func (p *AnthropicProvider) buildStructuredOutputSafe(rf *ResponseFormat) (tool anthropicTool, choice anthropicToolChoice, ok bool, err error) {
	if rf == nil || rf.Type == ResponseFormatText {
		return anthropicTool{}, anthropicToolChoice{}, false, nil
	}
	if rf.JSONSchema == nil {
		if rf.Type == ResponseFormatJSONObject {
			// 通用兜底：宽松 object schema + 明确描述，引导模型返回 JSON。
			tool = anthropicTool{
				Name:        "structured_output",
				Description: "Return the response as a single JSON object.",
				InputSchema: map[string]any{"type": "object"},
			}
			choice = anthropicToolChoice{Type: "tool", Name: tool.Name}
			return tool, choice, true, nil
		}
		// json_schema 模式缺少 schema 定义属无效请求。
		return anthropicTool{}, anthropicToolChoice{}, false,
			fmt.Errorf("llm: anthropic structured output requires JSONSchema when ResponseFormat.Type=%q", rf.Type)
	}
	schemaName := rf.JSONSchema.Name
	if schemaName == "" {
		schemaName = "structured_output"
	}
	tool = anthropicTool{
		Name:        schemaName,
		Description: rf.JSONSchema.Description,
		InputSchema: rf.JSONSchema.Schema,
	}
	choice = anthropicToolChoice{
		Type: "tool",
		Name: schemaName,
	}
	return tool, choice, true, nil
}

// ===== Anthropic API 响应类型 =====

type anthropicMessagesResponse struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Role    string `json:"role"`
	Content []struct {
		Type      string          `json:"type"`
		Text      string          `json:"text,omitempty"`
		Thinking  string          `json:"thinking,omitempty"`
		Signature string          `json:"signature,omitempty"`
		ID        string          `json:"id,omitempty"`
		Name      string          `json:"name,omitempty"`
		Input     json.RawMessage `json:"input,omitempty"`
	} `json:"content"`
	Model string `json:"model"`
	Usage struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens,omitempty"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens,omitempty"`
	} `json:"usage"`
	StopReason string `json:"stop_reason,omitempty"`
}

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

// anthropicMessage 单条消息 typed struct（Content 支持 string 或内容块切片）
type anthropicMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type anthropicThinking struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

// anthropicRequest 完整请求 typed struct（perf-v6 round 4 Task 1）
type anthropicRequest struct {
	Model       string               `json:"model"`
	Messages    []anthropicMessage   `json:"messages"`
	MaxTokens   int                  `json:"max_tokens"`
	System      any                  `json:"system,omitempty"`
	Temperature *float32             `json:"temperature,omitempty"`
	Stream      bool                 `json:"stream,omitempty"`
	Thinking    *anthropicThinking   `json:"thinking,omitempty"`
	Tools       []anthropicTool      `json:"tools,omitempty"`
	ToolChoice  *anthropicToolChoice `json:"tool_choice,omitempty"`
}

type anthropicToolChoice struct {
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
}

type anthropicSSEEvent struct {
	Type         string `json:"type"`
	Index        int    `json:"index"`
	ContentBlock *struct {
		Type string `json:"type"`
		ID   string `json:"id,omitempty"`
		Name string `json:"name,omitempty"`
	} `json:"content_block,omitempty"`
	Message *struct {
		Usage *struct {
			InputTokens              int `json:"input_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens,omitempty"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens,omitempty"`
		} `json:"usage,omitempty"`
	} `json:"message,omitempty"`
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text,omitempty"`
		Thinking    string `json:"thinking,omitempty"`
		Signature   string `json:"signature,omitempty"`
		PartialJSON string `json:"partial_json,omitempty"`
		StopReason  string `json:"stop_reason,omitempty"`
	} `json:"delta,omitempty"`
	Usage *struct {
		OutputTokens int `json:"output_tokens"`
	} `json:"usage,omitempty"`
	Error *struct {
		Type    string `json:"type,omitempty"`
		Message string `json:"message,omitempty"`
	} `json:"error,omitempty"`
}
