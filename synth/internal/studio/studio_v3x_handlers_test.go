package studio

import (
	"net/http"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/skills"
)

// v3.3-v3.6 Studio 面板后端端点测试：路由注册 + demo 数据源标注 + skills 真实引擎注入。

// TestStudioV3X_AutonomyEndpoints 默认 demo：200 + X-Data-Source: demo + 空数组。
func TestStudioV3X_AutonomyEndpoints(t *testing.T) {
	h := NewStudioHandler()
	for _, p := range []string{"/api/v1/autonomy/goals", "/api/v1/autonomy/alerts"} {
		rec := doJSON(t, h, "GET", p, "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s status=%d, want 200", p, rec.Code)
		}
		if rec.Header().Get("X-Data-Source") != "demo" {
			t.Errorf("%s 未注入时应标 X-Data-Source: demo，got %q", p, rec.Header().Get("X-Data-Source"))
		}
	}
	if rec := doJSON(t, h, "POST", "/api/v1/autonomy/goals/g1/resume", ""); rec.Code != http.StatusOK {
		t.Errorf("resume status=%d, want 200", rec.Code)
	}
}

// TestStudioV3X_SkillsEndpoints 默认 demo：200 + demo 头。
func TestStudioV3X_SkillsEndpoints(t *testing.T) {
	h := NewStudioHandler()
	rec := doJSON(t, h, "GET", "/api/v1/skills", "")
	if rec.Code != http.StatusOK {
		t.Errorf("skills list status=%d", rec.Code)
	}
	if rec.Header().Get("X-Data-Source") != "demo" {
		t.Errorf("未注入时应标 demo 头，got %q", rec.Header().Get("X-Data-Source"))
	}
	if rec := doJSON(t, h, "POST", "/api/v1/skills/s1/verify", ""); rec.Code != http.StatusOK {
		t.Errorf("verify status=%d", rec.Code)
	}
	if rec := doJSON(t, h, "POST", "/api/v1/skills/s1/deprecate", ""); rec.Code != http.StatusOK {
		t.Errorf("deprecate status=%d", rec.Code)
	}
}

// TestStudioV3X_SkillsInjected 注入真实技能库：技能条目来自真实数据，无 demo 头。
func TestStudioV3X_SkillsInjected(t *testing.T) {
	store := skills.NewStore()
	s := skills.NewSkill("数据修复", "自动修复异常数据", []skills.StepDef{{ID: "s1", ToolName: "fix"}})
	s.Activate()
	s.RecordUsage(true)
	s.Tags = []string{"数据"}
	store.Save(s)

	h := NewStudioHandler(WithSkills(NewSkillServiceAdapter(store)))
	rec := doJSON(t, h, "GET", "/api/v1/skills", "")
	if rec.Header().Get("X-Data-Source") != "" {
		t.Errorf("注入后不应标 demo 头，got %q", rec.Header().Get("X-Data-Source"))
	}
	items := decode[[]SkillEntry](t, rec)
	if len(items) != 1 {
		t.Fatalf("skills = %d, want 1", len(items))
	}
	entry := items[0]
	if entry.Name != "数据修复" || entry.Status != "active" || entry.Version == "" {
		t.Errorf("entry = %+v, want 真实技能数据", entry)
	}
	if len(entry.Tags) != 1 || entry.Tags[0] != "数据" {
		t.Errorf("tags = %v, want [数据]", entry.Tags)
	}
}

// TestStudioV3X_A2AInteropStatus 静态互操作状态端点。
func TestStudioV3X_A2AInteropStatus(t *testing.T) {
	h := NewStudioHandler()
	rec := doJSON(t, h, "GET", "/api/v1/a2a/interop/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	status := decode[map[string]any](t, rec)
	if status["mode"] != "compatible" {
		t.Errorf("mode=%v, want compatible", status["mode"])
	}
	if status["agentCardExposed"] != true {
		t.Errorf("agentCardExposed=%v", status["agentCardExposed"])
	}
}

// TestStudioV3X_RealtimeEndpoints 默认 demo：200 + demo 头。
func TestStudioV3X_RealtimeEndpoints(t *testing.T) {
	h := NewStudioHandler()
	for _, p := range []string{"/api/v1/realtime/sessions", "/api/v1/realtime/events"} {
		rec := doJSON(t, h, "GET", p, "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s status=%d, want 200", p, rec.Code)
		}
		if rec.Header().Get("X-Data-Source") != "demo" {
			t.Errorf("%s 未注入时应标 demo 头，got %q", p, rec.Header().Get("X-Data-Source"))
		}
	}
	if rec := doJSON(t, h, "POST", "/api/v1/realtime/sessions/s1/barge-in", ""); rec.Code != http.StatusOK {
		t.Errorf("barge-in status=%d", rec.Code)
	}
}
