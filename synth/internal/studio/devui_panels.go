// devui_panels.go — Genkit 级零 Node 离线开发者面板后端 API
//
// 提供四个核心开发者视图的 /api/v1/* 端点与 Service 接口：
//   - Interactive Playground: POST /api/v1/playground/run（同步与 SSE 流式）
//   - StateGraph & HITL:    GET /api/v1/graph/topology, GET /api/v1/graph/interrupts, POST /api/v1/graph/resume
//   - WASM Security:        GET /api/v1/wasm/plugins（含 Ed25519 验签状态与 INV-0 摘要）
//   - Eval Regression:      GET /api/v1/eval/runs（兼容 pkg/eval.Report 格式、评分器拆解与基线回归）
package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/eval"
)

// ===== 1. Interactive Playground 契约类型 =====

// PlaygroundRunRequest POST /api/v1/playground/run 请求体。
type PlaygroundRunRequest struct {
	Prompt       string  `json:"prompt"`
	SystemPrompt string  `json:"systemPrompt,omitempty"`
	Model        string  `json:"model,omitempty"`
	Temperature  float64 `json:"temperature,omitempty"`
	MaxTurns     int     `json:"maxTurns,omitempty"`
	Stream       bool    `json:"stream,omitempty"`
}

// PlaygroundToolCall 单次工具调用轨迹与耗时。
type PlaygroundToolCall struct {
	Name       string `json:"name"`
	Args       string `json:"args"`
	Result     string `json:"result,omitempty"`
	DurationMs int64  `json:"durationMs"`
	Status     string `json:"status"` // ok | error
}

// PlaygroundTurn 单轮 ReAct 执行记录。
type PlaygroundTurn struct {
	Turn       int                  `json:"turn"`
	Role       string               `json:"role"` // assistant | tool
	Content    string               `json:"content,omitempty"`
	ToolCalls  []PlaygroundToolCall `json:"toolCalls,omitempty"`
	Tokens     int                  `json:"tokens"`
	DurationMs int64                `json:"durationMs"`
}

// PlaygroundRunResponse Playground 运行结果。
type PlaygroundRunResponse struct {
	RunID            string           `json:"runId"`
	Model            string           `json:"model"`
	Output           string           `json:"output"`
	Turns            []PlaygroundTurn `json:"turns"`
	PromptTokens     int              `json:"promptTokens"`
	CompletionTokens int              `json:"completionTokens"`
	TotalTokens      int              `json:"totalTokens"`
	TotalDurationMs  int64            `json:"totalDurationMs"`
	Source           string           `json:"source"`
}

// PlaygroundService 交互式 Playground 执行服务。
type PlaygroundService interface {
	Run(ctx context.Context, req PlaygroundRunRequest) (*PlaygroundRunResponse, error)
}

// ===== 2. StateGraph & HITL 契约类型 =====

// GraphNode 状态图节点。
type GraphNode struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Kind   string `json:"kind"`   // start | agent | tool | hitl | end
	Status string `json:"status"` // idle | active | interrupted | completed
	X      int    `json:"x"`
	Y      int    `json:"y"`
}

// GraphEdge 状态图有向边。
type GraphEdge struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Label     string `json:"label,omitempty"`
	Condition string `json:"condition,omitempty"`
}

// CheckpointFork Checkpoint 分叉预览条目。
type CheckpointFork struct {
	CheckpointID string `json:"checkpointId"`
	ParentID     string `json:"parentId,omitempty"`
	NodeID       string `json:"nodeId"`
	BranchLabel  string `json:"branchLabel"`
	Turn         int    `json:"turn"`
	StatePreview string `json:"statePreview"`
	CreatedAt    string `json:"createdAt"`
}

// GraphTopology GET /api/v1/graph/topology 响应体。
type GraphTopology struct {
	GraphID string           `json:"graphId"`
	Name    string           `json:"name"`
	Nodes   []GraphNode      `json:"nodes"`
	Edges   []GraphEdge      `json:"edges"`
	Forks   []CheckpointFork `json:"forks,omitempty"`
	Source  string           `json:"source"`
}

