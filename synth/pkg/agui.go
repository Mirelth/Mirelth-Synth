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
	AGUIEventTextMessageStart   = agent.AGUIEventTextMessageStart
	AGUIEventTextMessageContent = agent.AGUIEventTextMessageContent
	AGUIEventTextMessageEnd     = agent.AGUIEventTextMessageEnd
	AGUIEventToolCallStart      = agent.AGUIEventToolCallStart
	AGUIEventToolCallArgs       = agent.AGUIEventToolCallArgs
	AGUIEventToolCallEnd        = agent.AGUIEventToolCallEnd
	AGUIEventToolCallResult     = agent.AGUIEventToolCallResult
)

// AGUIEvent 表示一条标准 AG-UI SSE 事件帧。
type AGUIEvent = agent.AGUIEvent

// AGUIMessage 表示 AG-UI 请求体中的对话消息。
type AGUIMessage = agent.AGUIMessage

// AGUIRequest 表示发往 AG-UI 端点的标准 JSON 请求体。
type AGUIRequest = agent.AGUIRequest

// AGUIHandler 将任意 Agent（如 NewAgent 返回的 *CapabilityAgent 或 *ReActAgent）
// 暴露为标准 AG-UI SSE HTTP 处理器。
type AGUIHandler = agent.AGUIHandler

// NewAGUIHandler 创建标准 AG-UI SSE HTTP 处理器。
func NewAGUIHandler(a Agent) *AGUIHandler {
	return agent.NewAGUIHandler(a)
}
