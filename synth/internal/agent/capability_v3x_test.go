package agent

// v3.4 技能能力接通验证：证明 CapabilityAgent 真正实现 SkillsCapable 接口。

import (
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/skills"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/llm"
)

func TestCapabilityAgent_ImplementsSkillsCapable(t *testing.T) {
	a, _ := NewAgent("t", "", llm.NewMockLLM(t), WithMaxTurns(1))
	store := skills.NewStore()
	matcher := skills.NewMatcher(store, skills.MatcherConfig{})
	cap := a.WithSkills(store, matcher)
	var _ SkillsCapable = cap
	if c, ok := any(cap).(SkillsCapable); !ok || c.GetSkillStore() != store || c.GetSkillMatcher() != matcher {
		t.Error("SkillsCapable 未接通")
	}
}

func TestNewAgent_WiresSkillsFromConfig(t *testing.T) {
	store := skills.NewStore()
	matcher := skills.NewMatcher(store, skills.MatcherConfig{})

	a, err := NewAgent("t", "", llm.NewMockLLM(t),
		WithMaxTurns(1),
		WithSkills(SkillsConfig{Store: store, Matcher: matcher}),
	)
	if err != nil {
		t.Fatalf("NewAgent: %v", err)
	}
	if a.GetSkillStore() != store || a.GetSkillMatcher() != matcher {
		t.Error("config.Skills 未接通到 CapabilityAgent")
	}
}

func TestCapabilityAgent_SkillsAbsentByDefault(t *testing.T) {
	a, _ := NewAgent("t", "", llm.NewMockLLM(t), WithMaxTurns(1))
	if a.GetSkillStore() != nil {
		t.Error("未注入时 skills 应为 nil")
	}
}