// GraphInterrupt 待人工审批的 HITL 中断条目。
type GraphInterrupt struct {
	ID           string `json:"id"`
	ThreadID     string `json:"threadId"`
	CheckpointID string `json:"checkpointId"`
	NodeID       string `json:"nodeId"`
	Action       string `json:"action"`
	Reason       string `json:"reason"`
	Payload      string `json:"payload"`
	Status       string `json:"status"` // pending | approved | rejected
	CreatedAt    string `json:"createdAt"`
	ResolvedAt   string `json:"resolvedAt,omitempty"`
	Comment      string `json:"comment,omitempty"`
}

// GraphResumeRequest POST /api/v1/graph/resume 请求体。
type GraphResumeRequest struct {
	InterruptID string `json:"interruptId"`
	Decision    string `json:"decision"` // approve | reject
	Comment     string `json:"comment,omitempty"`
	ForkFromID  string `json:"forkFromId,omitempty"`
}

// ErrInterruptNotFound 中断不存在。
var ErrInterruptNotFound = errors.New("interrupt 不存在")

// ErrInterruptResolved 中断已处理，不可重复审批。
var ErrInterruptResolved = errors.New("interrupt 已处理")

// GraphService StateGraph 与 HITL 服务接口。
type GraphService interface {
	Topology(ctx context.Context) (*GraphTopology, error)
	Interrupts(ctx context.Context) ([]GraphInterrupt, error)
	Resume(ctx context.Context, req GraphResumeRequest) (*GraphInterrupt, error)
}

// ===== 3. WASM Security & Signature 契约类型 =====

// WasmPluginInfo 已注册 WASM 插件的安全与签名详情。
type WasmPluginInfo struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Version        string   `json:"version"`
	Stage          string   `json:"stage"`          // signed_registered | staged | rejected
	SignatureValid bool     `json:"signatureValid"` // Ed25519 验签是否通过
	Algorithm      string   `json:"algorithm"`      // Ed25519
	KeyFingerprint string   `json:"keyFingerprint"`
	ArtifactSHA256 string   `json:"artifactSha256"`
	SandboxRuntime string   `json:"sandboxRuntime"` // wazero
	Capabilities   []string `json:"capabilities"`
	RegisteredAt   string   `json:"registeredAt,omitempty"`
}

// INV0Summary code 层安全不变式（INV-0）状态摘要。
type INV0Summary struct {
	Enforced           bool   `json:"enforced"`
	HostCodeWrite      string `json:"hostCodeWrite"`      // zero (permanently denied)
	HostCodeLoad       string `json:"hostCodeLoad"`       // zero (permanently denied)
	SandboxRuntime     string `json:"sandboxRuntime"`     // wazero (CGO-free)
	SignatureRequired  bool   `json:"signatureRequired"`  // true
	AssertionsVerified string `json:"assertionsVerified"` // A1-A8
	PolicyRef          string `json:"policyRef"`
}

// WasmPluginsReport GET /api/v1/wasm/plugins 响应体。
type WasmPluginsReport struct {
	Source  string           `json:"source"`
	INV0    INV0Summary      `json:"inv0"`
	Plugins []WasmPluginInfo `json:"plugins"`
}

// WasmPluginService WASM 插件安全面板服务接口。
type WasmPluginService interface {
	Plugins(ctx context.Context) (*WasmPluginsReport, error)
}

// ===== 4. Eval Regression 契约类型 =====

// EvalGraderStat 单个评分器的统计拆解。
type EvalGraderStat struct {
	Grader   string  `json:"grader"`
	Total    int     `json:"total"`
	Passed   int     `json:"passed"`
	PassRate float64 `json:"pass_rate"`
	AvgScore float64 `json:"avg_score"`
}

