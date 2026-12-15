package skills

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// SessionTrace 描述一次已完成会话的执行轨迹，用于离线提炼候选技能。
type SessionTrace struct {
	SessionID    string   `json:"session_id"`
	Task         string   `json:"task"`
	ToolSequence []string `json:"tool_sequence,omitempty"`
	Outcome      string   `json:"outcome,omitempty"`
	Success      bool     `json:"success"`
	Notes        string   `json:"notes,omitempty"`
}

// ProposalStatus 标识技能进化提案所处的审批门控状态。
type ProposalStatus string

const (
	// ProposalPending 刚从会话轨迹提取，尚未过评测门。
	ProposalPending ProposalStatus = "pending"
	// ProposalGatedPassed 已通过 EvalGate（无回归且达标），待人工/签名审批。
	ProposalGatedPassed ProposalStatus = "gated_passed"
	// ProposalGatedFailed 未通过 EvalGate，禁止发布。
	ProposalGatedFailed ProposalStatus = "gated_failed"
	// ProposalApproved 已通过双门（EvalGate + 审批）并激活发布。
	ProposalApproved ProposalStatus = "approved"
	// ProposalRejected 被审批拒绝，禁止发布。
	ProposalRejected ProposalStatus = "rejected"
)

// EvalGateResult 评测门控输出。
type EvalGateResult struct {
	Passed           bool    `json:"passed"`
	PassRate         float64 `json:"pass_rate"`
	BaselinePassRate float64 `json:"baseline_pass_rate,omitempty"`
	Regressed        bool    `json:"regressed"`
	Summary          string  `json:"summary,omitempty"`
}

// EvalGateFunc 由外部评测器（如 synth/pkg/eval.SuiteRunner）注入的回归质量门。
type EvalGateFunc func(ctx context.Context, candidate *Skill) (EvalGateResult, error)

// ApprovalFunc 由调用方注入的人工/签名审批回调（fail-closed：为空或返回 error 即拒绝发布）。
type ApprovalFunc func(ctx context.Context, proposal *EvolutionProposal) (approver string, err error)

