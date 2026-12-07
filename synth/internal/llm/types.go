package llm

import (
	"context"
)

// Provider 是 LLM Provider 的统一接口。
// 实现者需提供同步补全（Complete）、流式补全（Stream）和tool调用（CallTools）能力。
// Stream 返回只读 channel（<-chan Chunk），调用方通过 range 消费，channel 在流结束后由 Provider 关闭。
type Provider interface {
	Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error)
	Stream(ctx context.Context, req *CompletionRequest) (<-chan Chunk, error)
	CallTools(ctx context.Context, req *ToolCallRequest) (*ToolCallResponse, error)
	Info() ModelInfo
}

// Embedder 嵌入接口，用于需要嵌入功能的场景
// 不支持 Embeddings 的 Provider 可不实现此接口，调用方通过类型断言检查
type Embedder interface {
	Embeddings(ctx context.Context, texts []string) ([][]float32, error)
}

// ToolStreamProvider 是可选扩展接口：支持在同一流中增量产出文本、思考链与工具调用参数 delta。
// 实现者可被 ReActAgent 流式路径自动发现并使用，无需破坏既有 Provider 接口。
type ToolStreamProvider interface {
	Provider
	StreamWithTools(ctx context.Context, req *ToolCallRequest) (<-chan Chunk, error)
}

// CacheControl 描述 Prompt Caching 断点控制（Anthropic cache_control 等）。
type CacheControl struct {
	Type string `json:"type"`          // 例如 "ephemeral"
	TTL  string `json:"ttl,omitempty"` // 例如 "5m" | "1h"
}

// ThinkingConfig 描述推理/思考链配置（Anthropic Extended Thinking / OpenAI reasoning_effort / Gemini thinking）。
type ThinkingConfig struct {
	Enabled      bool   `json:"enabled,omitempty"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
	Effort       string `json:"effort,omitempty"` // "low" | "medium" | "high"
}

// ToolCallDelta 表示流式返回中的工具调用参数增量片段。
type ToolCallDelta struct {
	Index          int    `json:"index"`
	ID             string `json:"id,omitempty"`
	Name           string `json:"name,omitempty"`
	ArgumentsDelta string `json:"arguments_delta,omitempty"`
}

type Config struct {
	APIKey      string         `json:"-"`
	BaseURL     string         `json:"base_url,omitempty"`
	Model       string         `json:"model"`
	Temperature float64        `json:"temperature,omitempty"`
	MaxTokens   int            `json:"max_tokens,omitempty"`
	Extra       map[string]any `json:"extra,omitempty"`
}

type CompletionRequest struct {
	Messages        []ChatMessage    `json:"messages"`
	Model           string           `json:"model,omitempty"`
	Temperature     *float64         `json:"temperature,omitempty"` // 指针类型，用于区分"未设置"和显式设为 0
	MaxTokens       int              `json:"max_tokens,omitempty"`
	Stream          bool             `json:"stream,omitempty"`
	Tools           []ToolDefinition `json:"tools,omitempty"`
	Thinking        *ThinkingConfig  `json:"thinking,omitempty"`
	UseResponsesAPI bool             `json:"use_responses_api,omitempty"`
	ResponseFormat  *ResponseFormat  `json:"response_format,omitempty"` // 结构化输出格式控制
}

type ChatMessage struct {
	Role              string         `json:"role"`
	Content           string         `json:"content"`
	ToolCalls         []FunctionCall `json:"tool_calls,omitempty"`
	ToolCallID        string         `json:"tool_call_id,omitempty"`
	IsToolError       bool           `json:"is_error,omitempty"`
	ReasoningContent  string         `json:"reasoning_content,omitempty"`
	ThinkingSignature string         `json:"thinking_signature,omitempty"`
	CacheControl      *CacheControl  `json:"cache_control,omitempty"`
}

type CompletionResponse struct {
	ID                string `json:"id"`
	Model             string `json:"model"`
	Content           string `json:"content"`
	Role              string `json:"role"`
	ReasoningContent  string `json:"reasoning_content,omitempty"`
	ThinkingSignature string `json:"thinking_signature,omitempty"`
	Usage             Usage  `json:"usage"`
}

type Chunk struct {
	Content        string          `json:"content"`
	Done           bool            `json:"done"`
	Usage          *Usage          `json:"usage,omitempty"`
	ReasoningDelta string          `json:"reasoning_delta,omitempty"`
	ToolCallDeltas []ToolCallDelta `json:"tool_call_deltas,omitempty"`
	FinishReason   string          `json:"finish_reason,omitempty"`
	// Error 携带流中途的错误帧（如 provider 返回 429/5xx JSON error）。
	// 消费者必须检查该字段；空字符串表示正常 chunk。
	Error string `json:"error,omitempty"`
}

type ToolCallRequest struct {
	Messages        []ChatMessage    `json:"messages"`
	Tools           []ToolDefinition `json:"tools"`
	Model           string           `json:"model,omitempty"`
	Temperature     *float64         `json:"temperature,omitempty"`
	MaxTokens       int              `json:"max_tokens,omitempty"`
	Thinking        *ThinkingConfig  `json:"thinking,omitempty"`
	UseResponsesAPI bool             `json:"use_responses_api,omitempty"`
	ResponseFormat  *ResponseFormat  `json:"response_format,omitempty"`
}

type ToolDefinition struct {
	Type     string             `json:"type"`
	Function FunctionDefinition `json:"function"`
}

type FunctionDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type ToolCallResponse struct {
	Content           string         `json:"content"`
	ToolCalls         []FunctionCall `json:"tool_calls,omitempty"`
	ReasoningContent  string         `json:"reasoning_content,omitempty"`
	ThinkingSignature string         `json:"thinking_signature,omitempty"`
	Usage             Usage          `json:"usage"`
}

type FunctionCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ModelInfo struct {
	Name              string `json:"name"`
	Provider          string `json:"provider"`
	MaxContext        int    `json:"max_context"`
	SupportsTools     bool   `json:"supports_tools"`
	SupportsStreaming bool   `json:"supports_streaming"`
}

type Usage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	CachedPromptTokens  int `json:"cached_prompt_tokens,omitempty"`
	CacheCreationTokens int `json:"cache_creation_tokens,omitempty"`
	ReasoningTokens     int `json:"reasoning_tokens,omitempty"`
}

// ResolveTemperature 从请求和配置中解析有效温度。
// 优先级：req.Temperature（如果已设置）> config.Temperature（如果 > 0）> 未设置。
// 如果没有显式设置温度，则返回 nil。
func ResolveTemperature(reqTemp *float64, configTemp float64) *float64 {
	if reqTemp != nil {
		return reqTemp
	}
	if configTemp > 0 {
		return &configTemp
	}
	return nil
}

// Float64Ptr 是从字面值创建 *float64 的辅助函数。
func Float64Ptr(v float64) *float64 {
	return &v
}
