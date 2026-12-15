package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/jsonutil"
)

const (
	bedrockDefaultRegion     = "us-east-1"
	bedrockDefaultMaxContext = 200000
	bedrockServiceName       = "bedrock"
)

var (
	// ErrBedrockModelRequired 表示 Bedrock 配置缺少 ModelID。
	ErrBedrockModelRequired = fmt.Errorf("bedrock model_id is required: %w", ErrInvalidConfig)
	// ErrBedrockCredentialsRequired 表示 Bedrock 配置缺少 AWS 凭证。
	ErrBedrockCredentialsRequired = fmt.Errorf("bedrock access_key_id and secret_access_key are required: %w", ErrInvalidConfig)
)

// BedrockConfig 是 AWS Bedrock Converse API 的配置。
type BedrockConfig struct {
	// Region AWS 区域（默认 "us-east-1"）
	Region string `json:"region"`
	// ModelID Bedrock 模型 ID（如 "anthropic.claude-3-5-sonnet-20241022-v2:0"）
	ModelID string `json:"model_id"`
	// AccessKeyID AWS Access Key ID
	AccessKeyID string `json:"-"`
	// SecretAccessKey AWS Secret Access Key
	SecretAccessKey string `json:"-"`
	// SessionToken 可选 AWS STS 临时会话令牌
	SessionToken string `json:"-"`
	// Endpoint 自定义端点 URL（用于内网 VPC/代理或 httptest 测试）
	Endpoint string `json:"endpoint,omitempty"`
	// Temperature 生成温度
	Temperature float64 `json:"temperature,omitempty"`
	// MaxTokens 最大生成 Token 数
	MaxTokens int `json:"max_tokens,omitempty"`
	// Timeout 非流式请求超时（默认 120s）
	Timeout time.Duration `json:"timeout,omitempty"`
}

// BedrockProvider 实现基于 AWS Bedrock Converse / ConverseStream API 的纯标准库 Provider。
type BedrockProvider struct {
	config BedrockConfig
	*BaseProvider
}

// NewBedrockProvider 创建 AWS Bedrock Provider 实例。
func NewBedrockProvider(cfg BedrockConfig) (*BedrockProvider, error) {
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		return nil, ErrBedrockCredentialsRequired
	}
	if cfg.ModelID == "" {
		return nil, ErrBedrockModelRequired
	}
	if cfg.Region == "" {
		cfg.Region = bedrockDefaultRegion
	}
	if cfg.Endpoint == "" {
		cfg.Endpoint = fmt.Sprintf("https://bedrock-runtime.%s.amazonaws.com", cfg.Region)
	}
	cfg.Endpoint = strings.TrimRight(cfg.Endpoint, "/")

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	return &BedrockProvider{
		config:       cfg,
		BaseProvider: NewBaseProvider(timeout),
	}, nil
}

// Complete 执行 Bedrock Converse 同步补全请求。
func (p *BedrockProvider) Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	model := ResolveModel(req.Model, p.config.ModelID)
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = p.config.MaxTokens
	}
	body := p.buildConverseBody(req.Messages, ResolveTemperature(req.Temperature, p.config.Temperature), maxTok, req.Tools)

	raw, err := p.doSignedRequest(ctx, model, "converse", body)
	if err != nil {
		return nil, err
	}

	var resp bedrockConverseResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResponseParseFailed, err)
	}

	var textParts, thinkParts []string
	for _, block := range resp.Output.Message.Content {
		if block.ReasoningContent != nil && block.ReasoningContent.ReasoningText.Text != "" {
			thinkParts = append(thinkParts, block.ReasoningContent.ReasoningText.Text)
		}
		if block.Text != "" {
			textParts = append(textParts, block.Text)
		}
	}

	return &CompletionResponse{
		ID:               fmt.Sprintf("bedrock-%d", resp.Usage.TotalTokens),
		Model:            model,
		Content:          strings.Join(textParts, ""),
		Role:             "assistant",
		ReasoningContent: strings.Join(thinkParts, ""),
		Usage:            usageFromBedrock(resp.Usage),
	}, nil
}

// Stream 执行 Bedrock ConverseStream 流式补全请求。
func (p *BedrockProvider) Stream(ctx context.Context, req *CompletionRequest) (<-chan Chunk, error) {
	model := ResolveModel(req.Model, p.config.ModelID)
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = p.config.MaxTokens
	}
	body := p.buildConverseBody(req.Messages, ResolveTemperature(req.Temperature, p.config.Temperature), maxTok, req.Tools)
	return p.streamConverse(ctx, model, body)
}

