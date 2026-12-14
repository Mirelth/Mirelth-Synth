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
	geminiDefaultBaseURL        = "https://generativelanguage.googleapis.com"
	defaultGeminiMaxContext     = 1048576
	defaultGeminiEmbedModel     = "text-embedding-004"
	geminiEmptyContentsFallback = "Hello"
)

// GeminiProvider 实现 Google Gemini 系列模型调用（嵌入 BaseProvider 复用共享 HTTP 底座）。
type GeminiProvider struct {
	config Config
	*BaseProvider
}

// NewGeminiProvider 创建 Google Gemini Provider
func NewGeminiProvider(cfg Config) (*GeminiProvider, error) {
	if cfg.APIKey == "" {
		return nil, ErrAPIKeyRequired
	}

	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = geminiDefaultBaseURL
	}
	cfg.BaseURL = strings.TrimRight(baseURL, "/")

	if cfg.Model == "" {
		cfg.Model = "gemini-2.0-flash"
	}

	return &GeminiProvider{
		config:       cfg,
		BaseProvider: NewBaseProvider(defaultTimeout),
	}, nil
}

func (p *GeminiProvider) Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	model := p.resolveModel(req)
	body := p.buildGenerateBody(req.Messages, ResolveTemperature(req.Temperature, p.config.Temperature), p.resolveMaxTokens(req), req.Thinking, req.ResponseFormat, req.Tools)

	raw, err := p.doRequest(ctx, model, ":generateContent", body)
	if err != nil {
		return nil, err
	}

	var resp geminiResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResponseParseFailed, err)
	}

	var textParts, thinkParts []string
	if len(resp.Candidates) > 0 {
		for _, part := range resp.Candidates[0].Content.Parts {
			if part.Thought {
				thinkParts = append(thinkParts, part.Text)
			} else if part.Text != "" {
				textParts = append(textParts, part.Text)
			}
		}
	}

	return &CompletionResponse{
		ID:               fmt.Sprintf("gemini-%d", resp.UsageMetadata.TotalTokenCount),
		Model:            model,
		Content:          strings.Join(textParts, ""),
		Role:             "assistant",
		ReasoningContent: strings.Join(thinkParts, ""),
		Usage:            usageFromGemini(resp.UsageMetadata),
	}, nil
}

func (p *GeminiProvider) Stream(ctx context.Context, req *CompletionRequest) (<-chan Chunk, error) {
	model := p.resolveModel(req)
	body := p.buildGenerateBody(req.Messages, ResolveTemperature(req.Temperature, p.config.Temperature), p.resolveMaxTokens(req), req.Thinking, req.ResponseFormat, req.Tools)
	return p.streamGenerate(ctx, model, body)
}

// StreamWithTools 支持在同一流中实时产出文本、思考链（thought）与 functionCall。
func (p *GeminiProvider) StreamWithTools(ctx context.Context, req *ToolCallRequest) (<-chan Chunk, error) {
	model := p.config.Model
	if req.Model != "" {
		model = req.Model
	}
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = p.config.MaxTokens
	}
	body := p.buildGenerateBody(req.Messages, ResolveTemperature(req.Temperature, p.config.Temperature), maxTok, req.Thinking, req.ResponseFormat, req.Tools)
	return p.streamGenerate(ctx, model, body)
}

