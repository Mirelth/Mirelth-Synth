// handler.go — Studio /api/v1/* HTTP 端点实现
package studio

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// markDemoIf 在未注入真实服务时标注 X-Data-Source: demo。
// 头部必须在业务 handler 写响应体之前设置（本包装先设置再调用 next）。
func markDemoIf(real bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !real {
			w.Header().Set("X-Data-Source", "demo")
		}
		next(w, r)
	}
}

// registerRoutes 注册 Studio 面板端点（Go 1.22+ 方法路由）。
func (h *StudioHandler) registerRoutes() {
	// 原生离线面板（go:embed 内嵌模板 + /static/ 静态资源）
	h.mux.HandleFunc("GET /{$}", h.index)
	for _, path := range []string{
		"/playground", "/graph", "/wasm-security", "/eval",
		"/chaos", "/cluster", "/learning", "/marketplace", "/help",
		"/autonomy", "/skills", "/a2a-interop", "/realtime",
		"/runtime", "/wasm-signing", "/checkpoints",
	} {
		h.mux.HandleFunc("GET "+path, h.index)
	}
	h.mux.Handle("GET /static/", staticHandler)
	// 健康探针（独立于 /api/v1/*，不被可选 Bearer 鉴权拦截）
	healthHandler := func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
	h.mux.HandleFunc("GET /health", healthHandler)
	h.mux.HandleFunc("GET /healthz", healthHandler)
	h.mux.HandleFunc("GET /api/health", healthHandler)
	// Learning Dashboard (HTML)
	h.mux.HandleFunc("GET /dashboard/learning", h.learningDashboard)
	// Chaos Lab（v7.3：未注入真实服务时标 demo）
	h.mux.HandleFunc("GET /api/v1/chaos/experiments", markDemoIf(h.chaosReal, h.listExperiments))
	h.mux.HandleFunc("POST /api/v1/chaos/experiments", markDemoIf(h.chaosReal, h.createExperiment))
	h.mux.HandleFunc("POST /api/v1/chaos/experiments/abort", markDemoIf(h.chaosReal, h.abortExperiment))
	// Cluster Dashboard
	h.mux.HandleFunc("GET /api/v1/cluster/status", markDemoIf(h.clusterReal, h.clusterStatus))
	// Learning Monitor
	h.mux.HandleFunc("GET /api/v1/learning/stats", markDemoIf(h.learningReal, h.learningStats))
	h.mux.HandleFunc("GET /api/v1/learning/capabilities", markDemoIf(h.learningReal, h.learningCapabilities))
	h.mux.HandleFunc("GET /api/v1/learning/capability-history", markDemoIf(h.learningReal, h.learningCapabilityHistory))
	h.mux.HandleFunc("GET /api/v1/learning/pipeline/stats", markDemoIf(h.learningReal, h.learningPipelineStats))
	// Marketplace
	h.mux.HandleFunc("GET /api/v1/marketplace/templates", markDemoIf(h.marketplaceReal, h.marketplaceTemplates))
	h.mux.HandleFunc("POST /api/v1/marketplace/deploy", markDemoIf(h.marketplaceReal, h.marketplaceDeploy))
	h.mux.HandleFunc("GET /api/v1/marketplace/deployments", markDemoIf(h.marketplaceReal, h.marketplaceDeployments))
	h.mux.HandleFunc("POST /api/v1/marketplace/deployments/{id}/stop", markDemoIf(h.marketplaceReal, h.marketplaceStopDeployment))
	h.mux.HandleFunc("POST /api/v1/marketplace/deployments/{id}/start", markDemoIf(h.marketplaceReal, h.marketplaceStartDeployment))
	// Autonomy Monitor (v3.3)
	h.mux.HandleFunc("GET /api/v1/autonomy/goals", h.autonomyGoals)
	h.mux.HandleFunc("GET /api/v1/autonomy/alerts", h.autonomyAlerts)
	h.mux.HandleFunc("POST /api/v1/autonomy/goals/{id}/resume", h.autonomyResume)
	// Skill Library (v3.4)
	h.mux.HandleFunc("GET /api/v1/skills", h.skillsList)
	h.mux.HandleFunc("POST /api/v1/skills/{id}/verify", h.skillsVerify)
	h.mux.HandleFunc("POST /api/v1/skills/{id}/deprecate", h.skillsDeprecate)
	// A2A Interop (v3.5)
	h.mux.HandleFunc("GET /api/v1/a2a/interop/status", h.a2aInteropStatus)
	// Realtime Console (v3.6)
	h.mux.HandleFunc("GET /api/v1/realtime/sessions", h.realtimeSessions)
	h.mux.HandleFunc("GET /api/v1/realtime/events", h.realtimeEvents)
	h.mux.HandleFunc("POST /api/v1/realtime/sessions/{id}/barge-in", h.realtimeBargeIn)
	// Phase2 只读运行时面板（Turn 时间线 / Tool 调用 / 验签 / Token·成本 / Checkpoint 回放）
	h.registerRuntimeRoutes()
	// Genkit 级离线开发面板（Playground / StateGraph & HITL / WASM 安全 / Eval 回归）
	h.registerDevUIRoutes()
}

