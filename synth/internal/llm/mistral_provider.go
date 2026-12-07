package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	mistralDefaultBaseURL    = "https://api.mistral.ai/v1"
	defaultMistralMaxContext = 32768
	defaultMistralEmbedModel = "mistral-embed"
)

// MistralProvider 实现 Mistral AI 模型调用（嵌入 BaseProvider 复用共享 HTTP/SSE 底座）。
type MistralProvider struct {
	config Config
	*BaseProvider
}

// NewMistralProvider 创建 Mistral Provider
func NewMistralProvider(cfg Config) (*MistralProvider, error) {
	if cfg.APIKey == "" {
		return nil, ErrAPIKeyRequired
	}

	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = mistralDefaultBaseURL
	}
	cfg.BaseURL = strings.TrimRight(baseURL, "/")

	if cfg.Model == "" {
		cfg.Model = "mistral-large-latest"
	}

	return &MistralProvider{
		config:       cfg,
		BaseProvider: NewBaseProvider(defaultTimeout),
	}, nil
}

func (p *MistralProvider) Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	model := p.resolveModel(req)

	body := map[string]any{
		"model":    model,
		"messages": p.buildMessages(req.Messages),
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		body["temperature"] = *temp
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	} else if p.config.MaxTokens > 0 {
		body["max_tokens"] = p.config.MaxTokens
	}
	if req.ResponseFormat != nil {
		body["response_format"] = buildOpenAIResponseFormat(req.ResponseFormat)
	}

	raw, err := p.doRequest(ctx, "/chat/completions", body)
	if err != nil {
		return nil, err
	}

	var resp openaiChatResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResponseParseFailed, err)
	}
	if resp.Error != nil {
		return nil, resp.Error
	}
	if len(resp.Choices) == 0 {
		return nil, ErrEmptyResponse
	}

	choice := resp.Choices[0]
	return &CompletionResponse{
		ID:      resp.ID,
		Model:   model,
		Content: choice.Message.Content,
		Role:    choice.Message.Role,
		Usage: Usage{
			PromptTokens:     resp.Usage.PromptTokens,
			CompletionTokens: resp.Usage.CompletionTokens,
			TotalTokens:      resp.Usage.TotalTokens,
		},
	}, nil
}

func (p *MistralProvider) Stream(ctx context.Context, req *CompletionRequest) (<-chan Chunk, error) {
	model := p.resolveModel(req)

	body := map[string]any{
		"model":    model,
		"messages": p.buildMessages(req.Messages),
		"stream":   true,
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		body["temperature"] = *temp
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	} else if p.config.MaxTokens > 0 {
		body["max_tokens"] = p.config.MaxTokens
	}
	if req.ResponseFormat != nil {
		body["response_format"] = buildOpenAIResponseFormat(req.ResponseFormat)
	}

	resp, err := p.BaseProvider.DoStreamRequest(ctx, p.config.BaseURL+"/chat/completions", map[string]string{
		"Authorization": "Bearer " + p.config.APIKey,
	}, body, "mistral")
	if err != nil {
		return nil, err
	}
	return streamOpenAISSE(ctx, resp, "mistral"), nil
}

// StreamWithTools 支持流式文本与工具调用参数 delta。
func (p *MistralProvider) StreamWithTools(ctx context.Context, req *ToolCallRequest) (<-chan Chunk, error) {
	model := p.config.Model
	if req.Model != "" {
		model = req.Model
	}
	body := map[string]any{
		"model":    model,
		"messages": p.buildMessages(req.Messages),
		"tools":    convertOpenAITools(req.Tools),
		"stream":   true,
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		body["temperature"] = *temp
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	} else if p.config.MaxTokens > 0 {
		body["max_tokens"] = p.config.MaxTokens
	}
	resp, err := p.BaseProvider.DoStreamRequest(ctx, p.config.BaseURL+"/chat/completions", map[string]string{
		"Authorization": "Bearer " + p.config.APIKey,
	}, body, "mistral")
	if err != nil {
		return nil, err
	}
	return streamOpenAISSE(ctx, resp, "mistral"), nil
}

