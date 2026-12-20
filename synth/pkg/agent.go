// Package synth 提供 Synth 框架的极简兼容核心门面（≤180 导出符号，零 grpc/wazero/pgx/etcd/redis/yaml）。
//
// 推荐新项目直接按需引入模块化轻量子包：
//   - github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core   核心运行时、StateGraph、Runner、AG-UI
//   - github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/llm    全量 LLM Provider、云厂商与弹性/缓存装饰器
//   - github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/a2a    A2A 互操作协议（按需引入 grpc）
//   - github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/wasm   签名 WASM 工具沙箱（按需引入 wazero）
//   - github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/skills 技能存储与匹配
//   - github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/eval   评测回归套件
//   - github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/studio 离线 DevUI
//   - github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/logger 结构化日志
//
// Stability: Stable — 核心 Agent 类型、Option 与消息常量保持向后兼容。
package synth

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent"
)

type (
	Agent           = agent.Agent
	ReActAgent      = agent.ReActAgent
	CapabilityAgent = agent.CapabilityAgent
	AgentOption     = agent.AgentOption
	AgentStatus     = agent.AgentStatus
	AgentStats      = agent.AgentStats
	AgentUsage      = agent.Usage
	AgentMetrics    = agent.Metrics
	Message         = agent.Message
	Role            = agent.Role
	Metadata        = agent.Metadata
	ToolCall        = agent.ToolCall
	Response        = agent.Response
	MemoryStore     = agent.MemoryStore
	StreamEvent     = agent.StreamEvent
	StreamEventType = agent.StreamEventType
	Session         = agent.Session
	SessionOption   = agent.SessionOption
)

// Version 是 Synth 框架当前语义化版本号（版本真值链唯一事实来源，由 version_gate_test.go 与 synth-check 对账）。
const Version = "9.0.0"

const (
	RoleSystem    = agent.RoleSystem
	RoleUser      = agent.RoleUser
	RoleAssistant = agent.RoleAssistant
	RoleTool      = agent.RoleTool

	StatusIdle      = agent.StatusIdle
	StatusRunning   = agent.StatusRunning
	StatusPaused    = agent.StatusPaused
	StatusCompleted = agent.StatusCompleted
	StatusFailed    = agent.StatusFailed
	StatusCancelled = agent.StatusCancelled

	StreamEventToken         = agent.StreamEventToken
	StreamEventThought       = agent.StreamEventThought
	StreamEventThinking      = agent.StreamEventThinking
	StreamEventToolCall      = agent.StreamEventToolCall
	StreamEventToolCallDelta = agent.StreamEventToolCallDelta
	StreamEventToolResult    = agent.StreamEventToolResult
	StreamEventComplete      = agent.StreamEventComplete
	StreamEventError         = agent.StreamEventError
)

var (
	NewAgent         = agent.NewAgent
	WithMaxTurns     = agent.WithMaxTurns
	WithTemperature  = agent.WithTemperature
	WithSessionID    = agent.WithSessionID
	WithToolkit      = agent.WithToolkit
	WithMemory       = agent.WithMemory
	WithFileScope    = agent.WithFileScope
	WithInputGuard   = agent.WithInputGuard
	UserMessage      = agent.UserMessage
	SystemMessage    = agent.SystemMessage
	NewSession       = agent.NewSession
	SessWithID       = agent.SessWithID
	NewRequestID     = agent.NewRequestID
	WithRequestID    = agent.WithRequestID
	RequestIDFromCtx = agent.RequestIDFromCtx
)
