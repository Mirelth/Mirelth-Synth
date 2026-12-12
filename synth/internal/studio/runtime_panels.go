// runtime_panels.go — Phase2 只读运行时面板（ReAct Turn 时间线 / Tool 调用 /
// WASM 验签状态 / Token·成本 / Checkpoint 回放）
//
// 设计原则：
//   - 数据只来自既有真实来源（事件总线、工具生命周期注册表、成本追踪器、
//     checkpoint store），经 Service 接口注入；未注入时端点返回空态并标注
//     「数据源未接入」，不提供任何演示/伪造数据；
//   - 全部端点只读（仅 GET），不提供写入、恢复或重跑操作；
//   - 响应沿用既有 JSON 契约（writeJSON + X-Data-Source 头），前端零外链。
package studio

import (
	"context"
	"net/http"
	"time"
)

// 面板数据来源标识（同时写入 X-Data-Source 响应头与 JSON source 字段）。
const (
	DataSourceEvents          = "events"
	DataSourceLifecycle       = "lifecycle"
	DataSourceCostTracker     = "cost-tracker"
	DataSourceCheckpointStore = "checkpoint-store"
	// DataSourceUnavailable 数据源未接入：面板渲染空态并提示。
	DataSourceUnavailable = "unavailable"

	noteDataSourceUnavailable = "数据源未接入"
)

// ===== ReAct Turn 时间线 =====

// TurnEvent 时间线条目。
//
// 耗时口径（不做推断，只取可对账的时间差）：
//   - turn.end：turn.start → turn.end；
//   - tool.result / agent.error：tool.call → 结果/失败事件（同 run、同 tool、先入先出）。
//
// 其余条目 DurationMs 为 0（面板显示「—」）。
type TurnEvent struct {
	Turn       int    `json:"turn"`
	Kind       string `json:"kind"` // turn.start | llm.call | tool.call | tool.result | turn.end | 其他事件类型
	Tool       string `json:"tool,omitempty"`
	Detail     string `json:"detail,omitempty"`
	Status     string `json:"status,omitempty"` // ok | running | error | ""
	At         string `json:"at,omitempty"`     // RFC3339
	DurationMs int64  `json:"durationMs"`
}

// TurnRun 按 run 聚合的 turn 序列（run = agent + request_id；
// 事件未携带 request_id 时退化为 agent，见 groupByRun）。
type TurnRun struct {
	RunID     string      `json:"runId"`
	Agent     string      `json:"agent"`
	RequestID string      `json:"requestId,omitempty"`
	StartedAt string      `json:"startedAt,omitempty"`
	UpdatedAt string      `json:"updatedAt,omitempty"`
	Turns     int         `json:"turns"`
	Events    []TurnEvent `json:"events"`
}

// TurnTimeline 时间线面板响应。
type TurnTimeline struct {
	Source string    `json:"source"`
	Note   string    `json:"note,omitempty"`
	Runs   []TurnRun `json:"runs"`
}

// ===== Tool 入参与耗时 =====

// ToolInvocation 单次工具调用（参数已脱敏截断）。
type ToolInvocation struct {
	RunID      string `json:"runId"`
	Turn       int    `json:"turn"`
	Tool       string `json:"tool"`
	Args       string `json:"args"`
	ArgsMasked bool   `json:"argsMasked"`
	DurationMs int64  `json:"durationMs"`
	Status     string `json:"status"` // ok | running | error
	At         string `json:"at,omitempty"`
}

// ToolInvocationList 工具面板响应。
type ToolInvocationList struct {
	Source string           `json:"source"`
	Note   string           `json:"note,omitempty"`
	Items  []ToolInvocation `json:"items"`
}

// ===== WASM 验签状态 =====

// WasmSignatureStatus 已验签工具的签名状态。
type WasmSignatureStatus struct {
	ToolID         string `json:"toolId"`
	ToolName       string `json:"toolName"`
	Stage          string `json:"stage"`
	Registered     bool   `json:"registered"`
	Algorithm      string `json:"algorithm"` // 由公钥材料解析；无法解析时为空
	KeyFormat      string `json:"keyFormat"` // pem | base64-raw | unparsed
	KeyFingerprint string `json:"keyFingerprint"`
	ArtifactSHA    string `json:"artifactSha,omitempty"`
	RegisteredAt   string `json:"registeredAt,omitempty"`
}

// WasmSignatureList 验签面板响应。
type WasmSignatureList struct {
	Source string                `json:"source"`
	Note   string                `json:"note,omitempty"`
	Items  []WasmSignatureStatus `json:"items"`
}

// ===== Token / 成本 =====

// TokenCostEntry 单模型聚合。
type TokenCostEntry struct {
	Model   string  `json:"model"`
	Calls   int     `json:"calls"`
	Tokens  int64   `json:"tokens"`
	CostUSD float64 `json:"costUsd"`
}

