package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// AG-UI（Agent-User Interaction Protocol）标准事件类型常量。
// 参考开放 AG-UI 协议规范，使任意兼容 AG-UI 的前端框架可直接对接 Synth Agent SSE 流。
type AGUIEventType string

const (
	AGUIEventRunStarted         AGUIEventType = "RUN_STARTED"
	AGUIEventRunFinished        AGUIEventType = "RUN_FINISHED"
	AGUIEventRunError           AGUIEventType = "RUN_ERROR"
	AGUIEventTextMessageStart   AGUIEventType = "TEXT_MESSAGE_START"
	AGUIEventTextMessageContent AGUIEventType = "TEXT_MESSAGE_CONTENT"
	AGUIEventTextMessageEnd     AGUIEventType = "TEXT_MESSAGE_END"
	AGUIEventToolCallStart      AGUIEventType = "TOOL_CALL_START"
	AGUIEventToolCallArgs       AGUIEventType = "TOOL_CALL_ARGS"
	AGUIEventToolCallEnd        AGUIEventType = "TOOL_CALL_END"
	AGUIEventToolCallResult     AGUIEventType = "TOOL_CALL_RESULT"
)

// AGUIEvent 表示一条标准 AG-UI SSE 协议事件帧。
type AGUIEvent struct {
	Type         AGUIEventType `json:"type"`
	Timestamp    int64         `json:"timestamp"`
	ThreadID     string        `json:"threadId,omitempty"`
	RunID        string        `json:"runId,omitempty"`
	MessageID    string        `json:"messageId,omitempty"`
	Role         string        `json:"role,omitempty"`
	Delta        string        `json:"delta,omitempty"`
	ToolCallID   string        `json:"toolCallId,omitempty"`
	ToolCallName string        `json:"toolCallName,omitempty"`
	Content      string        `json:"content,omitempty"`
	Message      string        `json:"message,omitempty"`
	Result       any           `json:"result,omitempty"`
}

// AGUIMessage 表示 AG-UI 请求体中的单条对话消息。
type AGUIMessage struct {
	ID      string `json:"id,omitempty"`
	Role    string `json:"role"`
	Content string `json:"content"`
}

// AGUIRequest 表示前端发往 AG-UI 端点的标准 POST JSON 请求。
type AGUIRequest struct {
	ThreadID string         `json:"threadId,omitempty"`
	RunID    string         `json:"runId,omitempty"`
	Messages []AGUIMessage  `json:"messages"`
	State    map[string]any `json:"state,omitempty"`
}

const aguiMaxRequestBodyBytes = 1 << 20 // 1MB 上限防 OOM

// AGUIHandler 将任意实现 Agent 接口的智能体（如 *ReActAgent、*CapabilityAgent）
// 暴露为标准 AG-UI SSE HTTP 端点（纯标准库实现）。
type AGUIHandler struct {
	agent   Agent
	seqSeed atomic.Int64
}

// NewAGUIHandler 创建 AG-UI SSE HTTP 处理器。
func NewAGUIHandler(a Agent) *AGUIHandler {
	return &AGUIHandler{agent: a}
}

func (h *AGUIHandler) nextID(prefix string) string {
	n := h.seqSeed.Add(1)
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), n)
}

func writeAGUISSEEvent(w http.ResponseWriter, flusher http.Flusher, ev AGUIEvent) {
	if ev.Timestamp == 0 {
		ev.Timestamp = time.Now().UnixMilli()
	}
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
	if flusher != nil {
		flusher.Flush()
	}
}

