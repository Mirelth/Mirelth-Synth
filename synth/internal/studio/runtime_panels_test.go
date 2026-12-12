package studio

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// assertArrayField 断言 JSON 对象字段存在且为空数组（空态契约：不得输出 null）。
func assertArrayField(t *testing.T, body, field string) {
	t.Helper()
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &obj); err != nil {
		t.Fatalf("响应不是 JSON 对象: %v (body=%s)", err, body)
	}
	raw, ok := obj[field]
	if !ok {
		t.Fatalf("响应缺少字段 %q (body=%s)", field, body)
	}
	if string(raw) == "null" {
		t.Errorf("字段 %q 为 null，空态必须输出空数组", field)
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		t.Errorf("字段 %q 不是数组: %v", field, err)
	}
	if len(arr) != 0 {
		t.Errorf("字段 %q 长度 = %d, want 0", field, len(arr))
	}
}

// TestRuntimePanelsUnavailable 未注入任何数据源时，五个只读面板端点
// 必须返回 200 + 空态，并显式标注「数据源未接入」，不得伪造数据。
func TestRuntimePanelsUnavailable(t *testing.T) {
	h := NewStudioHandler()
	cases := []struct {
		path  string
		field string
	}{
		{"/api/v1/runtime/turns?run=agent-a", "runs"},
		{"/api/v1/runtime/tools?run=agent-a", "items"},
		{"/api/v1/runtime/tokens", "models"},
		{"/api/v1/runtime/tokens", "recent"},
		{"/api/v1/wasm/signatures", "items"},
		{"/api/v1/checkpoints?session=sess-1", "items"},
	}
	for _, tc := range cases {
		rec := doJSON(t, h, "GET", tc.path, "")
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s 状态码 = %d, want 200 (body=%s)", tc.path, rec.Code, rec.Body.String())
			continue
		}
		if got := rec.Header().Get("X-Data-Source"); got != DataSourceUnavailable {
			t.Errorf("GET %s X-Data-Source = %q, want %q", tc.path, got, DataSourceUnavailable)
		}
		if !strings.Contains(rec.Body.String(), noteDataSourceUnavailable) {
			t.Errorf("GET %s 未标注「%s」: %s", tc.path, noteDataSourceUnavailable, rec.Body.String())
		}
		assertArrayField(t, rec.Body.String(), tc.field)
	}
}