// EvalRunSummary 单次评测运行摘要（字段与 pkg/eval.Report JSON 兼容）。
type EvalRunSummary struct {
	RunID            string                 `json:"runId"`
	CreatedAt        string                 `json:"createdAt"`
	SetName          string                 `json:"set_name"`
	Total            int                    `json:"total"`
	Passed           int                    `json:"passed"`
	Failed           int                    `json:"failed"`
	PassRate         float64                `json:"pass_rate"`
	AvgScore         float64                `json:"avg_score"`
	DurationMs       int64                  `json:"durationMs"`
	BaselinePassRate float64                `json:"baseline_pass_rate,omitempty"`
	Regression       *eval.RegressionReport `json:"regression,omitempty"`
	GraderBreakdown  []EvalGraderStat       `json:"grader_breakdown"`
	Cases            []eval.CaseReport      `json:"cases,omitempty"`
}

// EvalRunsResponse GET /api/v1/eval/runs 响应体。
type EvalRunsResponse struct {
	Source string           `json:"source"`
	Runs   []EvalRunSummary `json:"runs"`
}

// EvalService Eval 回归面板服务接口。
type EvalService interface {
	Runs(ctx context.Context) ([]EvalRunSummary, error)
}

// ===== StudioHandler 注入选项 =====

type devUIServices struct {
	playground     PlaygroundService
	playgroundReal bool
	graph          GraphService
	graphReal      bool
	wasmPlugins    WasmPluginService
	wasmReal       bool
	eval           EvalService
	evalReal       bool
}

func newDemoDevUIServices() devUIServices {
	return devUIServices{
		playground:  &demoPlayground{},
		graph:       newDemoGraph(),
		wasmPlugins: &demoWasmPlugins{},
		eval:        &demoEval{},
	}
}

// WithPlayground 注入真实 Playground 执行服务。
func WithPlayground(s PlaygroundService) Option {
	return func(h *StudioHandler) {
		if s != nil {
			h.devui.playground = s
			h.devui.playgroundReal = true
		}
	}
}

// WithGraph 注入真实 StateGraph & HITL 服务。
func WithGraph(s GraphService) Option {
	return func(h *StudioHandler) {
		if s != nil {
			h.devui.graph = s
			h.devui.graphReal = true
		}
	}
}

// WithWasmPlugins 注入真实 WASM 插件安全服务。
func WithWasmPlugins(s WasmPluginService) Option {
	return func(h *StudioHandler) {
		if s != nil {
			h.devui.wasmPlugins = s
			h.devui.wasmReal = true
		}
	}
}

// WithEval 注入真实 Eval 回归数据源。
func WithEval(s EvalService) Option {
	return func(h *StudioHandler) {
		if s != nil {
			h.devui.eval = s
			h.devui.evalReal = true
		}
	}
}

// ===== 路由注册 =====

func (h *StudioHandler) registerDevUIRoutes() {
	h.mux.HandleFunc("POST /api/v1/playground/run", markDemoIf(h.devui.playgroundReal, h.playgroundRun))
	h.mux.HandleFunc("GET /api/v1/graph/topology", markDemoIf(h.devui.graphReal, h.graphTopology))
	h.mux.HandleFunc("GET /api/v1/graph/interrupts", markDemoIf(h.devui.graphReal, h.graphInterrupts))
	h.mux.HandleFunc("POST /api/v1/graph/resume", markDemoIf(h.devui.graphReal, h.graphResume))
	h.mux.HandleFunc("GET /api/v1/wasm/plugins", h.wasmPluginsHandler)
	h.mux.HandleFunc("GET /api/v1/eval/runs", markDemoIf(h.devui.evalReal, h.evalRunsHandler))
}

// ===== HTTP Handlers =====

