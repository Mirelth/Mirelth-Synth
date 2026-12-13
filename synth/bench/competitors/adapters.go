package competitors

import (
	"context"
	"fmt"
)

// AdapterSpec 描述一个竞品臂的接入规格。批准前仅是文档与占位实现，
// 代码中不得 import 对应框架（否则默认构建会因缺依赖失败，且违反
// AGENTS.md §2.1 白名单）。
type AdapterSpec struct {
	Name       string   `json:"name"`
	ImportPath string   `json:"import_path"`
	BuildTag   string   `json:"build_tag"`
	Requires   []string `json:"requires"`
	Approval   string   `json:"approval"`
	Status     string   `json:"status"`
	Steps      []string `json:"steps"`
}

// 审批口径：竞品框架不在 AGENTS.md §2.1 白名单内，须走 §2.2 审批流程。
const approvalClause = "AGENTS.md §2.2（白名单外依赖须维护者批准；本仓库默认构建不得引入）"

// AdapterSpecs 返回三条竞品臂的接入规格（只读文档数据，无副作用）。
func AdapterSpecs() []AdapterSpec {
	return []AdapterSpec{
		{
			Name:       "eino",
			ImportPath: "github.com/cloudwego/eino",
			BuildTag:   "bench_eino",
			Requires:   []string{"github.com/cloudwego/eino <approved-version>"},
			Approval:   approvalClause,
			Status:     "pending-approval",
			Steps: []string{
				"提交 PR，在描述中按 AGENTS.md §2.2 说明硬性需求与使用边界，取得维护者书面批准。",
				"批准后新增 synth/bench/competitors/eino_arm.go，首行 `//go:build bench_eino`。",
				"在 go.mod 增加 require（版本以批准记录为准），并同步 AGENTS.md §2.1 白名单条目。",
				"用框架原生 ReAct/ChatModel 构建与 Scenario 等价的 100 会话 × N 轮场景，实现 Framework。",
				"在 Builtin() 注册 NewEinoArm()，用 SYNTH_BENCH_WRITE_RESULTS=1 生成 competitors-eino.json。",
				"确保 `go test ./bench/competitors/...`（无 tag）仍只依赖标准库与已批准依赖。",
			},
		},
		{
			Name:       "adk-go",
			ImportPath: "google.golang.org/adk",
			BuildTag:   "bench_adk",
			Requires:   []string{"google.golang.org/adk <approved-version>"},
			Approval:   approvalClause,
			Status:     "pending-approval",
			Steps: []string{
				"提交 PR，按 AGENTS.md §2.2 说明硬性需求与使用边界，取得维护者书面批准。",
				"批准后新增 synth/bench/competitors/adk_arm.go，首行 `//go:build bench_adk`。",
				"在 go.mod 增加 require，并同步 AGENTS.md §2.1 白名单条目。",
				"用 ADK 的 Agent + Runner 驱动等价场景（100 并发会话、N 轮、Mock Model）。",
				"在 Builtin() 注册 NewADKArm()，生成 competitors-adk-go.json。",
				"验证无 tag 构建不受影响（`CGO_ENABLED=0 go build ./...`）。",
			},
		},
		{
			Name:       "genkit-go",
			ImportPath: "github.com/firebase/genkit/go",
			BuildTag:   "bench_genkit",
			Requires:   []string{"github.com/firebase/genkit/go <approved-version>"},
			Approval:   approvalClause,
			Status:     "pending-approval",
			Steps: []string{
				"提交 PR，按 AGENTS.md §2.2 说明硬性需求与使用边界，取得维护者书面批准。",
				"批准后新增 synth/bench/competitors/genkit_arm.go，首行 `//go:build bench_genkit`。",
				"在 go.mod 增加 require，并同步 AGENTS.md §2.1 白名单条目。",
				"用 Genkit 的 Flow/Generate 能力驱动等价场景，模型侧用本地 Mock。",
				"在 Builtin() 注册 NewGenkitArm()，生成 competitors-genkit-go.json。",
				"验证无 tag 构建与测试仍通过。",
			},
		},
	}
}

// UnavailableArm 是竞品臂的占位实现：名称与接入规格可见，Run 返回
// ErrNotApproved，杜绝未批准依赖进入默认构建。
type UnavailableArm struct {
	spec AdapterSpec
}

// NewUnavailableArm 用接入规格构造占位臂。
func NewUnavailableArm(spec AdapterSpec) *UnavailableArm {
	return &UnavailableArm{spec: spec}
}

// Name 返回竞品名称。
func (u *UnavailableArm) Name() string { return u.spec.Name }

// Spec 返回该臂的接入规格。
func (u *UnavailableArm) Spec() AdapterSpec { return u.spec }

// Run 始终失败：竞品臂在维护者批准前不可运行。
func (u *UnavailableArm) Run(_ context.Context, _ Scenario) (Result, error) {
	return Result{}, fmt.Errorf("%w: %s 臂需维护者批准后方可接入（见 ADAPTERS.md）", ErrNotApproved, u.spec.Name)
}