// TestCheckpointDetailUnavailable 详情端点在数据源未接入时返回 503 JSON 错误。
func TestCheckpointDetailUnavailable(t *testing.T) {
	h := NewStudioHandler()
	rec := doJSON(t, h, "GET", "/api/v1/checkpoints/agent-a", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("状态码 = %d, want 503 (body=%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), noteDataSourceUnavailable) {
		t.Errorf("详情端点未标注数据源未接入: %s", rec.Body.String())
	}
}

// ===== 注入桩服务 =====

type stubTimeline struct {
	run string
	res TurnTimeline
	err error
}

func (s *stubTimeline) Timeline(_ context.Context, runID string) (TurnTimeline, error) {
	s.run = runID
	return s.res, s.err
}

type stubTools struct {
	run   string
	items []ToolInvocation
	err   error
}

func (s *stubTools) Invocations(_ context.Context, runID string) ([]ToolInvocation, error) {
	s.run = runID
	return s.items, s.err
}

type stubSignatures struct {
	items []WasmSignatureStatus
	err   error
}

func (s *stubSignatures) Signatures(_ context.Context) ([]WasmSignatureStatus, error) {
	return s.items, s.err
}

type stubTokens struct {
	report *TokenCostReport
	err    error
}

func (s *stubTokens) Report(_ context.Context) (*TokenCostReport, error) {
	return s.report, s.err
}

type stubCheckpoints struct {
	session string
	agent   string
	items   []CheckpointSummary
	detail  *CheckpointDetail
	err     error
}

func (s *stubCheckpoints) List(_ context.Context, sessionID string) ([]CheckpointSummary, error) {
	s.session = sessionID
	return s.items, s.err
}

func (s *stubCheckpoints) Get(_ context.Context, agentID string) (*CheckpointDetail, error) {
	s.agent = agentID
	return s.detail, s.err
}

// TestRuntimeTurnsInjection 注入真实服务后，端点透传数据并标真实来源，
// 且 run 过滤参数原样传给服务。
func TestRuntimeTurnsInjection(t *testing.T) {
	svc := &stubTimeline{res: TurnTimeline{
		Source: DataSourceEvents,
		Runs: []TurnRun{{
			RunID: "agent-a#req-1", Agent: "agent-a", Turns: 1,
			Events: []TurnEvent{
				{Turn: 1, Kind: "turn.start", At: "2026-12-12T00:00:00Z"},
				{Turn: 1, Kind: "turn.end", At: "2026-12-12T00:00:00.030Z", DurationMs: 30},
			},
		}},
	}}
	h := NewStudioHandler(WithTurnTimeline(svc))
	rec := doJSON(t, h, "GET", "/api/v1/runtime/turns?run=agent-a", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200", rec.Code)
	}
	if svc.run != "agent-a" {
		t.Errorf("run 参数 = %q, want agent-a", svc.run)
	}
	if got := rec.Header().Get("X-Data-Source"); got != DataSourceEvents {
		t.Errorf("X-Data-Source = %q, want %q", got, DataSourceEvents)
	}
	got := decode[TurnTimeline](t, rec)
	if len(got.Runs) != 1 || got.Runs[0].RunID != "agent-a#req-1" {
		t.Fatalf("runs = %+v, want runId agent-a#req-1", got.Runs)
	}
	if got.Runs[0].Events[1].DurationMs != 30 {
		t.Errorf("turn.end 耗时 = %d, want 30", got.Runs[0].Events[1].DurationMs)
	}
}

// TestRuntimeToolsInjection 工具调用面板透传脱敏参数、耗时与状态。
func TestRuntimeToolsInjection(t *testing.T) {
	svc := &stubTools{items: []ToolInvocation{{
		RunID: "agent-a", Turn: 1, Tool: "read_file",
		Args: `{"path":"a.txt"}`, DurationMs: 12, Status: "ok",
	}}}
	h := NewStudioHandler(WithToolTrace(svc))
	rec := doJSON(t, h, "GET", "/api/v1/runtime/tools", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200", rec.Code)
	}
	got := decode[ToolInvocationList](t, rec)
	if len(got.Items) != 1 || got.Items[0].Tool != "read_file" || got.Items[0].DurationMs != 12 {
		t.Fatalf("items = %+v", got.Items)
	}
	if got.Source != DataSourceEvents {
		t.Errorf("source = %q, want %q", got.Source, DataSourceEvents)
	}
}

// TestRuntimeTokensInjection Token/成本面板透传真实追踪器聚合结果。
func TestRuntimeTokensInjection(t *testing.T) {
	svc := &stubTokens{report: &TokenCostReport{
		Source: DataSourceCostTracker, TotalCostUSD: 0.5, TotalTokens: 1000, Calls: 2,
		Models: []TokenCostEntry{{Model: "gpt-x", Calls: 2, Tokens: 1000, CostUSD: 0.5}},
		Recent: []TokenCostCall{{Model: "gpt-x", Agent: "agent-a", TotalTokens: 500}},
	}}
	h := NewStudioHandler(WithTokenCost(svc))
	rec := doJSON(t, h, "GET", "/api/v1/runtime/tokens", "")
	got := decode[TokenCostReport](t, rec)
	if got.TotalCostUSD != 0.5 || len(got.Models) != 1 || got.Models[0].Model != "gpt-x" {
		t.Fatalf("report = %+v", got)
	}
	if got.Source != DataSourceCostTracker {
		t.Errorf("source = %q", got.Source)
	}
}

// TestWasmSignaturesInjection 验签状态面板透传生命周期注册表条目。
func TestWasmSignaturesInjection(t *testing.T) {
	svc := &stubSignatures{items: []WasmSignatureStatus{{
		ToolID: "c1", ToolName: "calc", Stage: "signed_registered", Registered: true,
		Algorithm: "ed25519", KeyFingerprint: "00112233",
	}}}
	h := NewStudioHandler(WithWasmSignatures(svc))
	rec := doJSON(t, h, "GET", "/api/v1/wasm/signatures", "")
	got := decode[WasmSignatureList](t, rec)
	if len(got.Items) != 1 || !got.Items[0].Registered || got.Items[0].KeyFingerprint != "00112233" {
		t.Fatalf("items = %+v", got.Items)
	}
	if rec.Header().Get("X-Data-Source") != DataSourceLifecycle {
		t.Errorf("X-Data-Source = %q", rec.Header().Get("X-Data-Source"))
	}
}

// TestCheckpointsListInjection session 过滤参数透传，摘要字段完整。
func TestCheckpointsListInjection(t *testing.T) {
	svc := &stubCheckpoints{items: []CheckpointSummary{{
		AgentID: "agent-a", SessionID: "sess-1", Status: "running", TurnCount: 3, TotalTools: 2,
		SavedAt: "2026-12-12T00:00:00Z",
	}}}
	h := NewStudioHandler(WithCheckpoints(svc))
	rec := doJSON(t, h, "GET", "/api/v1/checkpoints?session=sess-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200", rec.Code)
	}
	if svc.session != "sess-1" {
		t.Errorf("session 参数 = %q, want sess-1", svc.session)
	}
	got := decode[CheckpointList](t, rec)
	if len(got.Items) != 1 || got.Items[0].TurnCount != 3 {
		t.Fatalf("items = %+v", got.Items)
	}
	if got.Session != "sess-1" {
		t.Errorf("session = %q", got.Session)
	}
}

