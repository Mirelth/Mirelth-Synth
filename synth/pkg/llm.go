// Stability: Stable — LLM 抽象层核心接口与常用 Provider 构造器（完整云端/缓存/多模态请用 synth/pkg/llm）。
package synth

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/llm"
)

type (
	Provider           = llm.Provider
	ToolStreamProvider = llm.ToolStreamProvider
	Config             = llm.Config
	CompletionRequest  = llm.CompletionRequest
	CompletionResponse = llm.CompletionResponse
	ChatMessage        = llm.ChatMessage
	ToolCallRequest    = llm.ToolCallRequest
	ToolCallResponse   = llm.ToolCallResponse
	Chunk              = llm.Chunk
	ToolCallDelta      = llm.ToolCallDelta
	CacheControl       = llm.CacheControl
	ThinkingConfig     = llm.ThinkingConfig
	ModelInfo          = llm.ModelInfo
	Usage              = llm.Usage
	FunctionCall       = llm.FunctionCall
	FunctionDefinition = llm.FunctionDefinition
	ToolDefinition     = llm.ToolDefinition
	APIError           = llm.APIError
	OpenAIProvider     = llm.OpenAIProvider
	AnthropicProvider  = llm.AnthropicProvider
	GeminiProvider     = llm.GeminiProvider
	OllamaProvider     = llm.OllamaProvider
	DemoProvider       = llm.DemoProvider
)

var (
	NewOpenAIProvider    = llm.NewOpenAIProvider
	NewAnthropicProvider = llm.NewAnthropicProvider
	NewGeminiProvider    = llm.NewGeminiProvider
	NewOllamaProvider    = llm.NewOllamaProvider
	NewDeepSeekProvider  = llm.NewDeepSeekProvider
	NewQwenProvider      = llm.NewQwenProvider
	NewGLMProvider       = llm.NewGLMProvider
	NewDemoProvider      = llm.NewDemoProvider
	ConfigFromEnv        = llm.ConfigFromEnv
)
