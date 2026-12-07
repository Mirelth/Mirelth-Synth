package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	defaultBaseURL  = "https://api.openai.com/v1"
	maxResponseSize = 10 * 1024 * 1024 // 10MB
	defaultTimeout  = 120 * time.Second
	userAgent       = "Synth/1.0"

	defaultOpenAIMaxContext = 128000
)

var (
	openaiContextSizes = map[string]int{
		"gpt-4o":        128000,
		"gpt-4o-mini":   128000,
		"gpt-4-turbo":   128000,
		"gpt-4":         8192,
		"gpt-4-32k":     32768,
		"gpt-3.5-turbo": 16385,
		"o1":            200000,
		"o1-mini":       128000,
		"o3-mini":       200000,
	}
)

var (
	ErrNotSupported        = errors.New("not supported")
	ErrAPIKeyRequired      = errors.New("API key is required")
	ErrEmptyResponse       = errors.New("empty choices in response")
	ErrResponseParseFailed = errors.New("failed to parse LLM response")
	ErrLLMCallFailed       = errors.New("LLM call failed")

	// ErrTemplateNotImplemented 当调用 NewTemplateProvider 时返回。
	// TemplateProvider 是新 LLM Provider 的代码模板，自身不是真实可用
	// 的 Provider。任何误用都会得到此错误而非运行时崩溃，便于早期
	// 发现问题。贡献者应复制 provider_template.go 到新文件并实现
	// 所有方法。详见 ecosystem/contributing/PROVIDER.md。
	ErrTemplateNotImplemented = errors.New(
		"TemplateProvider is a code template, not a real Provider. " +
			"Copy internal/llm/provider_template.go to a new file and implement it. " +
			"See internal/llm/provider_template.go and ecosystem/contributing/PROVIDER.md.")
)