// TokenCostCall 最近一次调用的成本记录（脱敏：不含 prompt 内容）。
type TokenCostCall struct {
	Model            string  `json:"model"`
	Agent            string  `json:"agent,omitempty"`
	SessionID        string  `json:"sessionId,omitempty"`
	PromptTokens     int     `json:"promptTokens"`
	CompletionTokens int     `json:"completionTokens"`
	TotalTokens      int     `json:"totalTokens"`
	CostUSD          float64 `json:"costUsd"`
	At               string  `json:"at,omitempty"`
}

// TokenCostReport Token/成本面板响应。
type TokenCostReport struct {
	Source           string           `json:"source"`
	Note             string           `json:"note,omitempty"`
	TotalCostUSD     float64          `json:"totalCostUsd"`
	TotalTokens      int64            `json:"totalTokens"`
	PromptTokens     int64            `json:"promptTokens"`
	CompletionTokens int64            `json:"completionTokens"`
	Calls            int              `json:"calls"`
	Models           []TokenCostEntry `json:"models"`
	Recent           []TokenCostCall  `json:"recent"`
}

// ===== Checkpoint 回放（只读） =====

// CheckpointSummary checkpoint 列表条目。
type CheckpointSummary struct {
	AgentID    string `json:"agentId"`
	SessionID  string `json:"sessionId"`
	Status     string `json:"status"`
	TurnCount  int    `json:"turnCount"`
	TotalTools int    `json:"totalTools"`
	SavedAt    string `json:"savedAt,omitempty"`
}

// CheckpointList checkpoint 列表响应（按 session/run 过滤）。
type CheckpointList struct {
	Source  string              `json:"source"`
	Note    string              `json:"note,omitempty"`
	Session string              `json:"session"`
	Items   []CheckpointSummary `json:"items"`
}

// CheckpointStep 只读回放步骤（消息或工具调用；参数脱敏截断）。
type CheckpointStep struct {
	Role       string `json:"role"` // user | assistant | tool | tool_call | system
	Content    string `json:"content,omitempty"`
	Tool       string `json:"tool,omitempty"`
	Args       string `json:"args,omitempty"`
	ArgsMasked bool   `json:"argsMasked,omitempty"`
}

// CheckpointDetail checkpoint 只读快照。
type CheckpointDetail struct {
	Source        string           `json:"source"`
	AgentID       string           `json:"agentId"`
	SessionID     string           `json:"sessionId"`
	Status        string           `json:"status"`
	TurnCount     int              `json:"turnCount"`
	SavedAt       string           `json:"savedAt,omitempty"`
	Duration      string           `json:"duration,omitempty"`
	LLMLatency    string           `json:"llmLatency,omitempty"`
	ToolLatency   string           `json:"toolLatency,omitempty"`
	PlanCompleted []string         `json:"planCompleted,omitempty"`
	Steps         []CheckpointStep `json:"steps"`
}

// ===== 服务接口（数据源注入） =====

// TurnTimelineService ReAct turn 时间线数据源。
type TurnTimelineService interface {
	Timeline(ctx context.Context, runID string) (TurnTimeline, error)
}

// ToolTraceService 工具调用数据源。
type ToolTraceService interface {
	Invocations(ctx context.Context, runID string) ([]ToolInvocation, error)
}

// SignatureService WASM 工具验签状态数据源。
type SignatureService interface {
	Signatures(ctx context.Context) ([]WasmSignatureStatus, error)
}

// TokenCostService Token/成本数据源。
type TokenCostService interface {
	Report(ctx context.Context) (*TokenCostReport, error)
}

// CheckpointService checkpoint 只读回放数据源。
type CheckpointService interface {
	// List 按 session/run 列出 checkpoint 摘要；空 session 返回空列表。
	List(ctx context.Context, sessionID string) ([]CheckpointSummary, error)
	// Get 读取单个 checkpoint 只读快照；不存在返回 (nil, nil)。
	Get(ctx context.Context, agentID string) (*CheckpointDetail, error)
}

// ===== 注入选项 =====

// WithTurnTimeline 注入 ReAct 时间线数据源（未注入时端点返回「数据源未接入」）。
func WithTurnTimeline(s TurnTimelineService) Option {
	return func(h *StudioHandler) { h.runtime.turns = s }
}

// WithToolTrace 注入工具调用数据源。
func WithToolTrace(s ToolTraceService) Option {
	return func(h *StudioHandler) { h.runtime.tools = s }
}

// WithWasmSignatures 注入 WASM 验签状态数据源（通常为生命周期注册表适配器）。
func WithWasmSignatures(s SignatureService) Option {
	return func(h *StudioHandler) { h.runtime.signatures = s }
}

// WithTokenCost 注入 Token/成本数据源（通常为 agent 成本追踪器适配器）。
func WithTokenCost(s TokenCostService) Option {
	return func(h *StudioHandler) { h.runtime.tokens = s }
}

// WithCheckpoints 注入 checkpoint 只读回放数据源。
func WithCheckpoints(s CheckpointService) Option {
	return func(h *StudioHandler) { h.runtime.checkpoints = s }
}

// ===== 端点实现 =====