// ServeHTTP 实现 http.Handler，接受 AG-UI JSON 请求并流式返回 SSE 事件。
func (h *AGUIHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.agent == nil {
		http.Error(w, "agent not configured", http.StatusInternalServerError)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, aguiMaxRequestBodyBytes+1))
	if err != nil {
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}
	if len(body) > aguiMaxRequestBodyBytes {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}

	var req AGUIRequest
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "invalid JSON payload", http.StatusBadRequest)
		return
	}

	// 取最后一条 user 消息作为本轮输入
	userContent := ""
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if strings.EqualFold(req.Messages[i].Role, "user") && strings.TrimSpace(req.Messages[i].Content) != "" {
			userContent = req.Messages[i].Content
			break
		}
	}
	if userContent == "" {
		http.Error(w, "messages must contain at least one non-empty user message", http.StatusBadRequest)
		return
	}

	threadID := req.ThreadID
	if threadID == "" {
		threadID = h.nextID("thread")
	}
	runID := req.RunID
	if runID == "" {
		runID = h.nextID("run")
	}

	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	writeAGUISSEEvent(w, flusher, AGUIEvent{
		Type:     AGUIEventRunStarted,
		ThreadID: threadID,
		RunID:    runID,
	})

	msgID := ""
	emittedText := false
	closeTextIfOpen := func() {
		if msgID != "" {
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type:      AGUIEventTextMessageEnd,
				MessageID: msgID,
			})
			msgID = ""
		}
	}

	for ev, iterErr := range agentEventsSeq(r.Context(), h.agent, UserMessage(userContent)) {
		if iterErr != nil {
			closeTextIfOpen()
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type:    AGUIEventRunError,
				RunID:   runID,
				Message: iterErr.Error(),
			})
			return
		}

		switch ev.Type {
		case StreamEventToken:
			if ev.Content == "" {
				continue
			}
			if msgID == "" {
				msgID = h.nextID("msg")
				writeAGUISSEEvent(w, flusher, AGUIEvent{
					Type:      AGUIEventTextMessageStart,
					MessageID: msgID,
					Role:      "assistant",
				})
			}
			emittedText = true
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type:      AGUIEventTextMessageContent,
				MessageID: msgID,
				Delta:     ev.Content,
			})

		case StreamEventToolCall:
			closeTextIfOpen()
			callID := h.nextID("tc")
			toolName := ev.Content
			toolArgs := ""
			if tc, ok := ev.Data.(ToolCall); ok {
				if tc.ID != "" {
					callID = tc.ID
				}
				if tc.Name != "" {
					toolName = tc.Name
				}
				toolArgs = tc.Args
			} else if tcPtr, ok := ev.Data.(*ToolCall); ok && tcPtr != nil {
				if tcPtr.ID != "" {
					callID = tcPtr.ID
				}
				if tcPtr.Name != "" {
					toolName = tcPtr.Name
				}
				toolArgs = tcPtr.Args
			}
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type:         AGUIEventToolCallStart,
				ToolCallID:   callID,
				ToolCallName: toolName,
			})
			if toolArgs != "" {
				writeAGUISSEEvent(w, flusher, AGUIEvent{
					Type:       AGUIEventToolCallArgs,
					ToolCallID: callID,
					Delta:      toolArgs,
				})
			}
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type:       AGUIEventToolCallEnd,
				ToolCallID: callID,
			})

		case StreamEventToolResult:
			callID := h.nextID("tc")
			if m, ok := ev.Data.(map[string]any); ok {
				if id, ok := m["tool_call_id"].(string); ok && id != "" {
					callID = id
				}
			}
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type:       AGUIEventToolCallResult,
				ToolCallID: callID,
				Content:    ev.Content,
			})

		case StreamEventComplete:
			// 非流式 Mock/Provider 场景可能未逐 token 发出文本，仅在 Complete 携带最终内容
			if !emittedText && ev.Content != "" {
				if msgID == "" {
					msgID = h.nextID("msg")
					writeAGUISSEEvent(w, flusher, AGUIEvent{
						Type:      AGUIEventTextMessageStart,
						MessageID: msgID,
						Role:      "assistant",
					})
				}
				writeAGUISSEEvent(w, flusher, AGUIEvent{
					Type:      AGUIEventTextMessageContent,
					MessageID: msgID,
					Delta:     ev.Content,
				})
			}
			closeTextIfOpen()
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type:     AGUIEventRunFinished,
				ThreadID: threadID,
				RunID:    runID,
				Result:   ev.Content,
			})
			return
		}
	}

	closeTextIfOpen()
	writeAGUISSEEvent(w, flusher, AGUIEvent{
		Type:     AGUIEventRunFinished,
		ThreadID: threadID,
		RunID:    runID,
	})
}
