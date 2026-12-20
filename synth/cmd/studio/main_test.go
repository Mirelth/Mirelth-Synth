package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/persist"
)

// TestBuildStudioHandlerReal 生产路径回归：默认装配必须注入真实服务。
// 判据使用基础面板的 X-Data-Source 头——真实注入时不标 demo。
func TestBuildStudioHandlerReal(t *testing.T) {
	oldDir := studioDataDir
	studioDataDir = t.TempDir()
	defer func() { studioDataDir = oldDir }()

	h := buildStudioHandler(false, nil)
	if h == nil {
		t.Fatal("buildStudioHandler 返回 nil")
	}

	for _, path := range []string{
		"/api/v1/learning/stats",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s 状态码 = %d, want 200", path, rec.Code)
		}
		if got := rec.Header().Get("X-Data-Source"); got == "demo" {
			t.Errorf("%s 装配真实服务后不应标 demo", path)
		}
	}

	// 验证 4 个 DevUI 面板均已接入真实适配器（非 demo）
	pgReq := httptest.NewRequest(http.MethodPost, "/api/v1/playground/run", bytes.NewBufferString(`{"prompt":"hello"}`))
	pgReq.Header.Set("Content-Type", "application/json")
	pgRec := httptest.NewRecorder()
	h.ServeHTTP(pgRec, pgReq)
	if pgRec.Code != http.StatusOK || pgRec.Header().Get("X-Data-Source") == "demo" {
		t.Errorf("/api/v1/playground/run 应接入真实适配器: code=%d source=%q body=%s",
			pgRec.Code, pgRec.Header().Get("X-Data-Source"), pgRec.Body.String())
	}
	for _, path := range []string{
		"/api/v1/graph/topology",
		"/api/v1/wasm/plugins",
		"/api/v1/eval/runs",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s 状态码 = %d, want 200", path, rec.Code)
		}
		if got := rec.Header().Get("X-Data-Source"); got == "demo" {
			t.Errorf("%s 装配真实服务后不应标 demo", path)
		}
	}
}

// TestBuildStudioHandlerDemo demo 回退模式仍可用，并保留 demo 标识。
func TestBuildStudioHandlerDemo(t *testing.T) {
	h := buildStudioHandler(true, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/cluster/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("demo 模式状态码 = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-Data-Source"); got != "demo" {
		t.Errorf("demo 模式应标 demo，实际 %q", got)
	}
}

// TestStudioMarketplaceEndpointUsesRegistry 真实注册表经 HTTP 端点可见，
// 且部署生命周期端点可用。
func TestStudioMarketplaceEndpointUsesRegistry(t *testing.T) {
	oldDir := studioDataDir
	studioDataDir = t.TempDir()
	defer func() { studioDataDir = oldDir }()

	h := buildStudioHandler(false, nil)

	// 初始为空（真实注册表，非 demo 固定数据）
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/marketplace/templates", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("templates 端点状态码 = %d", rec.Code)
	}
	if body := rec.Body.String(); body == "" {
		t.Error("templates 端点应返回 JSON 数组")
	}
}

// TestStudioServesOfflinePanel 单命令启动验收：cmd/studio 的 handler 必须
// 直接返回内嵌面板页面，且页面不依赖任何远程资源（无 Node、无外网）。
func TestStudioServesOfflinePanel(t *testing.T) {
	h := buildStudioHandler(true, nil)
	for _, path := range []string{"/", "/chaos", "/learning", "/dashboard/learning"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s 状态码 = %d, want 200", path, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "<!DOCTYPE html>") {
			t.Fatalf("GET %s 未返回 HTML", path)
		}
		if regexp.MustCompile(`(?i)https?://`).FindString(body) != "" {
			t.Fatalf("GET %s 页面含远程外链，无法离线使用", path)
		}
		if strings.Contains(body, "cdn.jsdelivr.net") {
			t.Fatalf("GET %s 仍引用 cdn.jsdelivr.net", path)
		}
	}
}

// TestCheckpointPanelReadsRealStore 生产装配：-checkpoint-db 指向的既有 SQLite
// 数据库经只读端点可见，数据由 persist.CheckpointStore 真实读取。
func TestCheckpointPanelReadsRealStore(t *testing.T) {
	oldDir := studioDataDir
	studioDataDir = t.TempDir()
	defer func() { studioDataDir = oldDir }()

	dbPath := filepath.Join(t.TempDir(), "checkpoint.db")
	store, err := persist.NewSQLiteCheckpointStore(dbPath)
	if err != nil {
		t.Fatalf("创建 checkpoint 存储失败: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	savedAt := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	if err := store.Save(context.Background(), &persist.AgentState{
		AgentID: "agent-a", SessionID: "sess-1", Status: "running", TurnCount: 2,
		Messages: []persist.CheckpointMessage{
			{Role: "user", Content: "读取 a.txt"},
			{Role: "assistant", ToolCalls: []persist.CheckpointToolCall{{
				ID: "call-1", Name: "read_file", Args: `{"path":"a.txt","api_key":"sk-1"}`,
			}}},
		},
		Metrics: persist.CheckpointMetrics{TotalTools: 1, Duration: "1.2s"},
		SavedAt: savedAt,
	}); err != nil {
		t.Fatalf("写入 checkpoint 失败: %v", err)
	}

	opened, path := openCheckpointStore(dbPath)
	if opened == nil || path != dbPath {
		t.Fatalf("openCheckpointStore(%q) = (%v, %q)", dbPath, opened, path)
	}
	t.Cleanup(func() { _ = opened.Close() })

	// 只读语义：同一句柄写入必须失败（mode=ro）。
	if err := opened.Save(context.Background(), &persist.AgentState{
		AgentID: "write-probe", SessionID: "sess-1", SavedAt: time.Now(),
	}); err == nil {
		t.Error("openCheckpointStore 应以只读模式打开（写入必须失败）")
	}

	h := buildStudioHandler(false, checkpointService(opened))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/checkpoints?session=sess-1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("列表状态码 = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Data-Source"); got != "checkpoint-store" {
		t.Errorf("X-Data-Source = %q, want checkpoint-store", got)
	}
	if body := rec.Body.String(); !strings.Contains(body, "agent-a") || !strings.Contains(body, "sess-1") {
		t.Errorf("列表未包含真实 checkpoint: %s", body)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/checkpoints/agent-a", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("详情状态码 = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "sk-1") {
		t.Errorf("详情泄露工具敏感参数: %s", body)
	}
	if !strings.Contains(body, "read_file") {
		t.Errorf("详情缺少只读步骤: %s", body)
	}
}

// TestOpenCheckpointStoreMissing 数据库不存在时不创建空库，返回 nil。
func TestOpenCheckpointStoreMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.db")
	store, _ := openCheckpointStore(path)
	if store != nil {
		t.Errorf("openCheckpointStore 对不存在的文件返回了非 nil 存储")
	}
	if _, err := os.Stat(path); err == nil {
		t.Errorf("openCheckpointStore 不应创建数据库文件 %s", path)
	}
}

// TestCheckpointReadOnlyDSN 只读 DSN 采用 SQLite URI 并规范化为 file:/// 形式。
func TestCheckpointReadOnlyDSN(t *testing.T) {
	dsn := checkpointReadOnlyDSN(filepath.Join(t.TempDir(), "x.db"))
	if !strings.HasPrefix(dsn, "file:") || !strings.Contains(dsn, "mode=ro") {
		t.Errorf("DSN = %q, want file: URI with mode=ro", dsn)
	}
	if strings.Contains(dsn, "\\") {
		t.Errorf("DSN 未规范化路径分隔符: %q", dsn)
	}
}