// StreamWithTools 支持在同一流中增量产出文本、思考链与工具调用参数 delta。
func (p *BedrockProvider) StreamWithTools(ctx context.Context, req *ToolCallRequest) (<-chan Chunk, error) {
	model := ResolveModel(req.Model, p.config.ModelID)
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = p.config.MaxTokens
	}
	body := p.buildConverseBody(req.Messages, ResolveTemperature(req.Temperature, p.config.Temperature), maxTok, req.Tools)
	return p.streamConverse(ctx, model, body)
}

// CallTools 执行 Bedrock Converse 工具调用请求。
func (p *BedrockProvider) CallTools(ctx context.Context, req *ToolCallRequest) (*ToolCallResponse, error) {
	model := ResolveModel(req.Model, p.config.ModelID)
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = p.config.MaxTokens
	}
	body := p.buildConverseBody(req.Messages, ResolveTemperature(req.Temperature, p.config.Temperature), maxTok, req.Tools)

	raw, err := p.doSignedRequest(ctx, model, "converse", body)
	if err != nil {
		return nil, err
	}

	var resp bedrockConverseResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResponseParseFailed, err)
	}

	result := &ToolCallResponse{
		Usage: usageFromBedrock(resp.Usage),
	}
	var textParts, thinkParts []string
	for _, block := range resp.Output.Message.Content {
		if block.ReasoningContent != nil && block.ReasoningContent.ReasoningText.Text != "" {
			thinkParts = append(thinkParts, block.ReasoningContent.ReasoningText.Text)
		}
		if block.Text != "" {
			textParts = append(textParts, block.Text)
		}
		if block.ToolUse != nil && block.ToolUse.Name != "" {
			argsBytes, mErr := json.Marshal(block.ToolUse.Input)
			if mErr != nil {
				return nil, fmt.Errorf("failed to marshal bedrock tool input: %w", mErr)
			}
			result.ToolCalls = append(result.ToolCalls, FunctionCall{
				ID:        block.ToolUse.ToolUseID,
				Name:      block.ToolUse.Name,
				Arguments: string(argsBytes),
			})
		}
	}
	result.Content = strings.Join(textParts, "")
	result.ReasoningContent = strings.Join(thinkParts, "")
	return result, nil
}

// Info 返回 Bedrock 模型能力元信息。
func (p *BedrockProvider) Info() ModelInfo {
	maxCtx := bedrockDefaultMaxContext
	lower := strings.ToLower(p.config.ModelID)
	if strings.Contains(lower, "nova-pro") || strings.Contains(lower, "nova-lite") {
		maxCtx = 300000
	} else if strings.Contains(lower, "llama3") {
		maxCtx = 128000
	}
	return ModelInfo{
		Name:              p.config.ModelID,
		Provider:          "bedrock",
		MaxContext:        maxCtx,
		SupportsTools:     true,
		SupportsStreaming: true,
	}
}

// ===== 内部请求构造与签名执行 =====

func (p *BedrockProvider) buildSignedHTTPRequest(ctx context.Context, model, action string, body any) (*http.Request, error) {
	bodyBytes, err := jsonutil.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal bedrock request: %w", err)
	}

	endpointURL := fmt.Sprintf("%s/model/%s/%s", p.config.Endpoint, awsURIEscape(model, true), action)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create bedrock request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", userAgent)

	creds := awsV4Credentials{
		AccessKeyID:     p.config.AccessKeyID,
		SecretAccessKey: p.config.SecretAccessKey,
		SessionToken:    p.config.SessionToken,
	}
	if err := signAWSV4(httpReq, bodyBytes, creds, p.config.Region, bedrockServiceName, time.Now()); err != nil {
		return nil, err
	}
	return httpReq, nil
}

func (p *BedrockProvider) doSignedRequest(ctx context.Context, model, action string, body any) ([]byte, error) {
	httpReq, err := p.buildSignedHTTPRequest(ctx, model, action, body)
	if err != nil {
		return nil, err
	}

	resp, err := p.BaseProvider.Client().Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("bedrock request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("failed to read bedrock response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, p.parseErrorResponse(resp.StatusCode, respBody, resp.Header)
	}
	return respBody, nil
}