func (p *MistralProvider) CallTools(ctx context.Context, req *ToolCallRequest) (*ToolCallResponse, error) {
	model := p.config.Model
	if req.Model != "" {
		model = req.Model
	}

	tools := make([]map[string]any, len(req.Tools))
	for i, t := range req.Tools {
		tools[i] = map[string]any{
			"type": t.Type,
			"function": map[string]any{
				"name":        t.Function.Name,
				"description": t.Function.Description,
				"parameters":  t.Function.Parameters,
			},
		}
	}

	body := map[string]any{
		"model":    model,
		"messages": p.buildMessages(req.Messages),
		"tools":    tools,
	}
	if temp := ResolveTemperature(nil, p.config.Temperature); temp != nil {
		body["temperature"] = *temp
	}
	if p.config.MaxTokens > 0 {
		body["max_tokens"] = p.config.MaxTokens
	}

	raw, err := p.doRequest(ctx, "/chat/completions", body)
	if err != nil {
		return nil, err
	}

	var resp openaiChatResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResponseParseFailed, err)
	}
	if resp.Error != nil {
		return nil, resp.Error
	}
	if len(resp.Choices) == 0 {
		return nil, ErrEmptyResponse
	}

	choice := resp.Choices[0]
	result := &ToolCallResponse{
		Content: choice.Message.Content,
		Usage: Usage{
			PromptTokens:     resp.Usage.PromptTokens,
			CompletionTokens: resp.Usage.CompletionTokens,
			TotalTokens:      resp.Usage.TotalTokens,
		},
	}

	if len(choice.Message.ToolCalls) > 0 {
		result.ToolCalls = make([]FunctionCall, len(choice.Message.ToolCalls))
		for i, tc := range choice.Message.ToolCalls {
			result.ToolCalls[i] = FunctionCall{
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			}
		}
	}

	return result, nil
}

func (p *MistralProvider) Embeddings(ctx context.Context, texts []string) ([][]float32, error) {
	model := p.config.Model
	if !strings.Contains(model, "embed") {
		model = defaultMistralEmbedModel
	}

	body := map[string]any{
		"model": model,
		"input": texts,
	}

	raw, err := p.doRequest(ctx, "/embeddings", body)
	if err != nil {
		return nil, err
	}

	var resp openaiEmbedResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResponseParseFailed, err)
	}

	result := make([][]float32, len(resp.Data))
	for i, d := range resp.Data {
		result[i] = d.Embedding
	}
	return result, nil
}

func (p *MistralProvider) Info() ModelInfo {
	contextSizes := map[string]int{
		"mistral-large-latest":  128000,
		"mistral-medium-latest": 32768,
		"mistral-small-latest":  32768,
		"mistral-embed":         8192,
		"open-mistral-7b":       32768,
		"open-mixtral-8x7b":     32768,
		"open-mixtral-8x22b":    65536,
	}
	maxCtx := defaultMistralMaxContext
	if c, ok := contextSizes[p.config.Model]; ok {
		maxCtx = c
	}
	return ModelInfo{
		Name:              p.config.Model,
		Provider:          "mistral",
		MaxContext:        maxCtx,
		SupportsTools:     true,
		SupportsStreaming: true,
	}
}

// ===== 内部方法 =====

func (p *MistralProvider) doRequest(ctx context.Context, path string, body any) (json.RawMessage, error) {
	return p.BaseProvider.DoRequest(ctx, p.config.BaseURL, path, "Bearer "+p.config.APIKey, body, "mistral")
}

// buildMessages 将通用 ChatMessage 转换为 Mistral（OpenAI 兼容）格式
func (p *MistralProvider) buildMessages(msgs []ChatMessage) []map[string]any {
	return BuildOpenAIMessages(msgs)
}

func (p *MistralProvider) resolveModel(req *CompletionRequest) string {
	if req != nil && req.Model != "" {
		return req.Model
	}
	return ResolveModel("", p.config.Model)
}