// TestCheckpointDetail 详情端点：命中返回只读快照，未命中返回 404。
func TestCheckpointDetail(t *testing.T) {
	svc := &stubCheckpoints{detail: &CheckpointDetail{
		Source: DataSourceCheckpointStore, AgentID: "agent-a", SessionID: "sess-1",
		Status: "running", TurnCount: 2,
		Steps: []CheckpointStep{{Role: "assistant", Tool: "read_file", Args: `{"path":"a.txt"}`}},
	}}
	h := NewStudioHandler(WithCheckpoints(svc))

	rec := doJSON(t, h, "GET", "/api/v1/checkpoints/agent-a", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if svc.agent != "agent-a" {
		t.Errorf("agent 参数 = %q, want agent-a", svc.agent)
	}
	got := decode[CheckpointDetail](t, rec)
	if len(got.Steps) != 1 || got.Steps[0].Tool != "read_file" {
		t.Fatalf("steps = %+v", got.Steps)
	}

	svc.detail = nil
	rec = doJSON(t, h, "GET", "/api/v1/checkpoints/missing", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("未命中状态码 = %d, want 404", rec.Code)
	}
}

// TestRuntimePanelsServiceError 数据源故障返回 500 与错误信息（JSON 契约）。
func TestRuntimePanelsServiceError(t *testing.T) {
	h := NewStudioHandler(
		WithTurnTimeline(&stubTimeline{err: errors.New("bus closed")}),
		WithToolTrace(&stubTools{err: errors.New("bus closed")}),
		WithTokenCost(&stubTokens{err: errors.New("tracker nil")}),
		WithWasmSignatures(&stubSignatures{err: errors.New("registry nil")}),
		WithCheckpoints(&stubCheckpoints{err: errors.New("store closed")}),
	)
	for _, path := range []string{
		"/api/v1/runtime/turns",
		"/api/v1/runtime/tools",
		"/api/v1/runtime/tokens",
		"/api/v1/wasm/signatures",
		"/api/v1/checkpoints",
	} {
		rec := doJSON(t, h, "GET", path, "")
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("GET %s 状态码 = %d, want 500", path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "error") {
			t.Errorf("GET %s 错误响应缺少 error 字段: %s", path, rec.Body.String())
		}
	}
}

// TestCheckpointEndpointsReadOnly 回放入口只读：所有面板端点只注册 GET，
// 写方法必须返回 405 Method Not Allowed（列表、详情与 runtime 路由全覆盖）。
func TestCheckpointEndpointsReadOnly(t *testing.T) {
	h := NewStudioHandler(
		WithCheckpoints(&stubCheckpoints{}),
		WithTurnTimeline(&stubTimeline{}),
		WithToolTrace(&stubTools{}),
		WithTokenCost(&stubTokens{}),
		WithWasmSignatures(&stubSignatures{}),
	)
	paths := []string{
		"/api/v1/checkpoints",
		"/api/v1/checkpoints/agent-a",
		"/api/v1/runtime/turns",
		"/api/v1/runtime/tools",
		"/api/v1/runtime/tokens",
		"/api/v1/wasm/signatures",
	}
	for _, path := range paths {
		for _, method := range []string{"POST", "PUT", "DELETE", "PATCH"} {
			rec := doJSON(t, h, method, path, "")
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s 状态码 = %d, want 405（只读面板）", method, path, rec.Code)
			}
		}
	}
}
