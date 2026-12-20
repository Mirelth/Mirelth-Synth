// all_capabilities_test.go — 核心能力整合端到端验收套件（skills / a2a / studio）
// （autonomy / realtime 已迁至独立 contrib/ 模块）
package e2e

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/skills"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/studio"
	synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg"
)

// allCapDistiller 全能力链路技能提炼器（确定性）。
type allCapDistiller struct{}

func (d *allCapDistiller) Distill(_ context.Context, t skills.Trajectory) (*skills.Skill, error) {
	steps := make([]skills.StepDef, len(t.Records))
	for i, r := range t.Records {
		steps[i] = skills.StepDef{ID: "s" + string(rune('1'+i)), ToolName: r.ToolName, Description: r.ToolName + " 操作"}
	}
	s := skills.NewSkill("链路技能", "全能力链路习得", steps)
	s.Tags = []string{"e2e"}
	return s, nil
}

// TestE2E_AllCapabilities 核心能力整合验收（skills → a2a → studio）。
func TestE2E_AllCapabilities(t *testing.T) {
	ctx := context.Background()

	// 1. skills：技能习得 → 入库 → 匹配
	store := skills.NewStore()
	acq := skills.NewAcquisition(&allCapDistiller{})
	trajectory := skills.Trajectory{
		TaskDescription: "链路任务",
		Success:         true,
		Timestamp:       time.Now(),
		Records: []skills.ToolCallRecord{
			{ToolName: "query", Success: true, Duration: 10 * time.Millisecond},
			{ToolName: "fix", Success: true, Duration: 10 * time.Millisecond},
		},
	}
	acquired, err := acq.Acquire(ctx, trajectory)
	if err != nil {
		t.Fatalf("skills Acquire: %v", err)
	}
	acquired.Activate()
	store.Save(acquired)
	matcher := skills.NewMatcher(store, skills.MatcherConfig{HighThreshold: 0.3})
	if m := matcher.Match("链路技能"); m == nil {
		t.Fatal("skills 匹配失败（习得技能未生效）")
	}

	// 2. a2a：开放协议委托任务
	card := synth.OpenAgentCard{Name: "e2e-agent", Version: "2.0.0", URL: "http://e2e"}
	srv := synth.NewOpenInteropServer(card, synth.DefaultInteropConfig())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	client := synth.NewOpenInteropClient(ts.URL)
	discovered, err := client.FetchAgentCard(ctx)
	if err != nil || discovered.Name != "e2e-agent" {
		t.Fatalf("a2a 发现失败: %v", err)
	}
	task, err := client.SendTask(ctx, synth.NewTextMessage("user", "处理数据"))
	if err != nil || task.ID == "" {
		t.Fatalf("a2a 委托失败: %v", err)
	}

	// 3. studio：注入真实技能库 → 面板读到真实数据
	h := studio.NewStudioHandler(
		studio.WithSkills(studio.NewSkillServiceAdapter(store)),
	)
	sh := httptest.NewServer(h)
	defer sh.Close()

	checkJSON(t, sh.URL+"/api/v1/skills", "链路技能")

	t.Log("✅ 核心能力整合验收通过：skills → a2a → studio 全链路")
}

// checkJSON 请求 Studio 端点并断言响应体含关键字。
func checkJSON(t *testing.T, url, keyword string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("%s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), keyword) {
		t.Fatalf("%s 响应不含 %q: %s", url, keyword, body)
	}
}
