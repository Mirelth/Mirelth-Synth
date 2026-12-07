package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"
)

const (
	// Azure 默认配置
	azureDefaultBaseURL    = "https://resource.openai.azure.com"
	azureDefaultAPIVersion = "2024-02-15-preview"
	azureDefaultTimeout    = 120 * time.Second
)

var (
	ErrAzureDeploymentRequired = errors.New("azure deployment name is required")
	ErrAzureResourceRequired   = errors.New("azure resource name or base URL is required")
)

// AzureConfig 是 Azure OpenAI 的专有配置
type AzureConfig struct {
	// ResourceName Azure OpenAI 资源名称 (如 "my-resource")
	// 将用于构建 URL: https://{resource}.openai.azure.com
	ResourceName string `json:"resource_name"`

	// DeploymentName Azure 部署名称 (替代 OpenAI 的 model 参数)
	DeploymentName string `json:"deployment_name"`

	// APIVersion Azure API 版本 (默认 "2024-02-15-preview")
	APIVersion string `json:"api_version"`

	// EmbeddingDeploymentName Embedding 模型的部署名称
	// 如果为空，则使用 DeploymentName
	EmbeddingDeploymentName string `json:"embedding_deployment_name"`

	// APIKey Azure OpenAI API Key
	APIKey string `json:"api_key"`

	// BaseURL 自定义 Base URL（优先级高于 ResourceName）
	BaseURL string `json:"base_url,omitempty"`

	// Temperature 生成温度
	Temperature float64 `json:"temperature,omitempty"`

	// MaxTokens 最大生成 token 数
	MaxTokens int `json:"max_tokens,omitempty"`
}

// AzureOpenAIProvider 实现了 Azure OpenAI 的 Provider 接口
//
// v6.x（评估报告 §五.1）：嵌入 BaseProvider 复用共享 HTTP 底座，
// 消除重复 doRequest / client。
type AzureOpenAIProvider struct {
	config AzureConfig
	*BaseProvider
}

// NewAzureOpenAIProvider 创建 Azure OpenAI Provider
func NewAzureOpenAIProvider(cfg AzureConfig) (*AzureOpenAIProvider, error) {
	if cfg.APIKey == "" {
		return nil, ErrAPIKeyRequired
	}

	if cfg.DeploymentName == "" {
		return nil, ErrAzureDeploymentRequired
	}

	// 构建 Base URL
	baseURL := cfg.BaseURL
	if baseURL == "" {
		if cfg.ResourceName == "" {
			return nil, ErrAzureResourceRequired
		}
		baseURL = fmt.Sprintf("https://%s.openai.azure.com", cfg.ResourceName)
	}
	cfg.BaseURL = strings.TrimRight(baseURL, "/")

	if cfg.APIVersion == "" {
		cfg.APIVersion = azureDefaultAPIVersion
	}

	return &AzureOpenAIProvider{
		config:       cfg,
		BaseProvider: NewBaseProvider(azureDefaultTimeout),
	}, nil
}

// Complete 执行补全请求
func (p *AzureOpenAIProvider) Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	// perf-v6 round 8 Task 4: typed request struct 减少反射
	azureReq := azureChatRequest{
		Messages: p.buildMessages(req.Messages),
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		azureReq.Temperature = temp
	}
	if req.MaxTokens > 0 {
		azureReq.MaxTokens = req.MaxTokens
	} else if p.config.MaxTokens > 0 {
		azureReq.MaxTokens = p.config.MaxTokens
	}

	path := fmt.Sprintf("/openai/deployments/%s/chat/completions", p.config.DeploymentName)
	raw, err := p.doRequest(ctx, path, azureReq)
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
		Model:   p.config.DeploymentName,
		Content: choice.Message.Content,
		Role:    choice.Message.Role,
		Usage: Usage{
			PromptTokens:     resp.Usage.PromptTokens,
			CompletionTokens: resp.Usage.CompletionTokens,
			TotalTokens:      resp.Usage.TotalTokens,
		},
	}, nil
}

// Stream 执行流式补全请求
func (p *AzureOpenAIProvider) Stream(ctx context.Context, req *CompletionRequest) (<-chan Chunk, error) {
	azureReq := azureChatRequest{
		Messages: p.buildMessages(req.Messages),
		Stream:   true,
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		azureReq.Temperature = temp
	}
	if req.MaxTokens > 0 {
		azureReq.MaxTokens = req.MaxTokens
	} else if p.config.MaxTokens > 0 {
		azureReq.MaxTokens = p.config.MaxTokens
	}

	path := fmt.Sprintf("/openai/deployments/%s/chat/completions", p.config.DeploymentName)
	resp, err := p.BaseProvider.DoStreamRequest(ctx, p.buildURL(path), map[string]string{
		"api-key": p.config.APIKey,
	}, azureReq, "azure")
	if err != nil {
		return nil, err
	}
	return streamOpenAISSE(ctx, resp, "azure"), nil
}

// StreamWithTools 支持 Azure OpenAI 流式文本与工具调用参数 delta。
func (p *AzureOpenAIProvider) StreamWithTools(ctx context.Context, req *ToolCallRequest) (<-chan Chunk, error) {
	azureReq := azureChatRequest{
		Messages: p.buildMessages(req.Messages),
		Tools:    convertOpenAITools(req.Tools),
		Stream:   true,
	}
	if temp := ResolveTemperature(req.Temperature, p.config.Temperature); temp != nil {
		azureReq.Temperature = temp
	}
	if req.MaxTokens > 0 {
		azureReq.MaxTokens = req.MaxTokens
	} else if p.config.MaxTokens > 0 {
		azureReq.MaxTokens = p.config.MaxTokens
	}

	path := fmt.Sprintf("/openai/deployments/%s/chat/completions", p.config.DeploymentName)
	resp, err := p.BaseProvider.DoStreamRequest(ctx, p.buildURL(path), map[string]string{
		"api-key": p.config.APIKey,
	}, azureReq, "azure")
	if err != nil {
		return nil, err
	}
	return streamOpenAISSE(ctx, resp, "azure"), nil
}

