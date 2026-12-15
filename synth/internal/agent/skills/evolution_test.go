package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEvolutionPipelineFullLifecycleAndSecurityGates(t *testing.T) {
	ctx := context.Background()
	store := NewStore()

	passGate := func(_ context.Context, _ *Skill) (EvalGateResult, error) {
		return EvalGateResult{Passed: true, PassRate: 0.95, BaselinePassRate: 0.90, Summary: "ok"}, nil
	}
	approve := func(_ context.Context, _ *EvolutionProposal) (string, error) {
		return "sec-reviewer", nil
	}

	pipe := NewEvolutionPipeline(passGate, approve)

	// 负向 1：无成功轨迹拒建
	if _, err := pipe.ProposeFromTraces("s", "desc", []SessionTrace{{SessionID: "t1", Success: false}}); err == nil {
		t.Fatal("无成功轨迹时应拒绝创建提案")
	}

	prop, err := pipe.ProposeFromTraces("sec-triage", "安全告警分诊", []SessionTrace{
		{SessionID: "s-bad", Task: "bad", Success: false},
		{SessionID: "s-ok", Task: "排查越权接口", ToolSequence: []string{"read_file", "grep"}, Success: true, Notes: "先查路由再查鉴权"},
	})
	if err != nil {
		t.Fatalf("ProposeFromTraces 失败: %v", err)
	}
	if prop.Status != ProposalPending || prop.Candidate.Status != SkillDraft {
		t.Fatalf("新提案必须为 pending+draft，实际 %s/%s", prop.Status, prop.Candidate.Status)
	}
	if len(store.ListActive()) != 0 {
		t.Fatal("提案阶段绝不能污染生产 Store")
	}

	// 负向 2：未过 EvalGate 直接发布必须被拒绝
	if _, err := pipe.ApproveAndPublish(ctx, prop.ID, store); err == nil {
		t.Fatal("未通过 EvalGate 时应拒绝发布")
	}

	// 运行 EvalGate
	gated, err := pipe.RunEvalGate(ctx, prop.ID)
	if err != nil {
		t.Fatalf("RunEvalGate 失败: %v", err)
	}
	if gated.Status != ProposalGatedPassed || gated.Candidate.Status != SkillVerified {
		t.Fatalf("过门状态异常: %s/%s", gated.Status, gated.Candidate.Status)
	}

	// 审批并发布
	published, err := pipe.ApproveAndPublish(ctx, prop.ID, store)
	if err != nil {
		t.Fatalf("ApproveAndPublish 失败: %v", err)
	}
	if published.Status != SkillActive {
		t.Fatalf("发布后状态应为 active，实际 %s", published.Status)
	}
	if len(store.ListActive()) != 1 {
		t.Fatalf("Store 应包含 1 个活跃技能，实际 %d", len(store.ListActive()))
	}

	// 导出 SKILL.md 并校验可重新解析
	dir := t.TempDir()
	outPath, err := pipe.ExportApprovedMarkdown(prop.ID, dir)
	if err != nil {
		t.Fatalf("ExportApprovedMarkdown 失败: %v", err)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("读取导出文件失败: %v", err)
	}
	reparsed, err := ParseSkillMarkdown(raw)
	if err != nil {
		t.Fatalf("导出的 SKILL.md 无法解析: %v", err)
	}
	if reparsed.Name != "sec-triage" || !strings.Contains(reparsed.Instructions, "排查越权接口") {
		t.Fatalf("导出内容不符合预期: %+v", reparsed)
	}
}

func TestEvolutionPipelineNegativeBranches(t *testing.T) {
	ctx := context.Background()
	store := NewStore()
	traces := []SessionTrace{{SessionID: "s1", Task: "audit", ToolSequence: []string{"grep"}, Success: true}}

	// 负向 3：EvalGate 检测到回归，禁止发布
	regPipe := NewEvolutionPipeline(
		func(_ context.Context, _ *Skill) (EvalGateResult, error) {
			return EvalGateResult{Passed: true, Regressed: true, PassRate: 0.7, BaselinePassRate: 0.9}, nil
		},
		func(_ context.Context, _ *EvolutionProposal) (string, error) { return "alice", nil },
	)
	p1, err := regPipe.ProposeFromTraces("reg-skill", "desc", traces)
	if err != nil {
		t.Fatal(err)
	}
	p1, err = regPipe.RunEvalGate(ctx, p1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p1.Status != ProposalGatedFailed {
		t.Fatalf("回归时应标记为 gated_failed，实际 %s", p1.Status)
	}
	if _, err := regPipe.ApproveAndPublish(ctx, p1.ID, store); err == nil {
		t.Fatal("gated_failed 不应允许发布")
	}

	// 负向 4：无 ApprovalFunc 或审批拒绝时 fail-closed
	noApprovePipe := NewEvolutionPipeline(
		func(_ context.Context, _ *Skill) (EvalGateResult, error) {
			return EvalGateResult{Passed: true, PassRate: 1.0}, nil
		},
		nil,
	)
	p2, _ := noApprovePipe.ProposeFromTraces("no-app", "desc", traces)
	_, _ = noApprovePipe.RunEvalGate(ctx, p2.ID)
	if _, err := noApprovePipe.ApproveAndPublish(ctx, p2.ID, store); err == nil {
		t.Fatal("未配置 ApprovalFunc 时应 fail-closed")
	}

	rejectPipe := NewEvolutionPipeline(
		func(_ context.Context, _ *Skill) (EvalGateResult, error) {
			return EvalGateResult{Passed: true, PassRate: 1.0}, nil
		},
		func(_ context.Context, _ *EvolutionProposal) (string, error) {
			return "", errors.New("denied by security")
		},
	)
	p3, _ := rejectPipe.ProposeFromTraces("rej-app", "desc", traces)
	_, _ = rejectPipe.RunEvalGate(ctx, p3.ID)
	if _, err := rejectPipe.ApproveAndPublish(ctx, p3.ID, store); err == nil {
		t.Fatal("审批拒绝时应返回错误")
	}
	if got, _ := rejectPipe.GetProposal(p3.ID); got.Status != ProposalRejected {
		t.Fatalf("审批拒绝后状态应为 rejected，实际 %s", got.Status)
	}

	// 负向 5：恶意名称路径穿越拒绝导出
	travPipe := NewEvolutionPipeline(
		func(_ context.Context, _ *Skill) (EvalGateResult, error) {
			return EvalGateResult{Passed: true, PassRate: 1.0}, nil
		},
		func(_ context.Context, _ *EvolutionProposal) (string, error) { return "admin", nil },
	)
	p4, _ := travPipe.ProposeFromTraces("../escape", "desc", traces)
	_, _ = travPipe.RunEvalGate(ctx, p4.ID)
	_, _ = travPipe.ApproveAndPublish(ctx, p4.ID, store)
	if _, err := travPipe.ExportApprovedMarkdown(p4.ID, filepath.Join(t.TempDir(), "skills")); err == nil {
		t.Fatal("包含路径穿越的技能名必须拒绝导出")
	}
}