// EvolutionProposal 描述一份受控技能进化提案（Draft SKILL.md + 评测门结果 + 审批记录）。
type EvolutionProposal struct {
	ID           string          `json:"id"`
	Candidate    *Skill          `json:"candidate"`
	Markdown     string          `json:"markdown"`
	SourceTraces []string        `json:"source_traces,omitempty"`
	GateResult   *EvalGateResult `json:"gate_result,omitempty"`
	Status       ProposalStatus  `json:"status"`
	ApprovedBy   string          `json:"approved_by,omitempty"`
	ApprovedAt   time.Time       `json:"approved_at,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
}

// EvolutionPipeline 实现受控技能自进化流水线：
// SessionTrace -> Draft SKILL.md -> EvalGate 回归门 -> 显式审批 -> 激活发布。
// 遵循 fail-closed 原则：绝不允许跳过评测门或审批直接修改生产技能库。
type EvolutionPipeline struct {
	mu        sync.RWMutex
	gate      EvalGateFunc
	approver  ApprovalFunc
	proposals map[string]*EvolutionProposal
}

// NewEvolutionPipeline 创建受控自进化流水线。
func NewEvolutionPipeline(gate EvalGateFunc, approver ApprovalFunc) *EvolutionPipeline {
	return &EvolutionPipeline{
		gate:      gate,
		approver:  approver,
		proposals: make(map[string]*EvolutionProposal),
	}
}

// ProposeFromTraces 从成功会话轨迹中提炼候选 SKILL.md 提案。
// 生成的技能强制为 SkillDraft，且绝不直接写入生产 Store。
func (p *EvolutionPipeline) ProposeFromTraces(name, description string, traces []SessionTrace) (*EvolutionProposal, error) {
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if name == "" || description == "" {
		return nil, errors.New("skills/evolution: 技能 name 与 description 均不能为空")
	}

	var successful []SessionTrace
	for _, tr := range traces {
		if tr.Success {
			successful = append(successful, tr)
		}
	}
	if len(successful) == 0 {
		return nil, errors.New("skills/evolution: 至少需要 1 条成功会话轨迹才能生成提案")
	}

	toolSeen := make(map[string]struct{})
	var allowedTools []string
	var steps []StepDef
	var sourceIDs []string
	var instrBuilder strings.Builder
	instrBuilder.WriteString("## 从已验证会话提炼的操作指引\n\n")

	for i, tr := range successful {
		if tr.SessionID != "" {
			sourceIDs = append(sourceIDs, tr.SessionID)
		}
		fmt.Fprintf(&instrBuilder, "- 场景 %d：%s", i+1, strings.TrimSpace(tr.Task))
		if tr.Notes != "" {
			fmt.Fprintf(&instrBuilder, "（备注：%s）", strings.TrimSpace(tr.Notes))
		}
		instrBuilder.WriteByte('\n')
		for _, tool := range tr.ToolSequence {
			tool = strings.TrimSpace(tool)
			if tool == "" {
				continue
			}
			if _, ok := toolSeen[tool]; !ok {
				toolSeen[tool] = struct{}{}
				allowedTools = append(allowedTools, tool)
				steps = append(steps, StepDef{
					ID:          fmt.Sprintf("step-%d", len(steps)+1),
					ToolName:    tool,
					Description: fmt.Sprintf("执行 %s", tool),
				})
			}
		}
	}

	candidate := NewSkill(name, description, steps)
	candidate.ID = deterministicSkillID(name)
	candidate.Status = SkillDraft // 强制草稿状态，禁止未审批生效
	candidate.Tags = []string{name}
	candidate.AllowedTools = allowedTools
	candidate.Instructions = strings.TrimSpace(instrBuilder.String())

	prop := &EvolutionProposal{
		ID:           generateProposalID(),
		Candidate:    candidate,
		Markdown:     RenderSkillMarkdown(candidate),
		SourceTraces: sourceIDs,
		Status:       ProposalPending,
		CreatedAt:    time.Now(),
	}

	p.mu.Lock()
	p.proposals[prop.ID] = prop
	p.mu.Unlock()

	return cloneProposal(prop), nil
}

// RunEvalGate 对指定提案执行回归评测门控（fail-closed：未配置 gate 直接报错）。
func (p *EvolutionPipeline) RunEvalGate(ctx context.Context, proposalID string) (*EvolutionProposal, error) {
	p.mu.RLock()
	gate := p.gate
	prop, ok := p.proposals[proposalID]
	if !ok {
		p.mu.RUnlock()
		return nil, fmt.Errorf("skills/evolution: 提案 %q 不存在", proposalID)
	}
	candidateCopy := *prop.Candidate
	p.mu.RUnlock()

	if gate == nil {
		return nil, errors.New("skills/evolution: 未配置 EvalGateFunc，拒绝跳过质量门（fail-closed）")
	}

	res, err := gate(ctx, &candidateCopy)
	if err != nil {
		return nil, fmt.Errorf("skills/evolution: 执行 EvalGate 失败: %w", err)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	prop = p.proposals[proposalID]
	resCopy := res
	prop.GateResult = &resCopy
	if res.Passed && !res.Regressed {
		prop.Status = ProposalGatedPassed
		prop.Candidate.Status = SkillVerified
	} else {
		prop.Status = ProposalGatedFailed
	}
	prop.Markdown = RenderSkillMarkdown(prop.Candidate)
	return cloneProposal(prop), nil
}

// ApproveAndPublish 双门强制校验（EvalGatePassed + 非空 ApprovalFunc 通过）后激活技能并写入 Store。
func (p *EvolutionPipeline) ApproveAndPublish(ctx context.Context, proposalID string, store *Store) (*Skill, error) {
	if store == nil {
		return nil, errors.New("skills/evolution: 目标 Store 不能为空")
	}

	p.mu.RLock()
	approver := p.approver
	prop, ok := p.proposals[proposalID]
	if !ok {
		p.mu.RUnlock()
		return nil, fmt.Errorf("skills/evolution: 提案 %q 不存在", proposalID)
	}
	status := prop.Status
	snapshot := cloneProposal(prop)
	p.mu.RUnlock()

	if status != ProposalGatedPassed {
		return nil, fmt.Errorf("skills/evolution: 提案 %q 当前状态为 %s，必须先通过 EvalGate", proposalID, status)
	}
	if approver == nil {
		return nil, errors.New("skills/evolution: 未配置 ApprovalFunc，拒绝无审批发布（fail-closed）")
	}

	approverName, err := approver(ctx, snapshot)
	if err != nil || strings.TrimSpace(approverName) == "" {
		p.mu.Lock()
		p.proposals[proposalID].Status = ProposalRejected
		p.mu.Unlock()
		if err != nil {
			return nil, fmt.Errorf("skills/evolution: 审批拒绝: %w", err)
		}
		return nil, errors.New("skills/evolution: 审批人标识为空，拒绝发布（fail-closed）")
	}

	p.mu.Lock()
	prop = p.proposals[proposalID]
	prop.Candidate.Activate()
	prop.Status = ProposalApproved
	prop.ApprovedBy = strings.TrimSpace(approverName)
	prop.ApprovedAt = time.Now()
	prop.Markdown = RenderSkillMarkdown(prop.Candidate)
	published := *prop.Candidate
	p.mu.Unlock()

	store.Save(&published)
	return &published, nil
}

// ExportApprovedMarkdown 将已审批提案导出为 <baseDir>/<safeName>/SKILL.md，严格防护路径穿越。
func (p *EvolutionPipeline) ExportApprovedMarkdown(proposalID, baseDir string) (string, error) {
	p.mu.RLock()
	prop, ok := p.proposals[proposalID]
	if !ok {
		p.mu.RUnlock()
		return "", fmt.Errorf("skills/evolution: 提案 %q 不存在", proposalID)
	}
	status := prop.Status
	name := prop.Candidate.Name
	markdown := prop.Markdown
	p.mu.RUnlock()

	if status != ProposalApproved {
		return "", fmt.Errorf("skills/evolution: 仅允许导出已审批提案，当前状态=%s", status)
	}
	if err := validateSafeSkillDirName(name); err != nil {
		return "", err
	}

	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	targetDir := filepath.Join(absBase, name)
	rel, err := filepath.Rel(absBase, targetDir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", fmt.Errorf("skills/evolution: 非法导出路径 %q", targetDir)
	}

	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		return "", err
	}
	outPath := filepath.Join(targetDir, SkillMarkdownFilename)
	if err := os.WriteFile(outPath, []byte(markdown), 0o600); err != nil {
		return "", err
	}
	return outPath, nil
}

// GetProposal 查询提案副本。
func (p *EvolutionPipeline) GetProposal(proposalID string) (*EvolutionProposal, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	prop, ok := p.proposals[proposalID]
	if !ok {
		return nil, false
	}
	return cloneProposal(prop), true
}

func validateSafeSkillDirName(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("skills/evolution: 非法技能目录名 %q", name)
	}
	if strings.Contains(name, "..") || strings.ContainsAny(name, `/\:`) {
		return fmt.Errorf("skills/evolution: 技能目录名包含非法路径字符 %q", name)
	}
	return nil
}

func cloneProposal(p *EvolutionProposal) *EvolutionProposal {
	cp := *p
	if p.Candidate != nil {
		sk := *p.Candidate
		cp.Candidate = &sk
	}
	if p.GateResult != nil {
		gr := *p.GateResult
		cp.GateResult = &gr
	}
	if len(p.SourceTraces) > 0 {
		cp.SourceTraces = append([]string(nil), p.SourceTraces...)
	}
	return &cp
}

func generateProposalID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "prop-" + hex.EncodeToString(b)
}
