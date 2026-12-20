// Package llm 提供 Synth 的纯标准库轻量 LLM 抽象与多厂商 Provider 公共入口。
// 本包零第三方重依赖（无 sqlite/grpc/wazero/pgx/yaml），适合只需要统一 LLM 调用与流式工具增量的 Go 项目按需引入。
package llm

import "github.com/Mirelth/Mirelth-Synth/v9/synth/internal/llm"

type (
	Provider           = llm.Provider
	ToolStreamProvider = llm.ToolStreamProvider
	Embedder           = llm.Embedder
	Config             = llm.Config
	CompletionRequest  = llm.CompletionRequest
	CompletionResponse = llm.CompletionResponse
	ChatMessage        = llm.ChatMessage
	ToolCallRequest    = llm.ToolCallRequest
	ToolCallResponse   = llm.ToolCallResponse
	ToolCallDelta      = llm.ToolCallDelta
	Chunk              = llm.Chunk
	ModelInfo          = llm.ModelInfo
	Usage              = llm.Usage
	FunctionCall       = llm.FunctionCall
	FunctionDefinition = llm.FunctionDefinition
	ToolDefinition     = llm.ToolDefinition
	CacheControl       = llm.CacheControl
	ThinkingConfig     = llm.ThinkingConfig
	ResponseFormat     = llm.ResponseFormat
	ResponseFormatType = llm.ResponseFormatType
	SchemaDef          = llm.SchemaDef
	APIError           = llm.APIError
	RetryableError     = llm.RetryableError
	ResilientConfig    = llm.ResilientConfig
	ResilientProvider  = llm.ResilientProvider
	AzureConfig        = llm.AzureConfig

	InMemoryCacheFullConfig = llm.InMemoryCacheFullConfig
	CompletionRequestExt    = llm.CompletionRequestExt
	ChatMessageExt          = llm.ChatMessageExt
	MultimodalContent       = llm.MultimodalContent

	OpenAIProvider           = llm.OpenAIProvider
	AnthropicProvider        = llm.AnthropicProvider
	GeminiProvider           = llm.GeminiProvider
	OllamaProvider           = llm.OllamaProvider
	AzureOpenAIProvider      = llm.AzureOpenAIProvider
	CohereProvider           = llm.CohereProvider
	MistralProvider          = llm.MistralProvider
	DeepSeekProvider         = llm.DeepSeekProvider
	QwenProvider             = llm.QwenProvider
	GLMProvider              = llm.GLMProvider
	DemoProvider             = llm.DemoProvider
)

const (
	ResponseFormatText       = llm.ResponseFormatText
	ResponseFormatJSONObject = llm.ResponseFormatJSONObject
	ResponseFormatJSONSchema = llm.ResponseFormatJSONSchema
)

var (
	NewOpenAIProvider      = llm.NewOpenAIProvider
	NewAnthropicProvider   = llm.NewAnthropicProvider
	NewGeminiProvider      = llm.NewGeminiProvider
	NewOllamaProvider      = llm.NewOllamaProvider
	NewAzureOpenAIProvider = llm.NewAzureOpenAIProvider
	NewCohereProvider      = llm.NewCohereProvider
	NewMistralProvider     = llm.NewMistralProvider
	NewDeepSeekProvider    = llm.NewDeepSeekProvider
	NewQwenProvider        = llm.NewQwenProvider
	NewGLMProvider         = llm.NewGLMProvider
	NewDemoProvider        = llm.NewDemoProvider
	NewResilientProvider   = llm.NewResilientProvider
	DefaultResilientConfig = llm.DefaultResilientConfig
	ConfigFromEnv          = llm.ConfigFromEnv
	Float64Ptr             = llm.Float64Ptr
	ResolveTemperature     = llm.ResolveTemperature

	NewInMemoryCacheWithFullConfig = llm.NewInMemoryCacheWithFullConfig
	NewOpenAIMultimodalProvider    = llm.NewOpenAIMultimodalProvider
	NewAnthropicVisionProvider     = llm.NewAnthropicVisionProvider
	NewGeminiMultimodalProvider    = llm.NewGeminiMultimodalProvider
	NewUserMultimodalMessage       = llm.NewUserMultimodalMessage
	NewTextContent                 = llm.NewTextContent
	NewImageB64Content             = llm.NewImageB64Content

	ErrNotSupported        = llm.ErrNotSupported
	ErrAPIKeyRequired      = llm.ErrAPIKeyRequired
	ErrEmptyResponse       = llm.ErrEmptyResponse
	ErrResponseParseFailed = llm.ErrResponseParseFailed
	ErrLLMCallFailed       = llm.ErrLLMCallFailed
)
