// Package core 提供 Synth 轻量核心 Agent 运行时公共 API。
//
// 相比全量导出包 synth/pkg，本包剥离了 gRPC、Protobuf、pgvector/pgx、WASM/wazero、etcd、Redis 与 YAML 依赖，
// 仅保留 ReActLoop / CapabilityAgent / Tool 系统 / 记忆接口 / LLM Provider / EventsSeq / AG-UI SSE 处理器。
package core

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/llm"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/memory"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/tools"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/tools/builtin"
)

type (
	Agent           = agent.Agent
	ReActAgent      = agent.ReActAgent
	CapabilityAgent = agent.CapabilityAgent
	AgentOption     = agent.AgentOption
	Message         = agent.Message
	Role            = agent.Role
	Metadata        = agent.Metadata
	ToolCall        = agent.ToolCall
	ToolResult      = agent.ToolResult
	Response        = agent.Response
	AgentStats      = agent.AgentStats
	StreamEvent     = agent.StreamEvent
	StreamEventType = agent.StreamEventType
	Session         = agent.Session
	SessionOption   = agent.SessionOption
	MetricsRecorder = agent.MetricsRecorder
	RAGConfig       = agent.RAGConfig
	RAGDocument     = agent.RAGDocument

	AGUIHandler    = agent.AGUIHandler
	AGUIEvent      = agent.AGUIEvent
	AGUIEventType  = agent.AGUIEventType
	AGUIMessage    = agent.AGUIMessage
	AGUIRequest    = agent.AGUIRequest
	AGUIOption     = agent.AGUIOption
	AGUIStateStore = agent.AGUIStateStore

	Provider           = llm.Provider
	ToolStreamProvider = llm.ToolStreamProvider
	Config             = llm.Config
	CompletionRequest  = llm.CompletionRequest
	CompletionResponse = llm.CompletionResponse
	ChatMessage        = llm.ChatMessage
	Chunk              = llm.Chunk
	ToolCallDelta      = llm.ToolCallDelta
	CacheControl       = llm.CacheControl
	ThinkingConfig     = llm.ThinkingConfig

	Tool           = tools.Tool
	ToolRegistry   = tools.Registry
	ToolExecutor   = tools.Executor
	Result         = tools.Result
	ScopePolicy    = tools.ScopePolicy
	FileScopePolicy = tools.FileScopePolicy
	ToolkitConfig  = builtin.ToolkitConfig

	Memory        = memory.Memory
	InMemoryStore = memory.InMemoryStore
)

const (
	RoleSystem    = agent.RoleSystem
	RoleUser      = agent.RoleUser
	RoleAssistant = agent.RoleAssistant
	RoleTool      = agent.RoleTool

	RAGModeAuto = agent.RAGModeAuto

	StreamEventToken         = agent.StreamEventToken
	StreamEventThought       = agent.StreamEventThought
	StreamEventThinking      = agent.StreamEventThinking
	StreamEventToolCall      = agent.StreamEventToolCall
	StreamEventToolCallDelta = agent.StreamEventToolCallDelta
	StreamEventToolResult    = agent.StreamEventToolResult
	StreamEventComplete      = agent.StreamEventComplete
	StreamEventError         = agent.StreamEventError

	AGUIEventRunStarted         = agent.AGUIEventRunStarted
	AGUIEventRunFinished        = agent.AGUIEventRunFinished
	AGUIEventRunError           = agent.AGUIEventRunError
	AGUIEventStepStarted        = agent.AGUIEventStepStarted
	AGUIEventStepFinished       = agent.AGUIEventStepFinished
	AGUIEventTextMessageStart   = agent.AGUIEventTextMessageStart
	AGUIEventTextMessageContent = agent.AGUIEventTextMessageContent
	AGUIEventTextMessageEnd     = agent.AGUIEventTextMessageEnd
	AGUIEventThinkingStart      = agent.AGUIEventThinkingStart
	AGUIEventThinkingContent    = agent.AGUIEventThinkingContent
	AGUIEventThinkingEnd        = agent.AGUIEventThinkingEnd
	AGUIEventToolCallStart      = agent.AGUIEventToolCallStart
	AGUIEventToolCallArgs       = agent.AGUIEventToolCallArgs
	AGUIEventToolCallEnd        = agent.AGUIEventToolCallEnd
	AGUIEventToolCallResult     = agent.AGUIEventToolCallResult
	AGUIEventStateSnapshot      = agent.AGUIEventStateSnapshot
	AGUIEventStateDelta         = agent.AGUIEventStateDelta
)

var (
	NewAgent        = agent.NewAgent
	WithMaxTurns    = agent.WithMaxTurns
	WithTemperature = agent.WithTemperature
	WithSessionID   = agent.WithSessionID
	WithToolkit     = agent.WithToolkit
	WithMemory      = agent.WithMemory
	WithCache       = agent.WithCache
	WithRAG         = agent.WithRAG
	WithMetrics     = agent.WithMetrics
	WithFileScope   = agent.WithFileScope
	WithInputGuard  = agent.WithInputGuard
	UserMessage     = agent.UserMessage
	SystemMessage   = agent.SystemMessage
	NewSession      = agent.NewSession
	SessWithID      = agent.SessWithID

	NewAGUIHandler         = agent.NewAGUIHandler
	WithAGUICORS           = agent.WithAGUICORS
	WithAGUIAgentFactory   = agent.WithAGUIAgentFactory
	WithAGUIStateStore     = agent.WithAGUIStateStore
	NewMemoryAGUIStateStore = agent.NewMemoryAGUIStateStore

	NewOpenAIProvider    = llm.NewOpenAIProvider
	NewAnthropicProvider = llm.NewAnthropicProvider
	NewGeminiProvider    = llm.NewGeminiProvider
	NewOllamaProvider    = llm.NewOllamaProvider
	NewDeepSeekProvider  = llm.NewDeepSeekProvider
	NewDemoProvider      = llm.NewDemoProvider
	ConfigFromEnv        = llm.ConfigFromEnv

	NewToolRegistry    = tools.NewRegistry
	NewToolExecutor    = tools.NewExecutor
	NewToolResult      = tools.NewResult
	NewToolErrorResult = tools.NewErrorResult
	NewFileScopePolicy = tools.NewFileScopePolicy
	DefaultToolkit     = builtin.DefaultToolkit
	MinimalToolkit     = builtin.MinimalToolkit
	NewInMemoryStore   = memory.NewInMemoryStore
)