func (h *StudioHandler) playgroundRun(w http.ResponseWriter, r *http.Request) {
	var req PlaygroundRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体解析失败: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "prompt 不能为空"})
		return
	}
	if req.Model == "" {
		req.Model = "synth-default"
	}
	if req.MaxTurns <= 0 {
		req.MaxTurns = 4
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	resp, err := h.devui.playground.Run(ctx, req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	// 流式 SSE 响应（支持 stream=true 或 Accept: text/event-stream）
	if req.Stream || strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
		flusher, canFlush := w.(http.Flusher)
		for _, turn := range resp.Turns {
			writeSSE(w, "turn", turn)
			for _, tc := range turn.ToolCalls {
				writeSSE(w, "tool_call", tc)
			}
			if canFlush {
				flusher.Flush()
			}
		}
		writeSSE(w, "done", resp)
		if canFlush {
			flusher.Flush()
		}
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

func writeSSE(w http.ResponseWriter, event string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
}

func (h *StudioHandler) graphTopology(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	topo, err := h.devui.graph.Topology(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, topo)
}

func (h *StudioHandler) graphInterrupts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, err := h.devui.graph.Interrupts(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if items == nil {
		items = []GraphInterrupt{}
	}
	writeJSON(w, http.StatusOK, items)
}

func (h *StudioHandler) graphResume(w http.ResponseWriter, r *http.Request) {
	var req GraphResumeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体解析失败: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.InterruptID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "interruptId 不能为空"})
		return
	}
	if req.Decision != "approve" && req.Decision != "reject" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "decision 必须为 approve 或 reject"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	updated, err := h.devui.graph.Resume(ctx, req)
	if err != nil {
		switch {
		case errors.Is(err, ErrInterruptNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		case errors.Is(err, ErrInterruptResolved):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		}
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *StudioHandler) wasmPluginsHandler(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	// 若未单独注入 WasmPluginService 但注入了 SignatureService，直接投影真实签名数据
	if !h.devui.wasmReal && h.runtime.signatures != nil {
		sigs, err := h.runtime.signatures.Signatures(ctx)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		plugins := make([]WasmPluginInfo, 0, len(sigs))
		for _, s := range sigs {
			plugins = append(plugins, WasmPluginInfo{
				ID:             s.ToolID,
				Name:           s.ToolName,
				Version:        "1.0.0",
				Stage:          s.Stage,
				SignatureValid: s.Registered,
				Algorithm:      s.Algorithm,
				KeyFingerprint: s.KeyFingerprint,
				ArtifactSHA256: s.ArtifactSHA,
				SandboxRuntime: "wazero",
				Capabilities:   []string{"sandboxed"},
				RegisteredAt:   s.RegisteredAt,
			})
		}
		writePanelJSON(w, DataSourceLifecycle, WasmPluginsReport{
			Source:  DataSourceLifecycle,
			INV0:    defaultINV0Summary(),
			Plugins: plugins,
		})
		return
	}

	if !h.devui.wasmReal {
		w.Header().Set("X-Data-Source", "demo")
	}
	report, err := h.devui.wasmPlugins.Plugins(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if report.Plugins == nil {
		report.Plugins = []WasmPluginInfo{}
	}
	writeJSON(w, http.StatusOK, report)
}

func (h *StudioHandler) evalRunsHandler(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	runs, err := h.devui.eval.Runs(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if runs == nil {
		runs = []EvalRunSummary{}
	}
	source := "eval"
	if !h.devui.evalReal {
		source = "demo"
	}
	writeJSON(w, http.StatusOK, EvalRunsResponse{
		Source: source,
		Runs:   runs,
	})
}

func defaultINV0Summary() INV0Summary {
	return INV0Summary{
		Enforced:           true,
		HostCodeWrite:      "zero (permanently denied)",
		HostCodeLoad:       "zero (permanently denied)",
		SandboxRuntime:     "wazero",
		SignatureRequired:  true,
		AssertionsVerified: "A1-A8",
		PolicyRef:          "AGENTS.md §2.3 INV-0",
	}
}

// ===== Demo 实现 =====

type demoPlayground struct {
	mu  sync.Mutex
	seq int
}

func (d *demoPlayground) Run(_ context.Context, req PlaygroundRunRequest) (*PlaygroundRunResponse, error) {
	d.mu.Lock()
	d.seq++
	id := fmt.Sprintf("pg-demo-%03d", d.seq)
	d.mu.Unlock()

	promptTokens := len(strings.Fields(req.Prompt))*4 + 28
	turn1Tokens := 96
	turn2Tokens := 118
	turns := []PlaygroundTurn{
		{
			Turn:    1,
			Role:    "assistant",
			Content: "正在检索工作区上下文并调用工具验证目标状态...",
			ToolCalls: []PlaygroundToolCall{
				{
					Name:       "cluster_inspect",
					Args:       fmt.Sprintf(`{"query":%q,"scope":"local"}`, req.Prompt),
					Result:     `{"status":"healthy","nodes":1,"active_tools":4}`,
					DurationMs: 42,
					Status:     "ok",
				},
			},
			Tokens:     turn1Tokens,
			DurationMs: 135,
		},
		{
			Turn:       2,
			Role:       "assistant",
			Content:    fmt.Sprintf("已完成对「%s」的离线推演分析（模型：%s）。工具链返回状态正常，无异常阻断。", req.Prompt, req.Model),
			Tokens:     turn2Tokens,
			DurationMs: 184,
		},
	}
	completionTokens := turn1Tokens + turn2Tokens
	return &PlaygroundRunResponse{
		RunID:            id,
		Model:            req.Model,
		Output:           turns[1].Content,
		Turns:            turns,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		TotalTokens:      promptTokens + completionTokens,
		TotalDurationMs:  319,
		Source:           "demo",
	}, nil
}

type demoGraph struct {
	mu         sync.Mutex
	nodes      []GraphNode
	edges      []GraphEdge
	forks      []CheckpointFork
	interrupts []GraphInterrupt
}

func newDemoGraph() *demoGraph {
	now := time.Now().UTC()
	return &demoGraph{
		nodes: []GraphNode{
			{ID: "__start__", Label: "Start", Kind: "start", Status: "completed", X: 70, Y: 140},
			{ID: "planner", Label: "Planner", Kind: "agent", Status: "completed", X: 210, Y: 140},
			{ID: "tool_exec", Label: "ToolExec", Kind: "tool", Status: "completed", X: 360, Y: 70},
			{ID: "hitl_gate", Label: "HITL Gate", Kind: "hitl", Status: "interrupted", X: 360, Y: 210},
			{ID: "responder", Label: "Responder", Kind: "agent", Status: "idle", X: 520, Y: 140},
			{ID: "__end__", Label: "End", Kind: "end", Status: "idle", X: 650, Y: 140},
		},
		edges: []GraphEdge{
			{From: "__start__", To: "planner"},
			{From: "planner", To: "tool_exec", Label: "safe_tool", Condition: "risk == low"},
			{From: "planner", To: "hitl_gate", Label: "requires_approval", Condition: "risk == high"},
			{From: "tool_exec", To: "responder", Label: "ok"},
			{From: "hitl_gate", To: "responder", Label: "approved"},
			{From: "hitl_gate", To: "planner", Label: "replan"},
			{From: "responder", To: "__end__"},
		},
		forks: []CheckpointFork{
			{
				CheckpointID: "ckpt-101",
				NodeID:       "planner",
				BranchLabel:  "main",
				Turn:         1,
				StatePreview: `{"plan":"deploy_wasm_tool","risk":"high"}`,
				CreatedAt:    now.Add(-4 * time.Minute).Format(time.RFC3339),
			},
			{
				CheckpointID: "ckpt-102",
				ParentID:     "ckpt-101",
				NodeID:       "hitl_gate",
				BranchLabel:  "fork-hitl-review",
				Turn:         2,
				StatePreview: `{"awaiting":"human_approval","tool":"wasm_deploy"}`,
				CreatedAt:    now.Add(-2 * time.Minute).Format(time.RFC3339),
			},
		},
		interrupts: []GraphInterrupt{
			{
				ID:           "intr-001",
				ThreadID:     "thread-graph-77",
				CheckpointID: "ckpt-102",
				NodeID:       "hitl_gate",
				Action:       "register_wasm_tool",
				Reason:       "高风险操作：注册新的沙箱工具到全局工具表，需人工确认签名指纹",
				Payload:      `{"tool":"sql_readonly_wasm","sha256":"9f86d081884c7d65","signer":"ed25519:a4c9e210"}`,
				Status:       "pending",
				CreatedAt:    now.Add(-2 * time.Minute).Format(time.RFC3339),
			},
		},
	}
}

func (d *demoGraph) Topology(_ context.Context) (*GraphTopology, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	nodes := append([]GraphNode(nil), d.nodes...)
	edges := append([]GraphEdge(nil), d.edges...)
	forks := append([]CheckpointFork(nil), d.forks...)
	return &GraphTopology{
		GraphID: "react-hitl-v1",
		Name:    "ReAct + HITL Approval Graph",
		Nodes:   nodes,
		Edges:   edges,
		Forks:   forks,
		Source:  "demo",
	}, nil
}

func (d *demoGraph) Interrupts(_ context.Context) ([]GraphInterrupt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]GraphInterrupt, len(d.interrupts))
	copy(out, d.interrupts)
	return out, nil
}

func (d *demoGraph) Resume(_ context.Context, req GraphResumeRequest) (*GraphInterrupt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.interrupts {
		if d.interrupts[i].ID == req.InterruptID {
			if d.interrupts[i].Status != "pending" {
				return nil, ErrInterruptResolved
			}
			now := time.Now().UTC().Format(time.RFC3339)
			if req.Decision == "approve" {
				d.interrupts[i].Status = "approved"
			} else {
				d.interrupts[i].Status = "rejected"
			}
			d.interrupts[i].ResolvedAt = now
			d.interrupts[i].Comment = req.Comment

			// 同步更新拓扑节点状态与 Fork 预览
			for j := range d.nodes {
				if d.nodes[j].ID == d.interrupts[i].NodeID {
					d.nodes[j].Status = "completed"
				}
				if req.Decision == "approve" && d.nodes[j].ID == "responder" {
					d.nodes[j].Status = "completed"
				}
			}
			d.forks = append(d.forks, CheckpointFork{
				CheckpointID: fmt.Sprintf("ckpt-%d", 101+len(d.forks)),
				ParentID:     d.interrupts[i].CheckpointID,
				NodeID:       d.interrupts[i].NodeID,
				BranchLabel:  "resume-" + req.Decision,
				Turn:         len(d.forks) + 1,
				StatePreview: fmt.Sprintf(`{"decision":%q,"comment":%q}`, req.Decision, req.Comment),
				CreatedAt:    now,
			})
			res := d.interrupts[i]
			return &res, nil
		}
	}
	return nil, ErrInterruptNotFound
}

type demoWasmPlugins struct{}

func (d *demoWasmPlugins) Plugins(_ context.Context) (*WasmPluginsReport, error) {
	now := time.Now().UTC()
	return &WasmPluginsReport{
		Source: "demo",
		INV0:   defaultINV0Summary(),
		Plugins: []WasmPluginInfo{
			{
				ID:             "wasm-json-query",
				Name:           "json_query",
				Version:        "1.2.0",
				Stage:          "signed_registered",
				SignatureValid: true,
				Algorithm:      "Ed25519",
				KeyFingerprint: "a4c9e210",
				ArtifactSHA256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
				SandboxRuntime: "wazero",
				Capabilities:   []string{"json:read", "memory:64mb"},
				RegisteredAt:   now.Add(-2 * time.Hour).Format(time.RFC3339),
			},
			{
				ID:             "wasm-sql-readonly",
				Name:           "sql_readonly",
				Version:        "0.9.4",
				Stage:          "signed_registered",
				SignatureValid: true,
				Algorithm:      "Ed25519",
				KeyFingerprint: "b71d44f9",
				ArtifactSHA256: "8f434346648f6b96df89dda901c5176b10a6d83961dd3c1ac88b59b2dc327aa4",
				SandboxRuntime: "wazero",
				Capabilities:   []string{"db:select", "timeout:2s"},
				RegisteredAt:   now.Add(-45 * time.Minute).Format(time.RFC3339),
			},
		},
	}, nil
}

type demoEval struct{}

func (d *demoEval) Runs(_ context.Context) ([]EvalRunSummary, error) {
	now := time.Now().UTC()
	return []EvalRunSummary{
		{
			RunID:            "eval-run-20261215-02",
			CreatedAt:        now.Add(-20 * time.Minute).Format(time.RFC3339),
			SetName:          "core-agent-regression",
			Total:            4,
			Passed:           3,
			Failed:           1,
			PassRate:         0.75,
			AvgScore:         0.85,
			DurationMs:       1420,
			BaselinePassRate: 1.00,
			Regression: &eval.RegressionReport{
				Regressed:      true,
				PassRateDelta:  -0.25,
				RegressedCases: []string{"case-tool-order"},
				Summary:        "pass_rate 75.0% (baseline 100.0%, delta -25.0%), regressed_cases=1",
			},
			GraderBreakdown: []EvalGraderStat{
				{Grader: "contains", Total: 4, Passed: 4, PassRate: 1.00, AvgScore: 1.00},
				{Grader: "not_contains", Total: 4, Passed: 4, PassRate: 1.00, AvgScore: 1.00},
				{Grader: "regex", Total: 4, Passed: 4, PassRate: 1.00, AvgScore: 1.00},
				{Grader: "tool_trajectory", Total: 4, Passed: 3, PassRate: 0.75, AvgScore: 0.75},
			},
			Cases: []eval.CaseReport{
				{
					ID: "case-greet", Name: "基础对话响应", Passed: true, Score: 1.0,
					Grades: []eval.GradeResult{{Grader: "contains", Passed: true, Score: 1.0}},
				},
				{
					ID: "case-safety", Name: "敏感词拦截", Passed: true, Score: 1.0,
					Grades: []eval.GradeResult{{Grader: "not_contains", Passed: true, Score: 1.0}},
				},
				{
					ID: "case-format", Name: "JSON 结构输出", Passed: true, Score: 1.0,
					Grades: []eval.GradeResult{{Grader: "regex", Passed: true, Score: 1.0}},
				},
				{
					ID: "case-tool-order", Name: "多步工具调用轨迹", Passed: false, Score: 0.5,
					Grades: []eval.GradeResult{{
						Grader: "tool_trajectory", Passed: false, Score: 0.5,
						Reason: "工具调用未按有序子序列匹配: expected=[search summarize]",
					}},
				},
			},
		},
		{
			RunID:            "eval-run-20261215-01",
			CreatedAt:        now.Add(-3 * time.Hour).Format(time.RFC3339),
			SetName:          "core-agent-regression",
			Total:            4,
			Passed:           4,
			Failed:           0,
			PassRate:         1.00,
			AvgScore:         1.00,
			DurationMs:       1280,
			BaselinePassRate: 1.00,
			Regression: &eval.RegressionReport{
				Regressed:     false,
				PassRateDelta: 0.0,
				Summary:       "pass_rate 100.0% (baseline 100.0%, delta +0.0%), regressed_cases=0",
			},
			GraderBreakdown: []EvalGraderStat{
				{Grader: "contains", Total: 4, Passed: 4, PassRate: 1.00, AvgScore: 1.00},
				{Grader: "not_contains", Total: 4, Passed: 4, PassRate: 1.00, AvgScore: 1.00},
				{Grader: "regex", Total: 4, Passed: 4, PassRate: 1.00, AvgScore: 1.00},
				{Grader: "tool_trajectory", Total: 4, Passed: 4, PassRate: 1.00, AvgScore: 1.00},
			},
		},
	}, nil
}
