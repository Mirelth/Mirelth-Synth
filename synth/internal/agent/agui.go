package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/llm"
)

// AG-UI（Agent-User Interaction Protocol）标准事件类型常量。
// 参考开放 AG-UI 协议规范，使任意兼容 AG-UI 的前端框架可直接对接 Synth Agent SSE 流。
type AGUIEventType string

const (
	AGUIEventRunStarted         AGUIEventType = "RUN_STARTED"
	AGUIEventRunFinished        AGUIEventType = "RUN_FINISHED"
	AGUIEventRunError           AGUIEventType = "RUN_ERROR"
	AGUIEventStepStarted        AGUIEventType = "STEP_STARTED"
	AGUIEventStepFinished       AGUIEventType = "STEP_FINISHED"
	AGUIEventTextMessageStart   AGUIEventType = "TEXT_MESSAGE_START"
	AGUIEventTextMessageContent AGUIEventType = "TEXT_MESSAGE_CONTENT"
	AGUIEventTextMessageEnd     AGUIEventType = "TEXT_MESSAGE_END"
	AGUIEventThinkingStart      AGUIEventType = "THINKING_START"
	AGUIEventThinkingContent    AGUIEventType = "THINKING_TEXT_MESSAGE_CONTENT"
	AGUIEventThinkingEnd        AGUIEventType = "THINKING_END"
	AGUIEventToolCallStart      AGUIEventType = "TOOL_CALL_START"
	AGUIEventToolCallArgs       AGUIEventType = "TOOL_CALL_ARGS"
	AGUIEventToolCallEnd        AGUIEventType = "TOOL_CALL_END"
	AGUIEventToolCallResult     AGUIEventType = "TOOL_CALL_RESULT"
	AGUIEventStateSnapshot      AGUIEventType = "STATE_SNAPSHOT"
	AGUIEventStateDelta         AGUIEventType = "STATE_DELTA"
	// AGUIEventStateGraphInterrupt 是 StateGraph 节点中断的审批请求帧（v8.x
	// 持久化 HITL）。前端收到后渲染审批卡片，并以 Resume(checkpointID,
	// decision) 回传决定；checkpointID 见事件帧 messageId / result.checkpointId。
	AGUIEventStateGraphInterrupt AGUIEventType = "STATE_GRAPH_INTERRUPT"
)

// AGUIEvent 表示一条标准 AG-UI SSE 协议事件帧。
type AGUIEvent struct {
	Type         AGUIEventType  `json:"type"`
	Timestamp    int64          `json:"timestamp"`
	ThreadID     string         `json:"threadId,omitempty"`
	RunID        string         `json:"runId,omitempty"`
	StepName     string         `json:"stepName,omitempty"`
	MessageID    string         `json:"messageId,omitempty"`
	Role         string         `json:"role,omitempty"`
	Delta        string         `json:"delta,omitempty"`
	ToolCallID   string         `json:"toolCallId,omitempty"`
	ToolCallName string         `json:"toolCallName,omitempty"`
	Content      string         `json:"content,omitempty"`
	Message      string         `json:"message,omitempty"`
	Result       any            `json:"result,omitempty"`
	Snapshot     map[string]any `json:"snapshot,omitempty"`
}

// AGUIMessageToolCall 表示 AG-UI 历史消息中助手发起的工具调用记录。
type AGUIMessageToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// AGUIMessage 表示 AG-UI 请求体中的单条对话消息（支持多轮历史与工具结果回传）。
type AGUIMessage struct {
	ID         string                `json:"id,omitempty"`
	Role       string                `json:"role"`
	Content    string                `json:"content"`
	Name       string                `json:"name,omitempty"`
	ToolCallID string                `json:"toolCallId,omitempty"`
	ToolCalls  []AGUIMessageToolCall `json:"toolCalls,omitempty"`
}

