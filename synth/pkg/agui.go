// Stability: Experimental — v8.0 新增标准 AG-UI SSE 流式前端协议适配层。
package synth

import (
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent"
)

// AGUIEventType 标识标准 AG-UI 协议事件类型。
type AGUIEventType = agent.AGUIEventType

const (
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

// AGUIEvent 表示一条标准 AG-UI SSE 事件帧。
type AGUIEvent = agent.AGUIEvent

// AGUIMessageToolCall 表示 AG-UI 请求消息中的工具调用记录。
type AGUIMessageToolCall = agent.AGUIMessageToolCall

// AGUIMessage 表示 AG-UI 请求体中的对话消息。
type AGUIMessage = agent.AGUIMessage

// AGUITool 表示 AG-UI 请求体中声明的前端工具定义。
type AGUITool = agent.AGUITool

// AGUIRequest 表示发往 AG-UI 端点的标准 JSON 请求体。
type AGUIRequest = agent.AGUIRequest

// AGUIStateStore 管理按 threadID 隔离的 AG-UI 会话共享状态。
type AGUIStateStore = agent.AGUIStateStore

// MemoryAGUIStateStore 基于内存的线程安全 AGUIStateStore 实现。
type MemoryAGUIStateStore = agent.MemoryAGUIStateStore

// AGUIOption 配置 AGUIHandler 的行为选项（CORS、AgentFactory、StateStore 等）。
type AGUIOption = agent.AGUIOption

var (
	// WithAGUICORS 配置允许跨域访问 AG-UI 端点的 Origin 列表。
	WithAGUICORS = agent.WithAGUICORS
	// WithAGUIAgentFactory 为每个并发请求构造隔离的 Agent 实例。
	WithAGUIAgentFactory = agent.WithAGUIAgentFactory
	// WithAGUIStateStore 注入自定义 AGUIStateStore，用于持久化线程状态。
	WithAGUIStateStore = agent.WithAGUIStateStore
	// NewMemoryAGUIStateStore 创建默认的内存 AGUIStateStore。
	NewMemoryAGUIStateStore = agent.NewMemoryAGUIStateStore
)

// AGUIHandler 将任意 Agent（如 NewAgent 返回的 *CapabilityAgent 或 *ReActAgent）
// 暴露为标准 AG-UI SSE HTTP 处理器。
type AGUIHandler = agent.AGUIHandler

// NewAGUIHandler 创建标准 AG-UI SSE HTTP 处理器。
func NewAGUIHandler(a Agent, opts ...AGUIOption) *AGUIHandler {
	return agent.NewAGUIHandler(a, opts...)
}