func (p *GeminiProvider) streamGenerate(ctx context.Context, model string, body map[string]any) (<-chan Chunk, error) {
	url := fmt.Sprintf("%s/v1beta/models/%s:streamGenerateContent?alt=sse",
		p.config.BaseURL, model)
	headers := map[string]string{"x-goog-api-key": p.config.APIKey}

	resp, err := p.BaseProvider.DoStreamRequest(ctx, url, headers, body, "gemini")
	if err != nil {
		return nil, err
	}

	ch := make(chan Chunk, 32)
	go func() {
		defer close(ch)
		defer resp.Body.Close()

		toolIdx := 0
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

			var sseResp geminiResponse
			if err := json.Unmarshal([]byte(data), &sseResp); err != nil {
				continue
			}

			var chunk Chunk
			var emit bool
			if len(sseResp.Candidates) > 0 {
				cand := sseResp.Candidates[0]
				for _, part := range cand.Content.Parts {
					if part.Thought && part.Text != "" {
						chunk.ReasoningDelta += part.Text
						emit = true
					} else if part.Text != "" {
						chunk.Content += part.Text
						emit = true
					}
					if part.FunctionCall.Name != "" {
						argsJSON, mErr := json.Marshal(part.FunctionCall.Args)
						if mErr == nil {
							chunk.ToolCallDeltas = append(chunk.ToolCallDeltas, ToolCallDelta{
								Index:          toolIdx,
								ID:             fmt.Sprintf("gemini_fc_%s_%d", part.FunctionCall.Name, toolIdx),
								Name:           part.FunctionCall.Name,
								ArgumentsDelta: string(argsJSON),
							})
							toolIdx++
							emit = true
						}
					}
				}
				if cand.FinishReason != "" {
					chunk.FinishReason = cand.FinishReason
					if cand.FinishReason == "STOP" {
						chunk.Done = true
					}
					u := usageFromGemini(sseResp.UsageMetadata)
					chunk.Usage = &u
					emit = true
				}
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
			slog.Warn("Gemini 流式读取错误", "error", err)
		}
		select {
		case ch <- Chunk{Done: true}:
		case <-ctx.Done():
		}
	}()

	return ch, nil
}

func (p *GeminiProvider) CallTools(ctx context.Context, req *ToolCallRequest) (*ToolCallResponse, error) {
	model := p.config.Model
	if req.Model != "" {
		model = req.Model
	}
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = p.config.MaxTokens
	}
	body := p.buildGenerateBody(req.Messages, ResolveTemperature(req.Temperature, p.config.Temperature), maxTok, req.Thinking, req.ResponseFormat, req.Tools)

	raw, err := p.doRequest(ctx, model, ":generateContent", body)
	if err != nil {
		return nil, err
	}

	var resp geminiResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResponseParseFailed, err)
	}

	result := &ToolCallResponse{
		Usage: usageFromGemini(resp.UsageMetadata),
	}

	if len(resp.Candidates) > 0 {
		var textParts, thinkParts []string
		for idx, part := range resp.Candidates[0].Content.Parts {
			if part.Thought && part.Text != "" {
				thinkParts = append(thinkParts, part.Text)
			} else if part.Text != "" {
				textParts = append(textParts, part.Text)
			}
			if part.FunctionCall.Name != "" {
				argsJSON, err := json.Marshal(part.FunctionCall.Args)
				if err != nil {
					return nil, fmt.Errorf("failed to marshal Gemini function call args: %w", err)
				}
				result.ToolCalls = append(result.ToolCalls, FunctionCall{
					ID:        fmt.Sprintf("gemini_fc_%s_%d", part.FunctionCall.Name, idx),
					Name:      part.FunctionCall.Name,
					Arguments: string(argsJSON),
				})
			}
		}
		result.Content = strings.Join(textParts, "")
		result.ReasoningContent = strings.Join(thinkParts, "")
	}

	return result, nil
}

