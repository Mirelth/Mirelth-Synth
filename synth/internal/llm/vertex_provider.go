package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
)

const (
	vertexDefaultLocation   = "us-central1"
	vertexDefaultModel      = "gemini-2.0-flash"
	vertexDefaultPublisher  = "google"
	vertexDefaultMaxContext = 1048576
)

var (
	// ErrVertexProjectRequired 表示 Vertex AI 配置缺少 ProjectID。
	ErrVertexProjectRequired = fmt.Errorf("vertex project_id is required: %w", ErrInvalidConfig)
	// ErrVertexCredentialsRequired 表示 Vertex AI 配置缺少 AccessToken 或 TokenProvider。
	ErrVertexCredentialsRequired = fmt.Errorf("vertex access_token or token_provider is required: %w", ErrInvalidConfig)
)

// TokenProvider 动态获取 GCP OAuth2 Bearer Token 的回调函数。
// 每次请求前调用，可用于对接 Metadata Server、Workload Identity 或自定义令牌缓存。
type TokenProvider func(ctx context.Context) (string, error)

// VertexConfig 是 Google Vertex AI Gemini API 的配置。
type VertexConfig struct {
	// ProjectID GCP 项目 ID（必填）
	ProjectID string `json:"project_id"`
	// Location GCP 区域（默认 "us-central1"）
	Location string `json:"location"`
	// Model 模型名称（默认 "gemini-2.0-flash"）
	Model string `json:"model"`
	// Publisher 模型发布方（默认 "google"）
	Publisher string `json:"publisher,omitempty"`
	// AccessToken 静态 OAuth2 Bearer Token（与 TokenProvider 二选一）
	AccessToken string `json:"-"`
	// TokenProvider 动态获取 Bearer Token 的回调（优先于 AccessToken）
	TokenProvider TokenProvider `json:"-"`
	// BaseURL 自定义端点 URL（默认 https://{location}-aiplatform.googleapis.com，用于测试或代理）
	BaseURL string `json:"base_url,omitempty"`
	// Temperature 生成温度
	Temperature float64 `json:"temperature,omitempty"`
	// MaxTokens 最大生成 Token 数
	MaxTokens int `json:"max_tokens,omitempty"`
	// Timeout 非流式请求超时（默认 120s）
	Timeout time.Duration `json:"timeout,omitempty"`
}

// VertexProvider 实现基于 Google Vertex AI Gemini REST API 的纯标准库 Provider。
type VertexProvider struct {
	config VertexConfig
	*BaseProvider
}

// NewVertexProvider 创建 Google Vertex AI Provider 实例。
func NewVertexProvider(cfg VertexConfig) (*VertexProvider, error) {
	if cfg.ProjectID == "" {
		return nil, ErrVertexProjectRequired
	}
	if cfg.AccessToken == "" && cfg.TokenProvider == nil {
		return nil, ErrVertexCredentialsRequired
	}
	if cfg.Location == "" {
		cfg.Location = vertexDefaultLocation
	}
	if cfg.Publisher == "" {
		cfg.Publisher = vertexDefaultPublisher
	}
	if cfg.Model == "" {
		cfg.Model = vertexDefaultModel
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = fmt.Sprintf("https://%s-aiplatform.googleapis.com", cfg.Location)
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	return &VertexProvider{
		config:       cfg,
		BaseProvider: NewBaseProvider(timeout),
	}, nil
}

// Complete 执行 Vertex AI generateContent 同步补全请求。
func (p *VertexProvider) Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	model := ResolveModel(req.Model, p.config.Model)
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
		ID:               fmt.Sprintf("vertex-%d", resp.UsageMetadata.TotalTokenCount),
		Model:            model,
		Content:          strings.Join(textParts, ""),
		Role:             "assistant",
		ReasoningContent: strings.Join(thinkParts, ""),
		Usage:            usageFromGemini(resp.UsageMetadata),
	}, nil
}

// Stream 执行 Vertex AI streamGenerateContent SSE 流式补全请求。
func (p *VertexProvider) Stream(ctx context.Context, req *CompletionRequest) (<-chan Chunk, error) {
	model := ResolveModel(req.Model, p.config.Model)
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = p.config.MaxTokens
	}
	body := p.buildGenerateBody(req.Messages, ResolveTemperature(req.Temperature, p.config.Temperature), maxTok, req.Thinking, req.ResponseFormat, req.Tools)
	return p.streamGenerate(ctx, model, body)
}