func (p *BedrockProvider) streamConverse(ctx context.Context, model string, body any) (<-chan Chunk, error) {
	httpReq, err := p.buildSignedHTTPRequest(ctx, model, "converse-stream", body)
	if err != nil {
		return nil, err
	}

	resp, err := p.BaseProvider.StreamClient().Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("bedrock stream request failed: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
		return nil, p.parseErrorResponse(resp.StatusCode, respBody, resp.Header)
	}

	ch := make(chan Chunk, 32)
	go func() {
		defer close(ch)
		defer resp.Body.Close()

		var finishReason string
		// 记录 contentBlockIndex -> toolIndex 映射，支持多工具并发流式增量
		blockToToolIdx := make(map[int]int)
		nextToolIdx := 0

		for {
			select {
			case <-ctx.Done():
				return
			default:
			}

			frame, err := readBedrockEventFrame(resp.Body)
			if err != nil {
				if !errors.Is(err, io.EOF) {
					slog.Warn("Bedrock 流式帧读取错误", "error", err)
					sendChunk(ctx, ch, Chunk{Error: err.Error(), Done: true})
					return
				}
				break
			}

			if frame.Headers[":message-type"] == "exception" {
				var exc struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal(frame.Payload, &exc)
				errMsg := exc.Message
				if errMsg == "" {
					errMsg = string(frame.Payload)
				}
				if exType := frame.Headers[":exception-type"]; exType != "" {
					errMsg = exType + ": " + errMsg
				}
				sendChunk(ctx, ch, Chunk{Error: errMsg, Done: true})
				return
			}

			eventType := frame.Headers[":event-type"]
			switch eventType {
			case "contentBlockStart":
				var ev struct {
					ContentBlockIndex int `json:"contentBlockIndex"`
					Start             struct {
						ToolUse *struct {
							ToolUseID string `json:"toolUseId"`
							Name      string `json:"name"`
						} `json:"toolUse"`
					} `json:"start"`
				}
				if json.Unmarshal(frame.Payload, &ev) == nil && ev.Start.ToolUse != nil {
					tIdx := nextToolIdx
					nextToolIdx++
					blockToToolIdx[ev.ContentBlockIndex] = tIdx
					if !sendChunk(ctx, ch, Chunk{
						ToolCallDeltas: []ToolCallDelta{{
							Index: tIdx,
							ID:    ev.Start.ToolUse.ToolUseID,
							Name:  ev.Start.ToolUse.Name,
						}},
					}) {
						return
					}
				}

			case "contentBlockDelta":
				var ev struct {
					ContentBlockIndex int `json:"contentBlockIndex"`
					Delta             struct {
						Text    string `json:"text"`
						ToolUse *struct {
							Input string `json:"input"`
						} `json:"toolUse"`
						ReasoningContent *struct {
							Text string `json:"text"`
						} `json:"reasoningContent"`
					} `json:"delta"`
				}
				if json.Unmarshal(frame.Payload, &ev) == nil {
					var chunk Chunk
					var emit bool
					if ev.Delta.Text != "" {
						chunk.Content = ev.Delta.Text
						emit = true
					}
					if ev.Delta.ReasoningContent != nil && ev.Delta.ReasoningContent.Text != "" {
						chunk.ReasoningDelta = ev.Delta.ReasoningContent.Text
						emit = true
					}
					if ev.Delta.ToolUse != nil && ev.Delta.ToolUse.Input != "" {
						tIdx, ok := blockToToolIdx[ev.ContentBlockIndex]
						if !ok {
							tIdx = nextToolIdx
							nextToolIdx++
							blockToToolIdx[ev.ContentBlockIndex] = tIdx
						}
						chunk.ToolCallDeltas = []ToolCallDelta{{
							Index:          tIdx,
							ArgumentsDelta: ev.Delta.ToolUse.Input,
						}}
						emit = true
					}
					if emit && !sendChunk(ctx, ch, chunk) {
						return
					}
				}

			case "messageStop":
				var ev struct {
					StopReason string `json:"stopReason"`
				}
				if json.Unmarshal(frame.Payload, &ev) == nil {
					finishReason = ev.StopReason
				}

			case "metadata":
				var ev struct {
					Usage bedrockUsage `json:"usage"`
				}
				if json.Unmarshal(frame.Payload, &ev) == nil {
					u := usageFromBedrock(ev.Usage)
					sendChunk(ctx, ch, Chunk{
						Done:         true,
						FinishReason: finishReason,
						Usage:        &u,
					})
					return
				}
			}
		}

		sendChunk(ctx, ch, Chunk{
			Done:         true,
			FinishReason: finishReason,
		})
	}()

	return ch, nil
}

func (p *BedrockProvider) parseErrorResponse(statusCode int, body []byte, header http.Header) error {
	var errResp struct {
		Message string `json:"message"`
		Type    string `json:"__type"`
	}
	if json.Unmarshal(body, &errResp) == nil && errResp.Message != "" {
		apiErr := &APIError{
			Message: errResp.Message,
			Type:    errResp.Type,
		}
		return NewHTTPErrorOrAPIError("bedrock", statusCode, body, header, apiErr, true)
	}
	return NewHTTPError("bedrock", statusCode, body, header)
}