func (p *GeminiProvider) Embeddings(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return [][]float32{}, nil
	}

	model := defaultGeminiEmbedModel

	requests := make([]map[string]any, len(texts))
	for i, t := range texts {
		requests[i] = map[string]any{
			"model": "models/" + model,
			"content": map[string]any{
				"parts": []map[string]any{
					{"text": t},
				},
			},
		}
	}

	body := map[string]any{
		"requests": requests,
	}

	raw, err := p.doRequest(ctx, model, ":batchEmbedContents", body)
	if err != nil {
		return nil, fmt.Errorf("batch embedding failed: %w", err)
	}

	var resp struct {
		Embeddings []struct {
			Values []float32 `json:"values"`
		} `json:"embeddings"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: batch embed response: %v", ErrResponseParseFailed, err)
	}

	result := make([][]float32, len(resp.Embeddings))
	for i, emb := range resp.Embeddings {
		vec := make([]float32, len(emb.Values))
		copy(vec, emb.Values)
		result[i] = vec
	}

	return result, nil
}

func (p *GeminiProvider) Info() ModelInfo {
	contextSizes := map[string]int{
		"gemini-2.5-pro":        1000000,
		"gemini-2.5-flash":      1000000,
		"gemini-2.0-flash":      1048576,
		"gemini-2.0-flash-lite": 1048576,
		"gemini-1.5-pro":        2097152,
		"gemini-1.5-flash":      1048576,
	}
	maxCtx := defaultGeminiMaxContext
	if c, ok := contextSizes[p.config.Model]; ok {
		maxCtx = c
	}
	return ModelInfo{
		Name:              p.config.Model,
		Provider:          "google",
		MaxContext:        maxCtx,
		SupportsTools:     true,
		SupportsStreaming: true,
	}
}

// ===== 内部方法 =====

func (p *GeminiProvider) buildGenerateBody(
	msgs []ChatMessage,
	temp *float64,
	maxTokens int,
	thinking *ThinkingConfig,
	rf *ResponseFormat,
	tools []ToolDefinition,
) map[string]any {
	body := map[string]any{
		"contents": p.buildContents(msgs),
	}
	if sysParts := p.buildSystemInstruction(msgs); len(sysParts) > 0 {
		body["systemInstruction"] = map[string]any{
			"parts": sysParts,
		}
	}
	generationConfig := map[string]any{}
	if temp != nil && *temp >= 0 {
		generationConfig["temperature"] = temp
	}
	if maxTokens > 0 {
		generationConfig["maxOutputTokens"] = maxTokens
	}
	if thinking != nil && thinking.Enabled && thinking.BudgetTokens > 0 {
		generationConfig["thinkingConfig"] = map[string]any{
			"thinkingBudget": thinking.BudgetTokens,
		}
	}
	if rf != nil {
		p.injectResponseFormat(generationConfig, rf)
	}
	if len(generationConfig) > 0 {
		body["generationConfig"] = generationConfig
	}
	if len(tools) > 0 {
		declarations := make([]geminiFunctionDeclaration, len(tools))
		for i, t := range tools {
			declarations[i] = geminiFunctionDeclaration{
				Name:        t.Function.Name,
				Description: t.Function.Description,
				Parameters:  t.Function.Parameters,
			}
		}
		body["tools"] = []geminiToolContainer{
			{FunctionDeclarations: declarations},
		}
	}
	return body
}

func usageFromGemini(u geminiUsageMetadata) Usage {
	return Usage{
		PromptTokens:       u.PromptTokenCount,
		CompletionTokens:   u.CandidatesTokenCount,
		TotalTokens:        u.TotalTokenCount,
		CachedPromptTokens: u.CachedContentTokenCount,
		ReasoningTokens:    u.ThoughtsTokenCount,
	}
}

func (p *GeminiProvider) doRequest(ctx context.Context, model, action string, body any) (json.RawMessage, error) {
	url := fmt.Sprintf("%s/v1beta/models/%s%s",
		p.config.BaseURL, model, action)
	headers := map[string]string{"x-goog-api-key": p.config.APIKey}
	return p.BaseProvider.DoRequestCustom(ctx, url, "POST", headers, body, "gemini")
}

// buildContents 将通用 ChatMessage 转换为 Gemini contents 格式（支持多轮 functionCall / functionResponse）
func (p *GeminiProvider) buildContents(msgs []ChatMessage) []map[string]any {
	var result []map[string]any
	toolIDToName := make(map[string]string)
	for _, m := range msgs {
		if m.Role == "system" {
			continue // system 通过 systemInstruction 传递
		}
		if m.Role == "tool" {
			fnName := toolIDToName[m.ToolCallID]
			if fnName == "" {
				fnName = m.ToolCallID
			}
			result = append(result, map[string]any{
				"role": "user",
				"parts": []map[string]any{
					{
						"functionResponse": map[string]any{
							"name": fnName,
							"response": map[string]any{
								"content": m.Content,
							},
						},
					},
				},
			})
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		parts := make([]map[string]any, 0, 1+len(m.ToolCalls))
		if m.Content != "" {
			parts = append(parts, map[string]any{"text": m.Content})
		}
		for _, tc := range m.ToolCalls {
			if tc.ID != "" && tc.Name != "" {
				toolIDToName[tc.ID] = tc.Name
			}
			argsObj := map[string]any{}
			if tc.Arguments != "" {
				_ = json.Unmarshal([]byte(tc.Arguments), &argsObj)
			}
			parts = append(parts, map[string]any{
				"functionCall": map[string]any{
					"name": tc.Name,
					"args": argsObj,
				},
			})
		}
		if len(parts) == 0 {
			parts = append(parts, map[string]any{"text": ""})
		}
		result = append(result, map[string]any{
			"role":  role,
			"parts": parts,
		})
	}
	if len(result) == 0 {
		result = []map[string]any{
			{"role": "user", "parts": []map[string]any{{"text": geminiEmptyContentsFallback}}},
		}
	}
	return result
}

// buildSystemInstruction 提取 system 消息
func (p *GeminiProvider) buildSystemInstruction(msgs []ChatMessage) []map[string]any {
	var parts []map[string]any
	for _, m := range msgs {
		if m.Role == "system" {
			parts = append(parts, map[string]any{"text": m.Content})
		}
	}
	return parts
}

func (p *GeminiProvider) resolveModel(req *CompletionRequest) string {
	if req != nil && req.Model != "" {
		return req.Model
	}
	return p.config.Model
}

func (p *GeminiProvider) resolveMaxTokens(req *CompletionRequest) int {
	if req != nil && req.MaxTokens > 0 {
		return req.MaxTokens
	}
	return p.config.MaxTokens
}

// ===== Gemini API 响应类型 =====

type geminiUsageMetadata struct {
	PromptTokenCount        int `json:"promptTokenCount"`
	CandidatesTokenCount    int `json:"candidatesTokenCount"`
	TotalTokenCount         int `json:"totalTokenCount"`
	CachedContentTokenCount int `json:"cachedContentTokenCount,omitempty"`
	ThoughtsTokenCount      int `json:"thoughtsTokenCount,omitempty"`
}

type geminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text         string `json:"text,omitempty"`
				Thought      bool   `json:"thought,omitempty"`
				FunctionCall struct {
					Name string         `json:"name,omitempty"`
					Args map[string]any `json:"args,omitempty"`
				} `json:"functionCall,omitempty"`
			} `json:"parts"`
			Role string `json:"role"`
		} `json:"content"`
		FinishReason string `json:"finishReason,omitempty"`
	} `json:"candidates"`
	UsageMetadata geminiUsageMetadata `json:"usageMetadata"`
}

type geminiFunctionDeclaration struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// geminiToolContainer Gemini tool容器（perf-v6 Task 4：typed struct 替代 map）
type geminiToolContainer struct {
	FunctionDeclarations []geminiFunctionDeclaration `json:"function_declarations,omitempty"`
}

// injectResponseFormat 将 ResponseFormat 注入 Gemini generationConfig
func (p *GeminiProvider) injectResponseFormat(config map[string]any, rf *ResponseFormat) {
	switch rf.Type {
	case ResponseFormatJSONObject:
		config["responseMimeType"] = "application/json"
	case ResponseFormatJSONSchema:
		config["responseMimeType"] = "application/json"
		if rf.JSONSchema != nil {
			config["responseSchema"] = rf.JSONSchema.Schema
		}
	}
}
