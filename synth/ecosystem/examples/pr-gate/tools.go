package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg"
)

// rawOutputLimit 限制回传给 Agent 的原始工具链输出长度。
const rawOutputLimit = 8 * 1024

// gateEnv 是四个门禁工具共享的执行环境。
type gateEnv struct {
	dir    string
	policy policy
	runner *goRunner
}

func marshalCheck(res checkResult) *synth.ToolResult {
	payload, _ := json.Marshal(res)
	if res.Error != "" {
		return synth.NewToolErrorResult(string(payload))
	}
	return synth.NewToolResult(string(payload))
}

func checkErrorResult(name string, err error) *synth.ToolResult {
	return marshalCheck(checkResult{Name: name, Passed: false, Summary: "检查执行失败", Error: err.Error()})
}

// runGoCheck 执行 go vet / go test。
// 进程已运行但非零退出 = 检查未通过（高危违规）；
// 工具链缺失 / 启动失败 / 超时 / 取消 = 执行错误，交由 checkErrorResult 走退出码 1。
func runGoCheck(ctx context.Context, env *gateEnv, name, ruleID string, args ...string) (checkResult, error) {
	res := checkResult{Name: name}
	out, err := env.runner.run(ctx, args...)
	switch {
	case err == nil:
		res.Passed = true
		res.Summary = fmt.Sprintf("go %s 通过", name)
		res.Output = truncatedOutput(out, rawOutputLimit)
		return res, nil
	case isExecutionFailure(err):
		return res, err
	default:
		res.Passed = false
		res.Summary = fmt.Sprintf("go %s 未通过", name)
		res.Output = truncatedOutput(out, rawOutputLimit)
		res.Findings = []finding{{
			RuleID:   ruleID,
			Severity: severityHigh,
			Summary:  fmt.Sprintf("go %s 未通过", name),
			Evidence: truncatedOutput(out, 400),
		}}
		return res, nil
	}
}

// isExecutionFailure 区分“检查未能执行”与“检查未通过”。
// 只有进程确实启动并返回非零退出码才属于违规；其余（找不到工具链、
// 无法启动、超时、被取消）都是执行错误，必须走退出码 1 而非阻断。
func isExecutionFailure(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var exitErr *exec.ExitError
	return !errors.As(err, &exitErr)
}

// ===== 工具 1：run_go_vet =====

type vetTool struct{ env *gateEnv }

var _ synth.Tool = (*vetTool)(nil)

func newVetTool(env *gateEnv) *vetTool { return &vetTool{env: env} }

func (t *vetTool) Name() string { return "run_go_vet" }
func (t *vetTool) Description() string {
	return "在目标目录执行 go vet ./...，未通过时产出高危阻断结论"
}
func (t *vetTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (t *vetTool) Execute(ctx context.Context, _ json.RawMessage) (*synth.ToolResult, error) {
	res, err := runGoCheck(ctx, t.env, "vet", "PG-VET-001", "vet", "./...")
	if err != nil {
		return checkErrorResult("vet", err), nil
	}
	return marshalCheck(res), nil
}

// ===== 工具 2：run_go_test =====

type testTool struct{ env *gateEnv }

var _ synth.Tool = (*testTool)(nil)

func newTestTool(env *gateEnv) *testTool { return &testTool{env: env} }

func (t *testTool) Name() string { return "run_go_test" }
func (t *testTool) Description() string {
	return "在目标目录执行 go test -count=1 ./...，未通过时产出高危阻断结论"
}
func (t *testTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (t *testTool) Execute(ctx context.Context, _ json.RawMessage) (*synth.ToolResult, error) {
	res, err := runGoCheck(ctx, t.env, "test", "PG-TEST-001", "test", "-count=1", "./...")
	if err != nil {
		return checkErrorResult("test", err), nil
	}
	return marshalCheck(res), nil
}

// ===== 工具 3：scan_code_rules =====

type codeRulesTool struct{ env *gateEnv }

var _ synth.Tool = (*codeRulesTool)(nil)

func newCodeRulesTool(env *gateEnv) *codeRulesTool { return &codeRulesTool{env: env} }

func (t *codeRulesTool) Name() string { return "scan_code_rules" }
func (t *codeRulesTool) Description() string {
	return "基于确定性规则集扫描硬编码凭据、私钥、禁用 TLS 校验、弱哈希、shell -c 等安全问题"
}
func (t *codeRulesTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (t *codeRulesTool) Execute(_ context.Context, _ json.RawMessage) (*synth.ToolResult, error) {
	findings, err := scanCodeRules(t.env.dir, t.env.policy.MaxFileBytes)
	if err != nil {
		return checkErrorResult("rules", err), nil
	}
	res := checkResult{
		Name:     "rules",
		Passed:   len(findings) == 0,
		Summary:  fmt.Sprintf("规则集命中 %d 项", len(findings)),
		Findings: findings,
	}
	return marshalCheck(res), nil
}

// ===== 工具 4：check_compliance =====

type complianceTool struct{ env *gateEnv }

var _ synth.Tool = (*complianceTool)(nil)

func newComplianceTool(env *gateEnv) *complianceTool { return &complianceTool{env: env} }

func (t *complianceTool) Name() string { return "check_compliance" }
func (t *complianceTool) Description() string {
	return "校验策略合规基线：必需文件、禁止依赖模块、敏感文件扩展名与 go.mod 存在性"
}
func (t *complianceTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (t *complianceTool) Execute(_ context.Context, _ json.RawMessage) (*synth.ToolResult, error) {
	findings, err := checkCompliance(t.env.dir, t.env.policy)
	if err != nil {
		return checkErrorResult("compliance", err), nil
	}
	res := checkResult{
		Name:     "compliance",
		Passed:   len(findings) == 0,
		Summary:  fmt.Sprintf("合规基线命中 %d 项", len(findings)),
		Findings: findings,
	}
	return marshalCheck(res), nil
}

// gateSystemPrompt 约束模型只能依据真实检查输出下判定。
const gateSystemPrompt = `你是 DevSecOps 代码门禁专家（pr-gate），只拥有本地 Go 工具链与确定性规则集能力。
请严格按顺序调用已注册的检查工具（run_go_vet / run_go_test / scan_code_rules / check_compliance），
然后依据真实输出给出通过/阻断判定：任何高危结论都必须阻断合并。
禁止臆测：所有结论必须引用工具输出。`

func joinChecks(checks []string) string { return strings.Join(checks, ", ") }