// AGUITool 表示 AG-UI 前端声明的工具定义。
type AGUITool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// AGUIRequest 表示前端发往 AG-UI 端点的标准 POST JSON 请求。
type AGUIRequest struct {
	ThreadID       string         `json:"threadId,omitempty"`
	RunID          string         `json:"runId,omitempty"`
	Messages       []AGUIMessage  `json:"messages"`
	Tools          []AGUITool     `json:"tools,omitempty"`
	State          map[string]any `json:"state,omitempty"`
	ForwardedProps map[string]any `json:"forwardedProps,omitempty"`
}

// AGUIStateStore 按 ThreadID 隔离保存共享前端状态。
type AGUIStateStore interface {
	Get(threadID string) (map[string]any, bool)
	Set(threadID string, state map[string]any)
}

// MemoryAGUIStateStore 默认的并发安全内存 AG-UI 状态存储。
type MemoryAGUIStateStore struct {
	mu     sync.RWMutex
	states map[string]map[string]any
}

// NewMemoryAGUIStateStore 创建内存 AG-UI 状态存储。
func NewMemoryAGUIStateStore() *MemoryAGUIStateStore {
	return &MemoryAGUIStateStore{states: make(map[string]map[string]any)}
}

func (s *MemoryAGUIStateStore) Get(threadID string) (map[string]any, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st, ok := s.states[threadID]
	if !ok {
		return nil, false
	}
	return cloneStateMap(st), true
}

func (s *MemoryAGUIStateStore) Set(threadID string, state map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states[threadID] = cloneStateMap(state)
}

func cloneStateMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// AGUIOption 配置 AGUIHandler 的可选行为。
type AGUIOption func(*AGUIHandler)

// WithAGUICORS 配置允许的 CORS Origin 列表（例如 "https://app.example.com" 或 "*"）。
func WithAGUICORS(origins ...string) AGUIOption {
	return func(h *AGUIHandler) {
		for _, o := range origins {
			o = strings.TrimSpace(o)
			if o != "" {
				h.allowedOrigins = append(h.allowedOrigins, o)
			}
		}
	}
}

// WithAGUIAgentFactory 为每个 ThreadID 动态提供或构造独立 Agent 实例。
func WithAGUIAgentFactory(fn func(threadID string) Agent) AGUIOption {
	return func(h *AGUIHandler) {
		h.agentFactory = fn
	}
}

// WithAGUIStateStore 注入自定义 AG-UI 线程状态存储。
func WithAGUIStateStore(store AGUIStateStore) AGUIOption {
	return func(h *AGUIHandler) {
		if store != nil {
			h.stateStore = store
		}
	}
}

const aguiMaxRequestBodyBytes = 1 << 20 // 1MB 上限防 OOM

type sessionCloner interface {
	cloneForAGUI(sessionID string) Agent
}

// AGUIHandler 将任意实现 Agent 接口的智能体（如 *ReActAgent、*CapabilityAgent）
// 暴露为并发安全的标准 AG-UI SSE HTTP 端点（纯标准库实现）。
// 若传入的 Agent 支持并发会话克隆，每个请求会自动在独立运行态上执行，无全局锁串行阻塞。
type AGUIHandler struct {
	agent          Agent
	agentFactory   func(threadID string) Agent
	stateStore     AGUIStateStore
	allowedOrigins []string
	seqSeed        atomic.Int64
}

// NewAGUIHandler 创建 AG-UI SSE HTTP 处理器。
func NewAGUIHandler(a Agent, opts ...AGUIOption) *AGUIHandler {
	h := &AGUIHandler{
		agent:      a,
		stateStore: NewMemoryAGUIStateStore(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(h)
		}
	}
	return h
}

func (h *AGUIHandler) nextID(prefix string) string {
	n := h.seqSeed.Add(1)
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), n)
}

