package studio

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/eval"
)

// ===== Interactive Playground =====

func TestPlaygroundRun_SyncAndValidation(t *testing.T) {
	h := NewStudioHandler()

	// 空 prompt 应返回 400
	rec := doJSON(t, h, http.MethodPost, "/api/v1/playground/run", `{"prompt":""}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("空 prompt 状态码 = %d, want 400", rec.Code)
	}

	// 非法 JSON 应返回 400
	rec = doJSON(t, h, http.MethodPost, "/api/v1/playground/run", `{bad-json`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 JSON 状态码 = %d, want 400", rec.Code)
	}

	// 正常同步运行（demo 模式标注 X-Data-Source: demo）
	rec = doJSON(t, h, http.MethodPost, "/api/v1/playground/run",
		`{"prompt":"分析当前集群状态","model":"synth-default","maxTurns":4}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/playground/run 状态码 = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Data-Source"); got != "demo" {
		t.Errorf("demo 模式 X-Data-Source = %q, want demo", got)
	}
	resp := decode[PlaygroundRunResponse](t, rec)
	if resp.RunID == "" || resp.Output == "" {
		t.Errorf("响应缺少 runId 或 output: %+v", resp)
	}
	if len(resp.Turns) == 0 {
		t.Error("turns 不应为空")
	}
	if resp.TotalTokens <= 0 {
		t.Errorf("totalTokens = %d, want > 0", resp.TotalTokens)
	}
}

func TestPlaygroundRun_Streaming(t *testing.T) {
	h := NewStudioHandler()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/playground/run",
		strings.NewReader(`{"prompt":"流式测试","stream":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("流式状态码 = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}

	var events []string
	scanner := bufio.NewScanner(strings.NewReader(rec.Body.String()))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			events = append(events, strings.TrimPrefix(line, "event: "))
		}
	}
	if len(events) < 2 {
		t.Fatalf("SSE 事件数 = %d, want >= 2 (body=%s)", len(events), rec.Body.String())
	}
	if events[len(events)-1] != "done" {
		t.Errorf("最后一个事件 = %q, want done", events[len(events)-1])
	}
}

type stubPlaygroundService struct{}

func (stubPlaygroundService) Run(_ context.Context, req PlaygroundRunRequest) (*PlaygroundRunResponse, error) {
	return &PlaygroundRunResponse{
		RunID:            "real-run-1",
		Model:            req.Model,
		Output:           "real: " + req.Prompt,
		Turns:            []PlaygroundTurn{{Turn: 1, Role: "assistant", Content: "ok", Tokens: 12, DurationMs: 5}},
		PromptTokens:     5,
		CompletionTokens: 7,
		TotalTokens:      12,
		TotalDurationMs:  5,
		Source:           "real",
	}, nil
}

func TestPlaygroundRun_CustomService(t *testing.T) {
	h := NewStudioHandler(WithPlayground(stubPlaygroundService{}))
	rec := doJSON(t, h, http.MethodPost, "/api/v1/playground/run", `{"prompt":"hello","model":"m1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-Data-Source"); got == "demo" {
		t.Errorf("注入真实服务后不应标 demo，实际 %q", got)
	}
	resp := decode[PlaygroundRunResponse](t, rec)
	if resp.RunID != "real-run-1" || resp.Output != "real: hello" {
		t.Errorf("未命中自定义 PlaygroundService: %+v", resp)
	}
}

// ===== StateGraph & HITL =====

func TestGraphTopologyAndHITLResume(t *testing.T) {
	h := NewStudioHandler()

	// 1. 获取拓扑
	rec := doJSON(t, h, http.MethodGet, "/api/v1/graph/topology", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/graph/topology 状态码 = %d, want 200", rec.Code)
	}
	topo := decode[GraphTopology](t, rec)
	if len(topo.Nodes) < 3 || len(topo.Edges) < 2 {
		t.Errorf("拓扑节点/边不足: nodes=%d edges=%d", len(topo.Nodes), len(topo.Edges))
	}
	if len(topo.Forks) == 0 {
		t.Error("应包含 Checkpoint Fork 预览")
	}

	// 2. 获取待审批中断
	rec = doJSON(t, h, http.MethodGet, "/api/v1/graph/interrupts", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/graph/interrupts 状态码 = %d, want 200", rec.Code)
	}
	interrupts := decode[[]GraphInterrupt](t, rec)
	if len(interrupts) == 0 {
		t.Fatal("demo 模式应有待审批中断")
	}
	targetID := interrupts[0].ID

	// 3. 参数校验
	rec = doJSON(t, h, http.MethodPost, "/api/v1/graph/resume", `{"interruptId":"","decision":"approve"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("空 interruptId 状态码 = %d, want 400", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPost, "/api/v1/graph/resume", `{"interruptId":"`+targetID+`","decision":"invalid"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("非法 decision 状态码 = %d, want 400", rec.Code)
	}

	// 4. 审批通过
	rec = doJSON(t, h, http.MethodPost, "/api/v1/graph/resume",
		`{"interruptId":"`+targetID+`","decision":"approve","comment":"lgtm"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/graph/resume 状态码 = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	resumed := decode[GraphInterrupt](t, rec)
	if resumed.Status != "approved" || resumed.Comment != "lgtm" {
		t.Errorf("审批后状态异常: %+v", resumed)
	}

	// 5. 重复审批应返回 409 Conflict
	rec = doJSON(t, h, http.MethodPost, "/api/v1/graph/resume",
		`{"interruptId":"`+targetID+`","decision":"reject"}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("重复审批状态码 = %d, want 409", rec.Code)
	}
}

// ===== WASM Security & Signature =====

func TestWasmPluginsEndpoint(t *testing.T) {
	h := NewStudioHandler()
	rec := doJSON(t, h, http.MethodGet, "/api/v1/wasm/plugins", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/wasm/plugins 状态码 = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-Data-Source"); got != "demo" {
		t.Errorf("demo 模式 X-Data-Source = %q, want demo", got)
	}
	report := decode[WasmPluginsReport](t, rec)
	if !report.INV0.Enforced || !report.INV0.SignatureRequired {
		t.Errorf("INV-0 摘要异常: %+v", report.INV0)
	}
	if report.INV0.SandboxRuntime != "wazero" {
		t.Errorf("SandboxRuntime = %q, want wazero", report.INV0.SandboxRuntime)
	}
	if len(report.Plugins) == 0 {
		t.Fatal("demo 模式应返回 WASM 插件列表")
	}
	if !report.Plugins[0].SignatureValid {
		t.Errorf("首个演示插件应已通过 Ed25519 验签: %+v", report.Plugins[0])
	}
}

type stubSigService struct{}

func (stubSigService) Signatures(_ context.Context) ([]WasmSignatureStatus, error) {
	return []WasmSignatureStatus{
		{
			ToolID:         "wasm-calc",
			ToolName:       "calc_tool",
			Stage:          "signed_registered",
			Registered:     true,
			Algorithm:      "Ed25519",
			KeyFingerprint: "abcd1234",
			ArtifactSHA:    "deadbeef",
			RegisteredAt:   "2026-12-15T10:00:00Z",
		},
	}, nil
}

func TestWasmPlugins_ProjectsRealSignatures(t *testing.T) {
	h := NewStudioHandler(WithWasmSignatures(stubSigService{}))
	rec := doJSON(t, h, http.MethodGet, "/api/v1/wasm/plugins", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-Data-Source"); got != DataSourceLifecycle {
		t.Errorf("X-Data-Source = %q, want %s", got, DataSourceLifecycle)
	}
	report := decode[WasmPluginsReport](t, rec)
	if len(report.Plugins) != 1 || report.Plugins[0].Name != "calc_tool" {
		t.Errorf("未投影真实签名服务: %+v", report.Plugins)
	}
}

// ===== Eval Regression =====

func TestEvalRunsEndpoint(t *testing.T) {
	h := NewStudioHandler()
	rec := doJSON(t, h, http.MethodGet, "/api/v1/eval/runs", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/eval/runs 状态码 = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-Data-Source"); got != "demo" {
		t.Errorf("demo 模式 X-Data-Source = %q, want demo", got)
	}
	resp := decode[EvalRunsResponse](t, rec)
	if len(resp.Runs) == 0 {
		t.Fatal("demo 模式应返回 Eval 运行列表")
	}
	run := resp.Runs[0]
	if run.SetName == "" || run.Total == 0 {
		t.Errorf("EvalRun 缺少基础字段: %+v", run)
	}
	if len(run.GraderBreakdown) == 0 {
		t.Error("应包含 grader_breakdown")
	}
	if run.Regression == nil {
		t.Error("应包含 regression 基线对比")
	}

	// 验证与 pkg/eval.Report JSON 字段兼容（可反序列化为 eval.Report）
	raw, err := json.Marshal(run)
	if err != nil {
		t.Fatalf("序列化 EvalRunSummary 失败: %v", err)
	}
	var compat eval.Report
	if err := json.Unmarshal(raw, &compat); err != nil {
		t.Fatalf("EvalRunSummary 无法反序列化为 pkg/eval.Report: %v", err)
	}
	if compat.SetName != run.SetName || compat.Total != run.Total || compat.PassRate != run.PassRate {
		t.Errorf("pkg/eval.Report 兼容字段不一致: got=%+v want=%+v", compat, run)
	}
}