func (p *BedrockProvider) buildConverseBody(
	msgs []ChatMessage,
	temp *float64,
	maxTokens int,
	tools []ToolDefinition,
) map[string]any {
	var systemBlocks []map[string]any
	var convMsgs []map[string]any
	var pendingToolResults []map[string]any

	flushToolResults := func() {
		if len(pendingToolResults) == 0 {
			return
		}
		convMsgs = append(convMsgs, map[string]any{
			"role":    "user",
			"content": pendingToolResults,
		})
		pendingToolResults = nil
	}

	for _, m := range msgs {
		if m.Role == "system" {
			if m.Content != "" {
				systemBlocks = append(systemBlocks, map[string]any{"text": m.Content})
			}
			continue
		}
		if m.Role == "tool" {
			status := "success"
			if m.IsToolError {
				status = "error"
			}
			pendingToolResults = append(pendingToolResults, map[string]any{
				"toolResult": map[string]any{
					"toolUseId": m.ToolCallID,
					"content":   []map[string]any{{"text": m.Content}},
					"status":    status,
				},
			})
			continue
		}
		flushToolResults()

		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		var content []map[string]any
		if m.Content != "" {
			content = append(content, map[string]any{"text": m.Content})
		}
		for _, tc := range m.ToolCalls {
			inputObj := map[string]any{}
			if tc.Arguments != "" {
				_ = json.Unmarshal([]byte(tc.Arguments), &inputObj)
			}
			content = append(content, map[string]any{
				"toolUse": map[string]any{
					"toolUseId": tc.ID,
					"name":      tc.Name,
					"input":     inputObj,
				},
			})
		}
		if len(content) == 0 {
			content = []map[string]any{{"text": ""}}
		}
		convMsgs = append(convMsgs, map[string]any{
			"role":    role,
			"content": content,
		})
	}
	flushToolResults()

	if len(convMsgs) == 0 {
		convMsgs = []map[string]any{
			{"role": "user", "content": []map[string]any{{"text": "Hello"}}},
		}
	}

	body := map[string]any{
		"messages": convMsgs,
	}
	if len(systemBlocks) > 0 {
		body["system"] = systemBlocks
	}

	infCfg := map[string]any{}
	if maxTokens > 0 {
		infCfg["maxTokens"] = maxTokens
	}
	if temp != nil && *temp >= 0 {
		infCfg["temperature"] = *temp
	}
	if len(infCfg) > 0 {
		body["inferenceConfig"] = infCfg
	}

	if len(tools) > 0 {
		bedrockTools := make([]map[string]any, len(tools))
		for i, t := range tools {
			params := t.Function.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			bedrockTools[i] = map[string]any{
				"toolSpec": map[string]any{
					"name":        t.Function.Name,
					"description": t.Function.Description,
					"inputSchema": map[string]any{
						"json": params,
					},
				},
			}
		}
		body["toolConfig"] = map[string]any{
			"tools": bedrockTools,
		}
	}

	return body
}

func usageFromBedrock(u bedrockUsage) Usage {
	total := u.TotalTokens
	if total == 0 {
		total = u.InputTokens + u.OutputTokens
	}
	return Usage{
		PromptTokens:        u.InputTokens,
		CompletionTokens:    u.OutputTokens,
		TotalTokens:         total,
		CachedPromptTokens:  u.CacheReadInputTokens,
		CacheCreationTokens: u.CacheWriteInputTokens,
	}
}

// ===== Bedrock API 响应结构 =====

type bedrockUsage struct {
	InputTokens           int `json:"inputTokens"`
	OutputTokens          int `json:"outputTokens"`
	TotalTokens           int `json:"totalTokens"`
	CacheReadInputTokens  int `json:"cacheReadInputTokens,omitempty"`
	CacheWriteInputTokens int `json:"cacheWriteInputTokens,omitempty"`
}

type bedrockConverseResponse struct {
	Output struct {
		Message struct {
			Role    string `json:"role"`
			Content []struct {
				Text    string `json:"text,omitempty"`
				ToolUse *struct {
					ToolUseID string         `json:"toolUseId"`
					Name      string         `json:"name"`
					Input     map[string]any `json:"input"`
				} `json:"toolUse,omitempty"`
				ReasoningContent *struct {
					ReasoningText struct {
						Text string `json:"text"`
					} `json:"reasoningText"`
				} `json:"reasoningContent,omitempty"`
			} `json:"content"`
		} `json:"message"`
	} `json:"output"`
	StopReason string       `json:"stopReason"`
	Usage      bedrockUsage `json:"usage"`
}
