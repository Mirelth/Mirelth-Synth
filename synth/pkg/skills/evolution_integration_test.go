package skills_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/eval"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/skills"
)

// TestSkillEvolutionEndToEndWithEvalGate 端到端串联 pkg/skills + pkg/eval 回归门控 + 审批发布 + Matcher 命中。
func TestSkillEvolutionEndToEndWithEvalGate(t *testing.T) {
	ctx := context.Background()
	store := skills.NewStore()

	evalSet := &eval.EvalSet{
		Name:        "skill-gate",
		MinPassRate: 1.0,
		Cases: []eval.EvalCase{
			{
				ID:               "check-audit",
				Input:            "请执行安全审计",
				ExpectedContains: []string{"audit-ok"},
			},
		},
	}

	gateFn := func(ctx context.Context, candidate *skills.Skill) (skills.EvalGateResult, error) {
		target := eval.TargetFunc(func(_ context.Context, _ string) (eval.Output, error) {
			if strings.Contains(candidate.Instructions, "检查越权") {
				return eval.Output{Content: "audit-ok"}, nil
			}
			return eval.Output{Content: "missing-guidance"}, nil
		})
		rep, err := eval.NewSuiteRunner().Run(ctx, target, evalSet)
		if err != nil {
			return skills.EvalGateResult{}, err
		}
		return skills.EvalGateResult{
			Passed:   rep.PassRate >= evalSet.MinPassRate,
			PassRate: rep.PassRate,
			Summary:  "driven by pkg/eval",
		}, nil
	}

	approveFn := func(_ context.Context, _ *skills.EvolutionProposal) (string, error) {
		return "maintainer@synth", nil
	}

	pipe := skills.NewEvolutionPipeline(gateFn, approveFn)
	prop, err := pipe.ProposeFromTraces("安全审计", "安全审计 检查 越权", []skills.SessionTrace{
		{SessionID: "sess-1", Task: "检查越权漏洞", ToolSequence: []string{"read_file", "grep"}, Success: true},
	})
	if err != nil {
		t.Fatalf("ProposeFromTraces 失败: %v", err)
	}

	gated, err := pipe.RunEvalGate(ctx, prop.ID)
	if err != nil {
		t.Fatalf("RunEvalGate 失败: %v", err)
	}
	if gated.Status != skills.ProposalGatedPassed {
		t.Fatalf("期望过门，实际 %s", gated.Status)
	}

	sk, err := pipe.ApproveAndPublish(ctx, prop.ID, store)
	if err != nil {
		t.Fatalf("ApproveAndPublish 失败: %v", err)
	}
	if sk.Status != skills.StatusActive {
		t.Fatalf("发布后应激活，实际 %s", sk.Status)
	}

	matcher := skills.NewMatcher(store, skills.MatcherConfig{})
	if hit := matcher.Match("请执行安全审计"); hit == nil || hit.Skill.Name != "安全审计" {
		t.Fatalf("激活后的技能应可被匹配命中，实际 %+v", hit)
	}
}
