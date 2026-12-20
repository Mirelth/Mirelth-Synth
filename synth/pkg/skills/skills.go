// Package skills 提供标准 SKILL.md 加载、技能匹配与受控自进化流水线公共 API。
//
// Stability: Experimental — P0/P2 新增独立技能子包，零重依赖（仅依赖标准库与内部 agent/skills）。
package skills

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent"
	internal "github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent/skills"
)

// Skill 可复用的多步骤/指令技能抽象。
type Skill = internal.Skill

// Status 技能生命周期状态。
type Status = internal.SkillStatus

// StepDef 技能中的单个步骤定义。
type StepDef = internal.StepDef

// Store 技能存储库。
type Store = internal.Store

// Matcher 技能匹配器。
type Matcher = internal.Matcher

// MatcherConfig 技能匹配器配置。
type MatcherConfig = internal.MatcherConfig

// Config Agent 技能能力配置。
type Config = agent.SkillsConfig

// SessionTrace 已完成会话轨迹，用于离线提炼候选技能。
type SessionTrace = internal.SessionTrace

// ProposalStatus 技能进化提案状态。
type ProposalStatus = internal.ProposalStatus

// EvalGateResult 技能进化回归评测门结果。
type EvalGateResult = internal.EvalGateResult

// EvalGateFunc 技能进化回归评测门回调（可接入 synth/pkg/eval.SuiteRunner）。
type EvalGateFunc = internal.EvalGateFunc

// ApprovalFunc 技能进化人工/签名审批回调（fail-closed）。
type ApprovalFunc = internal.ApprovalFunc

// EvolutionProposal 技能进化提案（Draft SKILL.md + 评测结果 + 审批记录）。
type EvolutionProposal = internal.EvolutionProposal

// EvolutionPipeline 受控技能自进化流水线。
type EvolutionPipeline = internal.EvolutionPipeline

const (
	StatusDraft      = internal.SkillDraft
	StatusVerified   = internal.SkillVerified
	StatusActive     = internal.SkillActive
	StatusDeprecated = internal.SkillDeprecated

	ProposalPending     = internal.ProposalPending
	ProposalGatedPassed = internal.ProposalGatedPassed
	ProposalGatedFailed = internal.ProposalGatedFailed
	ProposalApproved    = internal.ProposalApproved
	ProposalRejected    = internal.ProposalRejected
)

var (
	// NewSkill 创建技能定义。
	NewSkill = internal.NewSkill
	// NewStore 创建技能存储库。
	NewStore = internal.NewStore
	// NewMatcher 创建技能匹配器。
	NewMatcher = internal.NewMatcher
	// WithSkills 为 Agent 注入技能库与匹配器。
	WithSkills = agent.WithSkills

	// ParseMarkdown 解析标准 SKILL.md（YAML frontmatter + Markdown 正文）。
	ParseMarkdown = internal.ParseSkillMarkdown
	// RenderMarkdown 将 Skill 渲染为标准 SKILL.md。
	RenderMarkdown = internal.RenderSkillMarkdown
	// LoadFromFS 从 fs.FS（含 embed.FS / os.DirFS）递归加载 SKILL.md。
	LoadFromFS = internal.LoadSkillsFromFS
	// LoadDir 从本地目录递归加载 SKILL.md。
	LoadDir = internal.LoadSkillsDir
	// LoadIntoStore 从 fs.FS 加载 SKILL.md 并注册到 Store。
	LoadIntoStore = internal.LoadSkillsIntoStore

	// NewEvolutionPipeline 创建受控技能自进化流水线。
	NewEvolutionPipeline = internal.NewEvolutionPipeline
)