type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Type    string `json:"type"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("API error: %s (%s)", e.Message, e.Type)
}

type OpenAIProvider struct {
	config Config
	*BaseProvider
}

func NewOpenAIProvider(cfg Config) (*OpenAIProvider, error) {
	if cfg.APIKey == "" {
		return nil, ErrAPIKeyRequired
	}

	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	cfg.BaseURL = strings.TrimRight(baseURL, "/")

	if cfg.Model == "" {
		cfg.Model = "gpt-4o-mini"
	}

	return &OpenAIProvider{
		config:       cfg,
		BaseProvider: NewBaseProvider(defaultTimeout),
	}, nil
}

func (p *OpenAIProvider) Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	model := p.resolveModel(req.Model)
	if req.UseResponsesAPI {
		maxTok := req.MaxTokens
		if maxTok == 0 {
			maxTok = p.config.MaxTokens
		}
		tr, err := callOpenAIResponsesAPI(ctx, p.BaseProvider, p.config.BaseURL, p.config.APIKey, model,
			req.Messages, req.Tools, ResolveTemperature(req.Temperature, p.config.Temperature), maxTok, req.Thinking)
		if err != nil {
			return nil, err
		}
		return &CompletionResponse{
			ID:               "resp",
			Model:            model,
			Content:          tr.Content,
			Role:             "assistant",
			ReasoningContent: tr.ReasoningContent,
			Usage:            tr.Usage,
		}, nil
	}

	// perf-v6 round 8 Task 4: typed request struct 减少反射
	oaiReq := openaiChatRequest{
		Model:    model,
		Messages: p.buildMessages(req.Messages),
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		oaiReq.Temperature = temp
	}
	if req.MaxTokens > 0 {
		oaiReq.MaxTokens = req.MaxTokens
	} else if p.config.MaxTokens > 0 {
		oaiReq.MaxTokens = p.config.MaxTokens
	}
	if req.Thinking != nil && req.Thinking.Effort != "" {
		oaiReq.ReasoningEffort = req.Thinking.Effort
	}
	if len(req.Tools) > 0 {
		oaiReq.Tools = convertOpenAITools(req.Tools)
	}
	if req.ResponseFormat != nil {
		oaiReq.ResponseFormat = convertResponseFormatToTyped(req.ResponseFormat)
	}

	raw, err := p.doRequest(ctx, "/chat/completions", oaiReq)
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
		ID:               resp.ID,
		Model:            model,
		Content:          strings.TrimSpace(choice.Message.Content),
		Role:             choice.Message.Role,
		ReasoningContent: choice.Message.ReasoningContent,
		Usage:            usageFromOpenAI(resp.Usage),
	}, nil
}

func (p *OpenAIProvider) Stream(ctx context.Context, req *CompletionRequest) (<-chan Chunk, error) {
	model := p.resolveModel(req.Model)

	oaiReq := openaiChatRequest{
		Model:         model,
		Messages:      p.buildMessages(req.Messages),
		Stream:        true,
		StreamOptions: &openaiStreamOptions{IncludeUsage: true},
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		oaiReq.Temperature = temp
	}
	if req.MaxTokens > 0 {
		oaiReq.MaxTokens = req.MaxTokens
	} else if p.config.MaxTokens > 0 {
		oaiReq.MaxTokens = p.config.MaxTokens
	}
	if req.Thinking != nil && req.Thinking.Effort != "" {
		oaiReq.ReasoningEffort = req.Thinking.Effort
	}
	if len(req.Tools) > 0 {
		oaiReq.Tools = convertOpenAITools(req.Tools)
	}
	if req.ResponseFormat != nil {
		oaiReq.ResponseFormat = convertResponseFormatToTyped(req.ResponseFormat)
	}

	headers := map[string]string{
		"Authorization": "Bearer " + p.config.APIKey,
	}
	resp, err := p.BaseProvider.DoStreamRequest(ctx, p.config.BaseURL+"/chat/completions", headers, oaiReq, "openai")
	if err != nil {
		return nil, err
	}
	return streamOpenAISSE(ctx, resp, "openai"), nil
}

// StreamWithTools 支持在同一流中实时产出文本、reasoning_content 与 tool_call delta。
func (p *OpenAIProvider) StreamWithTools(ctx context.Context, req *ToolCallRequest) (<-chan Chunk, error) {
	model := p.resolveModel(req.Model)

	oaiReq := openaiChatRequest{
		Model:         model,
		Messages:      p.buildMessages(req.Messages),
		Stream:        true,
		StreamOptions: &openaiStreamOptions{IncludeUsage: true},
		Tools:         convertOpenAITools(req.Tools),
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		oaiReq.Temperature = temp
	}
	if req.MaxTokens > 0 {
		oaiReq.MaxTokens = req.MaxTokens
	} else if p.config.MaxTokens > 0 {
		oaiReq.MaxTokens = p.config.MaxTokens
	}
	if req.Thinking != nil && req.Thinking.Effort != "" {
		oaiReq.ReasoningEffort = req.Thinking.Effort
	}
	if req.ResponseFormat != nil {
		oaiReq.ResponseFormat = convertResponseFormatToTyped(req.ResponseFormat)
	}

	headers := map[string]string{
		"Authorization": "Bearer " + p.config.APIKey,
	}
	resp, err := p.BaseProvider.DoStreamRequest(ctx, p.config.BaseURL+"/chat/completions", headers, oaiReq, "openai")
	if err != nil {
		return nil, err
	}
	return streamOpenAISSE(ctx, resp, "openai"), nil
}

func (p *OpenAIProvider) CallTools(ctx context.Context, req *ToolCallRequest) (*ToolCallResponse, error) {
	model := p.resolveModel(req.Model)
	if req.UseResponsesAPI {
		maxTok := req.MaxTokens
		if maxTok == 0 {
			maxTok = p.config.MaxTokens
		}
		return callOpenAIResponsesAPI(ctx, p.BaseProvider, p.config.BaseURL, p.config.APIKey, model,
			req.Messages, req.Tools, ResolveTemperature(req.Temperature, p.config.Temperature), maxTok, req.Thinking)
	}

	oaiReq := openaiChatRequest{
		Model:    model,
		Messages: p.buildMessages(req.Messages),
		Tools:    convertOpenAITools(req.Tools),
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		oaiReq.Temperature = temp
	}
	if req.MaxTokens > 0 {
		oaiReq.MaxTokens = req.MaxTokens
	} else if p.config.MaxTokens > 0 {
		oaiReq.MaxTokens = p.config.MaxTokens
	}
	if req.Thinking != nil && req.Thinking.Effort != "" {
		oaiReq.ReasoningEffort = req.Thinking.Effort
	}
	if req.ResponseFormat != nil {
		oaiReq.ResponseFormat = convertResponseFormatToTyped(req.ResponseFormat)
	}

	raw, err := p.doRequest(ctx, "/chat/completions", oaiReq)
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
		Content:          strings.TrimSpace(choice.Message.Content),
		ReasoningContent: choice.Message.ReasoningContent,
		Usage:            usageFromOpenAI(resp.Usage),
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

const defaultOpenAIEmbedModel = "text-embedding-3-small"

func (p *OpenAIProvider) Embeddings(ctx context.Context, texts []string) ([][]float32, error) {
	embedModel := p.config.Model
	if embedModel == "" || embedModel == "gpt-4o-mini" {
		embedModel = defaultOpenAIEmbedModel
	}
	embedReq := openaiEmbedRequest{
		Model: embedModel,
		Input: texts,
	}

	raw, err := p.doRequest(ctx, "/embeddings", embedReq)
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

func (p *OpenAIProvider) Info() ModelInfo {
	maxCtx := defaultOpenAIMaxContext
	if c, ok := openaiContextSizes[p.config.Model]; ok {
		maxCtx = c
	}
	return ModelInfo{
		Name:              p.config.Model,
		Provider:          "openai",
		MaxContext:        maxCtx,
		SupportsTools:     true,
		SupportsStreaming: true,
	}
}

func (p *OpenAIProvider) doRequest(ctx context.Context, path string, body any) (json.RawMessage, error) {
	return p.BaseProvider.DoRequest(ctx, p.config.BaseURL, path, "Bearer "+p.config.APIKey, body, "openai")
}

func (p *OpenAIProvider) resolveModel(reqModel string) string {
	return ResolveModel(reqModel, p.config.Model)
}

// requestBodyPool 复用 LLM 请求体 []byte buffer（perf-v6 Task D）
func (p *OpenAIProvider) buildMessages(msgs []ChatMessage) []map[string]any {
	return BuildOpenAIMessages(msgs)
}

// buildOpenAIResponseFormat 将通用 ResponseFormat 转换为 OpenAI 兼容格式
// Qwen/GLM/Mistral 等 OpenAI 兼容 API 均使用此格式
func buildOpenAIResponseFormat(rf *ResponseFormat) map[string]any {
	result := map[string]any{
		"type": string(rf.Type),
	}
	if rf.Type == ResponseFormatJSONSchema && rf.JSONSchema != nil {
		schemaDef := map[string]any{
			"name":   rf.JSONSchema.Name,
			"schema": rf.JSONSchema.Schema,
		}
		if rf.JSONSchema.Description != "" {
			schemaDef["description"] = rf.JSONSchema.Description
		}
		if rf.JSONSchema.Strict {
			schemaDef["strict"] = true
		}
		result["json_schema"] = schemaDef
	}
	return result
}

type openaiEmbedResponse struct {
	Object string `json:"object"`
	Data   []struct {
		Object    string    `json:"object"`
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Model string `json:"model"`
	Usage struct {
		PromptTokens int `json:"prompt_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
}

// openaiTool tool定义 typed struct（perf-v6 Task C：减少反射）
type openaiTool struct {
	Type     string             `json:"type"`
	Function openaiToolFunction `json:"function"`
}

// openaiToolFunction tool函数定义
type openaiToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type openaiChatResponse struct {
	ID      string `json:"id"`
	Choices []struct {
		Index   int `json:"index"`
		Message struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content,omitempty"`
			ToolCalls        []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content,omitempty"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id,omitempty"`
				Type     string `json:"type,omitempty"`
				Function struct {
					Name      string `json:"name,omitempty"`
					Arguments string `json:"arguments,omitempty"`
				} `json:"function,omitempty"`
			} `json:"tool_calls,omitempty"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage openaiUsage `json:"usage"`
	Error *APIError   `json:"error,omitempty"`
}