// ===== Chaos Lab =====

func (h *StudioHandler) listExperiments(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, err := h.chaos.ListExperiments(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if items == nil {
		items = []ExperimentResult{}
	}
	writeJSON(w, http.StatusOK, items)
}

func (h *StudioHandler) createExperiment(w http.ResponseWriter, r *http.Request) {
	var req CreateExperimentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体解析失败: " + err.Error()})
		return
	}
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "实验名称不能为空"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := h.chaos.CreateExperiment(ctx, req); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"status": "created"})
}

// AbortRequest POST /api/v1/chaos/experiments/abort 请求体。
type AbortRequest struct {
	Name string `json:"name"`
}

func (h *StudioHandler) abortExperiment(w http.ResponseWriter, r *http.Request) {
	var req AbortRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体解析失败: " + err.Error()})
		return
	}
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "实验名称不能为空"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := h.chaos.AbortExperiment(ctx, req.Name); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "aborted", "name": req.Name})
}

// ===== Cluster Dashboard =====

func (h *StudioHandler) clusterStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	status, err := h.cluster.Status(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, status)
}

// ===== Learning Monitor =====

func (h *StudioHandler) learningStats(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	stats, err := h.learning.Stats(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (h *StudioHandler) learningCapabilities(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	caps, err := h.learning.Capabilities(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if caps == nil {
		caps = []Capability{}
	}
	writeJSON(w, http.StatusOK, caps)
}

func (h *StudioHandler) learningPipelineStats(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	stats, err := h.learning.PipelineStats(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (h *StudioHandler) learningCapabilityHistory(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	history, err := h.learning.CapabilityHistory(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if history == nil {
		history = []CapabilityHistory{}
	}
	writeJSON(w, http.StatusOK, history)
}

// ===== Marketplace =====

func (h *StudioHandler) marketplaceTemplates(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	category := r.URL.Query().Get("category")
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	templates, err := h.marketplace.SearchTemplates(ctx, query, category)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if templates == nil {
		templates = []AgentTemplate{}
	}
	writeJSON(w, http.StatusOK, templates)
}

func (h *StudioHandler) marketplaceDeploy(w http.ResponseWriter, r *http.Request) {
	var req DeployRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体解析失败: " + err.Error()})
		return
	}
	if req.TemplateID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "template_id 不能为空"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	dep, err := h.marketplace.Deploy(ctx, req.TemplateID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, dep)
}

func (h *StudioHandler) marketplaceDeployments(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	deps, err := h.marketplace.ListDeployments(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if deps == nil {
		deps = []Deployment{}
	}
	writeJSON(w, http.StatusOK, deps)
}

func (h *StudioHandler) marketplaceStopDeployment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := h.marketplace.StopDeployment(ctx, id); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopped", "id": id})
}

func (h *StudioHandler) marketplaceStartDeployment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := h.marketplace.StartDeployment(ctx, id); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "running", "id": id})
}

// ===== 工具函数 =====

// writeJSON 输出 JSON 响应。
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