// StreamWithTools 支持在同一流中增量产出文本、思考链与 functionCall delta。
func (p *VertexProvider) StreamWithTools(ctx context.Context, req *ToolCallRequest) (<-chan Chunk, error) {
	model := ResolveModel(req.Model, p.config.Model)
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = p.config.MaxTokens
	}
	body := p.buildGenerateBody(req.Messages, ResolveTemperature(req.Temperature, p.config.Temperature), maxTok, req.Thinking, req.ResponseFormat, req.Tools)
	return p.streamGenerate(ctx, model, body)
}

// CallTools 执行 Vertex AI 工具调用请求。
func (p *VertexProvider) CallTools(ctx context.Context, req *ToolCallRequest) (*ToolCallResponse, error) {
	model := ResolveModel(req.Model, p.config.Model)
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
				argsJSON, mErr := json.Marshal(part.FunctionCall.Args)
				if mErr != nil {
					return nil, fmt.Errorf("failed to marshal vertex function call args: %w", mErr)
				}
				result.ToolCalls = append(result.ToolCalls, FunctionCall{
					ID:        fmt.Sprintf("vertex_fc_%s_%d", part.FunctionCall.Name, idx),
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

// Info 返回 Vertex AI 模型能力元信息。
func (p *VertexProvider) Info() ModelInfo {
	maxCtx := vertexDefaultMaxContext
	if strings.HasPrefix(p.config.Model, "gemini-1.5-pro") {
		maxCtx = 2097152
	}
	return ModelInfo{
		Name:              p.config.Model,
		Provider:          "vertex",
		MaxContext:        maxCtx,
		SupportsTools:     true,
		SupportsStreaming: true,
	}
}

// ===== 内部方法 =====

func (p *VertexProvider) endpointURL(model, action string) string {
	return fmt.Sprintf("%s/v1/projects/%s/locations/%s/publishers/%s/models/%s%s",
		p.config.BaseURL,
		url.PathEscape(p.config.ProjectID),
		url.PathEscape(p.config.Location),
		url.PathEscape(p.config.Publisher),
		url.PathEscape(model),
		action,
	)
}

func (p *VertexProvider) resolveToken(ctx context.Context) (string, error) {
	if p.config.TokenProvider != nil {
		tok, err := p.config.TokenProvider(ctx)
		if err != nil {
			return "", fmt.Errorf("vertex token provider failed: %w", err)
		}
		if tok == "" {
			return "", fmt.Errorf("vertex token provider returned empty token: %w", ErrVertexCredentialsRequired)
		}
		return tok, nil
	}
	return p.config.AccessToken, nil
}

func (p *VertexProvider) doRequest(ctx context.Context, model, action string, body any) ([]byte, error) {
	tok, err := p.resolveToken(ctx)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{
		"Authorization": "Bearer " + tok,
	}
	return p.BaseProvider.DoRequestCustom(ctx, p.endpointURL(model, action), "POST", headers, body, "vertex")
}

func (p *VertexProvider) streamGenerate(ctx context.Context, model string, body map[string]any) (<-chan Chunk, error) {
	tok, err := p.resolveToken(ctx)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{
		"Authorization": "Bearer " + tok,
	}
	resp, err := p.BaseProvider.DoStreamRequest(ctx, p.endpointURL(model, ":streamGenerateContent?alt=sse"), headers, body, "vertex")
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
								ID:             fmt.Sprintf("vertex_fc_%s_%d", part.FunctionCall.Name, toolIdx),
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
			slog.Warn("Vertex AI 流式读取错误", "error", err)
		}
		select {
		case ch <- Chunk{Done: true}:
		case <-ctx.Done():
		}
	}()

	return ch, nil
}

func (p *VertexProvider) buildGenerateBody(
	msgs []ChatMessage,
	temp *float64,
	maxTokens int,
	thinking *ThinkingConfig,
	rf *ResponseFormat,
	tools []ToolDefinition,
) map[string]any {
	// 复用 GeminiProvider 的消息与配置转换逻辑
	helper := &GeminiProvider{}
	body := map[string]any{
		"contents": helper.buildContents(msgs),
	}
	if sysParts := helper.buildSystemInstruction(msgs); len(sysParts) > 0 {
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
		helper.injectResponseFormat(generationConfig, rf)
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