// CallTools 执行tool调用请求
func (p *AzureOpenAIProvider) CallTools(ctx context.Context, req *ToolCallRequest) (*ToolCallResponse, error) {
	tools := make([]openaiTool, len(req.Tools))
	for i, t := range req.Tools {
		var paramsRaw json.RawMessage
		if t.Function.Parameters != nil {
			if raw, err := json.Marshal(t.Function.Parameters); err == nil {
				paramsRaw = raw
			}
		}
		tools[i] = openaiTool{
			Type: t.Type,
			Function: openaiToolFunction{
				Name:        t.Function.Name,
				Description: t.Function.Description,
				Parameters:  paramsRaw,
			},
		}
	}

	azureReq := azureChatRequest{
		Messages: p.buildMessages(req.Messages),
		Tools:    tools,
	}
	if p.config.Temperature > 0 {
		t := p.config.Temperature
		azureReq.Temperature = &t
	}
	if p.config.MaxTokens > 0 {
		azureReq.MaxTokens = p.config.MaxTokens
	}

	path := fmt.Sprintf("/openai/deployments/%s/chat/completions", p.config.DeploymentName)
	raw, err := p.doRequest(ctx, path, azureReq)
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

// Embeddings 执行向量嵌入请求
func (p *AzureOpenAIProvider) Embeddings(ctx context.Context, texts []string) ([][]float32, error) {
	deployment := p.config.EmbeddingDeploymentName
	if deployment == "" {
		deployment = p.config.DeploymentName
	}

	embedReq := openaiEmbedRequest{
		Input: texts,
	}

	path := fmt.Sprintf("/openai/deployments/%s/embeddings", deployment)
	raw, err := p.doRequest(ctx, path, embedReq)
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

// Info 返回模型信息
func (p *AzureOpenAIProvider) Info() ModelInfo {
	maxCtx := 128000
	// 根据部署名称推断上下文窗口大小
	deployment := strings.ToLower(p.config.DeploymentName)
	if strings.Contains(deployment, "gpt-4o") {
		maxCtx = 128000
	} else if strings.Contains(deployment, "gpt-4-32k") {
		maxCtx = 32768
	} else if strings.Contains(deployment, "gpt-4") {
		maxCtx = 8192
	} else if strings.Contains(deployment, "gpt-35-turbo-16k") {
		maxCtx = 16384
	} else if strings.Contains(deployment, "gpt-35") || strings.Contains(deployment, "gpt-3.5") {
		maxCtx = 4096
	}

	return ModelInfo{
		Name:              p.config.DeploymentName,
		Provider:          "azure-openai",
		MaxContext:        maxCtx,
		SupportsTools:     true,
		SupportsStreaming: true,
	}
}

// buildURL 构建完整的 Azure OpenAI 请求 URL
func (p *AzureOpenAIProvider) buildURL(path string) string {
	return fmt.Sprintf("%s%s?api-version=%s", p.config.BaseURL, path, p.config.APIVersion)
}

// doRequest 委托 BaseProvider.DoRequestCustom 复用共享 HTTP 底座。
//
// v6.x：Azure 认证头（api-key）与 URL 构造（api-version query）保持
// 原有行为，但 HTTP client / 响应体限流读取不再重复实现。
func (p *AzureOpenAIProvider) doRequest(ctx context.Context, path string, body any) (json.RawMessage, error) {
	headers := map[string]string{"api-key": p.config.APIKey}
	raw, err := p.BaseProvider.DoRequestCustom(ctx, p.buildURL(path), "POST", headers, body, "azure")
	if err != nil {
		return nil, err
	}
	return raw, nil
}

// buildMessages 构建消息列表
func (p *AzureOpenAIProvider) buildMessages(msgs []ChatMessage) []map[string]any {
	return BuildOpenAIMessages(msgs)
}

// AzureConfigFromEnv 从环境变量加载 Azure OpenAI 配置
func AzureConfigFromEnv(prefix string) AzureConfig {
	if prefix == "" {
		prefix = "SYNTH_AZURE"
	}

	cfg := AzureConfig{
		ResourceName:            os.Getenv(prefix + "_RESOURCE_NAME"),
		DeploymentName:          os.Getenv(prefix + "_DEPLOYMENT_NAME"),
		APIVersion:              os.Getenv(prefix + "_API_VERSION"),
		EmbeddingDeploymentName: os.Getenv(prefix + "_EMBEDDING_DEPLOYMENT_NAME"),
		APIKey:                  os.Getenv(prefix + "_API_KEY"),
		BaseURL:                 os.Getenv(prefix + "_BASE_URL"),
		Temperature:             envFloat(prefix+"_TEMPERATURE", 0),
		MaxTokens:               envInt(prefix+"_MAX_TOKENS", 0),
	}

	if cfg.BaseURL == "" && cfg.ResourceName == "" {
		slog.Warn("Azure 配置缺少 Endpoint：BASE_URL 和 RESOURCE_NAME 均为空")
	}

	return cfg
}