func (h *AGUIHandler) applyCORS(w http.ResponseWriter, r *http.Request) {
	if len(h.allowedOrigins) == 0 {
		return
	}
	origin := r.Header.Get("Origin")
	allow := ""
	for _, o := range h.allowedOrigins {
		if o == "*" {
			allow = "*"
			break
		}
		if origin != "" && o == origin {
			allow = origin
			break
		}
	}
	if allow == "" {
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", allow)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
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

func convertAGUIMessages(reqMsgs []AGUIMessage) ([]Message, bool) {
	out := make([]Message, 0, len(reqMsgs))
	hasUser := false
	for _, m := range reqMsgs {
		role := Role(strings.ToLower(strings.TrimSpace(m.Role)))
		switch role {
		case RoleSystem, RoleUser, RoleAssistant, RoleTool:
		default:
			role = RoleUser
		}
		if role == RoleUser && strings.TrimSpace(m.Content) != "" {
			hasUser = true
		}
		msg := Message{
			Role:    role,
			Content: m.Content,
		}
		if role == RoleAssistant && len(m.ToolCalls) > 0 {
			msg.ToolCalls = make([]ToolCall, len(m.ToolCalls))
			for i, tc := range m.ToolCalls {
				msg.ToolCalls[i] = ToolCall{
					ID:   tc.ID,
					Name: tc.Function.Name,
					Args: tc.Function.Arguments,
				}
			}
		}
		if role == RoleTool && m.ToolCallID != "" {
			msg.Metadata = Metadata{
				Extra: map[string]string{"tool_call_id": m.ToolCallID},
			}
		}
		out = append(out, msg)
	}
	return out, hasUser
}

// ServeHTTP 实现 http.Handler，接受 AG-UI JSON 请求并流式返回 SSE 事件。
func (h *AGUIHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.applyCORS(w, r)
	if r.Method == http.MethodOptions && len(h.allowedOrigins) > 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.agent == nil && h.agentFactory == nil {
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

	messages, hasUser := convertAGUIMessages(req.Messages)
	if !hasUser {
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

	// 按 ThreadID 合并并保存 State 快照
	var mergedState map[string]any
	if h.stateStore != nil {
		prev, _ := h.stateStore.Get(threadID)
		if prev != nil || len(req.State) > 0 {
			mergedState = cloneStateMap(prev)
			if mergedState == nil {
				mergedState = make(map[string]any, len(req.State))
			}
			for k, v := range req.State {
				mergedState[k] = v
			}
			h.stateStore.Set(threadID, mergedState)
		}
	}

	// 为本请求解析独立并发安全的 Agent 运行态
	var execAgent Agent
	if h.agentFactory != nil {
		execAgent = h.agentFactory(threadID)
	} else if cloner, ok := h.agent.(sessionCloner); ok {
		execAgent = cloner.cloneForAGUI(threadID)
	} else {
		execAgent = h.agent
	}
	if execAgent == nil {
		http.Error(w, "agent not configured", http.StatusInternalServerError)
		return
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
	if mergedState != nil {
		writeAGUISSEEvent(w, flusher, AGUIEvent{
			Type:     AGUIEventStateSnapshot,
			ThreadID: threadID,
			RunID:    runID,
			Snapshot: mergedState,
		})
	}

	msgID := ""
	emittedText := false
	thinkingOpen := false
	deltaToolIDs := make(map[int]string)
	emittedToolStart := make(map[string]bool)
	var openDeltaOrder []string
	openDeltaTools := make(map[string]bool)

	closeTextIfOpen := func() {
		if msgID != "" {
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type:      AGUIEventTextMessageEnd,
				MessageID: msgID,
			})
			msgID = ""
		}
	}
	closeThinkingIfOpen := func() {
		if thinkingOpen {
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type: AGUIEventThinkingEnd,
			})
			thinkingOpen = false
		}
	}
	closeOpenDeltaTools := func() {
		for _, id := range openDeltaOrder {
			if openDeltaTools[id] {
				writeAGUISSEEvent(w, flusher, AGUIEvent{
					Type:       AGUIEventToolCallEnd,
					ToolCallID: id,
				})
				delete(openDeltaTools, id)
			}
		}
		openDeltaOrder = openDeltaOrder[:0]
	}

	for ev, iterErr := range agentEventsSeqMessages(r.Context(), execAgent, messages) {
		if iterErr != nil {
			closeOpenDeltaTools()
			closeThinkingIfOpen()
			closeTextIfOpen()
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type:    AGUIEventRunError,
				RunID:   runID,
				Message: iterErr.Error(),
			})
			return
		}

		switch ev.Type {
		case StreamEventThinking:
			if ev.Content == "" {
				continue
			}
			closeTextIfOpen()
			if !thinkingOpen {
				writeAGUISSEEvent(w, flusher, AGUIEvent{
					Type: AGUIEventThinkingStart,
				})
				thinkingOpen = true
			}
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type:  AGUIEventThinkingContent,
				Delta: ev.Content,
			})

		case StreamEventToken:
			if ev.Content == "" {
				continue
			}
			closeThinkingIfOpen()
			closeOpenDeltaTools()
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

		case StreamEventToolCallDelta:
			closeThinkingIfOpen()
			closeTextIfOpen()
			var d llm.ToolCallDelta
			switch v := ev.Data.(type) {
			case llm.ToolCallDelta:
				d = v
			case *llm.ToolCallDelta:
				if v != nil {
					d = *v
				}
			}
			callID := d.ID
			if callID != "" {
				deltaToolIDs[d.Index] = callID
			} else {
				callID = deltaToolIDs[d.Index]
				if callID == "" {
					callID = fmt.Sprintf("tc-%s-%d", runID, d.Index)
					deltaToolIDs[d.Index] = callID
				}
			}
			if !emittedToolStart[callID] {
				emittedToolStart[callID] = true
				openDeltaTools[callID] = true
				openDeltaOrder = append(openDeltaOrder, callID)
				writeAGUISSEEvent(w, flusher, AGUIEvent{
					Type:         AGUIEventToolCallStart,
					ToolCallID:   callID,
					ToolCallName: d.Name,
				})
			}
			if d.ArgumentsDelta != "" {
				writeAGUISSEEvent(w, flusher, AGUIEvent{
					Type:       AGUIEventToolCallArgs,
					ToolCallID: callID,
					Delta:      d.ArgumentsDelta,
				})
			}

		case StreamEventToolCall:
			closeThinkingIfOpen()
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
			if emittedToolStart[callID] {
				if openDeltaTools[callID] {
					writeAGUISSEEvent(w, flusher, AGUIEvent{
						Type:       AGUIEventToolCallEnd,
						ToolCallID: callID,
					})
					delete(openDeltaTools, callID)
				}
				continue
			}
			emittedToolStart[callID] = true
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
			closeOpenDeltaTools()
			closeThinkingIfOpen()
			callID := h.nextID("tc")
			switch data := ev.Data.(type) {
			case *ToolResult:
				if data != nil && data.ToolCallID != "" {
					callID = data.ToolCallID
				}
			case ToolResult:
				if data.ToolCallID != "" {
					callID = data.ToolCallID
				}
			case map[string]any:
				if id, ok := data["tool_call_id"].(string); ok && id != "" {
					callID = id
				}
			}
			writeAGUISSEEvent(w, flusher, AGUIEvent{
				Type:       AGUIEventToolCallResult,
				ToolCallID: callID,
				Content:    ev.Content,
			})

		case StreamEventComplete:
			closeOpenDeltaTools()
			closeThinkingIfOpen()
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

	closeOpenDeltaTools()
	closeThinkingIfOpen()
	closeTextIfOpen()
	writeAGUISSEEvent(w, flusher, AGUIEvent{
		Type:     AGUIEventRunFinished,
		ThreadID: threadID,
		RunID:    runID,
	})
}