// registerRuntimeRoutes 注册只读运行时面板端点（全部仅 GET）。
func (h *StudioHandler) registerRuntimeRoutes() {
	h.mux.HandleFunc("GET /api/v1/runtime/turns", h.runtimeTurnTimeline)
	h.mux.HandleFunc("GET /api/v1/runtime/tools", h.runtimeToolInvocations)
	h.mux.HandleFunc("GET /api/v1/runtime/tokens", h.runtimeTokenCost)
	h.mux.HandleFunc("GET /api/v1/wasm/signatures", h.wasmSignatures)
	h.mux.HandleFunc("GET /api/v1/checkpoints", h.checkpointList)
	h.mux.HandleFunc("GET /api/v1/checkpoints/{id}", h.checkpointDetail)
}

// writePanelJSON 写入面板响应：source 同步进 X-Data-Source 头与响应体。
func writePanelJSON(w http.ResponseWriter, source string, v any) {
	if source == "" {
		source = DataSourceUnavailable
	}
	w.Header().Set("X-Data-Source", source)
	writeJSON(w, http.StatusOK, v)
}

func (h *StudioHandler) runtimeTurnTimeline(w http.ResponseWriter, r *http.Request) {
	if h.runtime.turns == nil {
		writePanelJSON(w, DataSourceUnavailable, TurnTimeline{
			Source: DataSourceUnavailable, Note: noteDataSourceUnavailable, Runs: []TurnRun{},
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	timeline, err := h.runtime.turns.Timeline(ctx, r.URL.Query().Get("run"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if timeline.Source == "" {
		timeline.Source = DataSourceEvents
	}
	if timeline.Runs == nil {
		timeline.Runs = []TurnRun{}
	}
	for i := range timeline.Runs {
		if timeline.Runs[i].Events == nil {
			timeline.Runs[i].Events = []TurnEvent{}
		}
	}
	writePanelJSON(w, timeline.Source, timeline)
}

func (h *StudioHandler) runtimeToolInvocations(w http.ResponseWriter, r *http.Request) {
	if h.runtime.tools == nil {
		writePanelJSON(w, DataSourceUnavailable, ToolInvocationList{
			Source: DataSourceUnavailable, Note: noteDataSourceUnavailable, Items: []ToolInvocation{},
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, err := h.runtime.tools.Invocations(ctx, r.URL.Query().Get("run"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if items == nil {
		items = []ToolInvocation{}
	}
	writePanelJSON(w, DataSourceEvents, ToolInvocationList{Source: DataSourceEvents, Items: items})
}

func (h *StudioHandler) runtimeTokenCost(w http.ResponseWriter, r *http.Request) {
	if h.runtime.tokens == nil {
		writePanelJSON(w, DataSourceUnavailable, TokenCostReport{
			Source: DataSourceUnavailable, Note: noteDataSourceUnavailable,
			Models: []TokenCostEntry{}, Recent: []TokenCostCall{},
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	report, err := h.runtime.tokens.Report(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if report == nil {
		report = &TokenCostReport{}
	}
	if report.Source == "" {
		report.Source = DataSourceCostTracker
	}
	if report.Models == nil {
		report.Models = []TokenCostEntry{}
	}
	if report.Recent == nil {
		report.Recent = []TokenCostCall{}
	}
	writePanelJSON(w, report.Source, report)
}

func (h *StudioHandler) wasmSignatures(w http.ResponseWriter, r *http.Request) {
	if h.runtime.signatures == nil {
		writePanelJSON(w, DataSourceUnavailable, WasmSignatureList{
			Source: DataSourceUnavailable, Note: noteDataSourceUnavailable, Items: []WasmSignatureStatus{},
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, err := h.runtime.signatures.Signatures(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if items == nil {
		items = []WasmSignatureStatus{}
	}
	writePanelJSON(w, DataSourceLifecycle, WasmSignatureList{Source: DataSourceLifecycle, Items: items})
}

func (h *StudioHandler) checkpointList(w http.ResponseWriter, r *http.Request) {
	session := r.URL.Query().Get("session")
	if h.runtime.checkpoints == nil {
		writePanelJSON(w, DataSourceUnavailable, CheckpointList{
			Source: DataSourceUnavailable, Note: noteDataSourceUnavailable, Session: session,
			Items: []CheckpointSummary{},
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, err := h.runtime.checkpoints.List(ctx, session)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if items == nil {
		items = []CheckpointSummary{}
	}
	writePanelJSON(w, DataSourceCheckpointStore, CheckpointList{
		Source: DataSourceCheckpointStore, Session: session, Items: items,
	})
}

func (h *StudioHandler) checkpointDetail(w http.ResponseWriter, r *http.Request) {
	if h.runtime.checkpoints == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": noteDataSourceUnavailable})
		return
	}
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	detail, err := h.runtime.checkpoints.Get(ctx, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if detail == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "checkpoint 不存在: " + id})
		return
	}
	if detail.Source == "" {
		detail.Source = DataSourceCheckpointStore
	}
	if detail.Steps == nil {
		detail.Steps = []CheckpointStep{}
	}
	writePanelJSON(w, detail.Source, detail)
}
