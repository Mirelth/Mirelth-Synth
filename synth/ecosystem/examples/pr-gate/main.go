// pr-gate — 代码安全与合规门禁单二进制（Synth v8 参考应用）。
//
// 设计要点：
//  1. 零依赖：仅使用 Go 标准库 + github.com/Mirelth/Mirelth-Synth/v9/synth/pkg 公共 API。
//  2. 四项确定性检查：go vet、go test、正则规则集、策略合规基线，全部本地执行，无网络。
//  3. 零凭据可跑：未配置模型时由确定性离线编排器依次驱动四个真实检查工具并给出判定。
//  4. CI 语义：退出码 0 通过 / 2 阻断 / 1 执行错误，可直接作为 PR 合并门禁。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg"
)

// 退出码语义固定，供 CI 直接消费。
const (
	exitOK          = 0
	exitError       = 1
	exitGateBlocked = 2
)

type gateOptions struct {
	Dir     string
	Policy  string
	Checks  string
	GoBin   string
	Timeout time.Duration
	FailOn  string
	JSON    bool

	OllamaModel string
	OllamaURL   string
	LLMAPIKey   string

	Output io.Writer

	// Provider 非空时覆盖模型选择（测试注入 MockLLM 用）。
	Provider     synth.Provider
	ProviderMode string
}

// buildGateAgent 为启用的检查项注册真实工具并组装门禁 Agent。
func buildGateAgent(provider synth.Provider, env *gateEnv, checks []string) (*synth.CapabilityAgent, error) {
	registry := synth.NewToolRegistry()
	for _, name := range checks {
		var tool synth.Tool
		switch name {
		case "vet":
			tool = newVetTool(env)
		case "test":
			tool = newTestTool(env)
		case "rules":
			tool = newCodeRulesTool(env)
		case "compliance":
			tool = newComplianceTool(env)
		default:
			return nil, fmt.Errorf("未知检查项 %q", name)
		}
		if err := registry.Register(tool); err != nil {
			return nil, fmt.Errorf("注册检查工具 %s 失败: %w", tool.Name(), err)
		}
	}

	agent, err := synth.NewAgent(
		"pr-gate",
		gateSystemPrompt,
		provider,
		synth.WithToolkit(registry),
		synth.WithMaxTurns(10),
	)
	if err != nil {
		return nil, fmt.Errorf("创建门禁 Agent 失败: %w", err)
	}
	return agent, nil
}

// runGate 执行一次完整门禁判定并写出报告。
func runGate(ctx context.Context, opts gateOptions) (*gateReport, error) {
	enabled, err := parseChecks(opts.Checks)
	if err != nil {
		return nil, err
	}

	absDir, err := filepath.Abs(opts.Dir)
	if err != nil {
		return nil, fmt.Errorf("解析目标目录失败: %w", err)
	}
	if info, statErr := os.Stat(absDir); statErr != nil || !info.IsDir() {
		return nil, fmt.Errorf("目标路径不是有效目录: %s", absDir)
	}

	pol, err := loadPolicy(opts.Policy, opts.FailOn)
	if err != nil {
		return nil, err
	}

	out := opts.Output
	if out == nil {
		out = io.Discard
	}

	runner := newGoRunner(opts.GoBin, absDir, opts.Timeout)
	env := &gateEnv{dir: absDir, policy: pol, runner: runner}

	provider, mode, err := selectGateProvider(opts, env, enabled)
	if err != nil {
		return nil, err
	}
	agent, err := buildGateAgent(provider, env, enabled)
	if err != nil {
		return nil, err
	}

	report := &gateReport{
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		TargetDir:     absDir,
		ProviderMode:  mode,
		PolicyVersion: pol.Version,
		FailOn:        pol.FailOn,
	}

	var contents []string
	var reportBuf strings.Builder
	prompt := "请对当前仓库执行 pr-gate 门禁检查：" + joinChecks(enabled) + "。"

	for ev, evErr := range agent.EventsSeq(ctx, synth.UserMessage(prompt)) {
		if evErr != nil {
			return nil, fmt.Errorf("门禁事件流异常: %w", evErr)
		}
		switch ev.Type {
		case synth.StreamEventToolResult:
			contents = append(contents, ev.Content)
		case synth.StreamEventError:
			report.Errors = append(report.Errors, strings.TrimSpace(ev.Content))
		case synth.StreamEventToken:
			reportBuf.WriteString(ev.Content)
		case synth.StreamEventComplete:
			if reportBuf.Len() == 0 && ev.Content != "" {
				reportBuf.WriteString(ev.Content)
			}
		}
	}

	checks, parseErrs := checksFromContents(contents)
	report.Checks = checks
	report.Errors = append(report.Errors, parseErrs...)

	executed := make(map[string]bool, len(checks))
	findings := make([]finding, 0, len(checks))
	for _, c := range checks {
		executed[c.Name] = true
		findings = append(findings, c.Findings...)
	}
	for _, name := range enabled {
		if !executed[name] {
			report.Errors = append(report.Errors, "缺少检查项输出: "+name)
		}
	}

	sortFindings(findings)
	report.Findings = findings
	report.Counts = countSeverities(findings)
	report.Blocked = shouldBlock(findings, pol.FailOn)

	switch {
	case len(report.Errors) > 0:
		report.Verdict = "error"
	case report.Blocked:
		report.Verdict = "blocked"
	default:
		report.Verdict = "pass"
	}

	if strings.TrimSpace(reportBuf.String()) == "" {
		reportBuf.WriteString(renderGateMarkdown(absDir, pol.Version, pol.FailOn, checks, report.Errors))
	}
	report.Report = strings.TrimSpace(reportBuf.String())

	if opts.JSON {
		jsonReport := *report
		jsonReport.Report = ""
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(jsonReport); err != nil {
			return nil, fmt.Errorf("写出 JSON 报告失败: %w", err)
		}
	} else {
		fmt.Fprintf(out, "%s\n", report.Report)
	}

	return report, nil
}

// gateExitCode 将报告映射为 CI 退出码：执行错误优先（1），其次门禁阻断（2）。
func gateExitCode(report *gateReport) int {
	if report == nil {
		return exitError
	}
	if len(report.Errors) > 0 {
		return exitError
	}
	if report.Blocked {
		return exitGateBlocked
	}
	return exitOK
}

func main() {
	var opts gateOptions
	flag.StringVar(&opts.Dir, "dir", ".", "待检查的仓库目录")
	flag.StringVar(&opts.Policy, "policy", "", "可选：门禁策略 JSON 文件路径（缺省使用内置策略）")
	flag.StringVar(&opts.Checks, "checks", strings.Join(supportedChecks, ","), "启用的检查项，逗号分隔：vet,test,rules,compliance")
	flag.StringVar(&opts.GoBin, "go-bin", "go", "Go 工具链可执行文件（PATH 查找或绝对路径）")
	flag.DurationVar(&opts.Timeout, "timeout", 180*time.Second, "单项 go 检查超时")
	flag.StringVar(&opts.FailOn, "fail-on", "", "覆盖策略阈值：high/medium/low/none（缺省沿用策略文件）")
	flag.BoolVar(&opts.JSON, "json", false, "以结构化 JSON 输出报告")
	flag.StringVar(&opts.OllamaModel, "ollama-model", "", "可选：使用本地 Ollama 模型编排门禁")
	flag.StringVar(&opts.OllamaURL, "ollama-url", "http://localhost:11434", "可选：Ollama 服务地址")
	flag.Parse()

	opts.Output = os.Stdout
	if opts.LLMAPIKey == "" {
		opts.LLMAPIKey = strings.TrimSpace(os.Getenv("SYNTH_LLM_API_KEY"))
	}

	report, err := runGate(context.Background(), opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pr-gate 门禁执行失败: %v\n", err)
		os.Exit(exitError)
	}

	for _, e := range report.Errors {
		fmt.Fprintf(os.Stderr, "pr-gate 采集告警: %s\n", e)
	}
	if report.Blocked {
		fmt.Fprintf(os.Stderr, "pr-gate 门禁阻断：存在 >= %s 级别的问题\n", report.FailOn)
	}

	os.Exit(gateExitCode(report))
}
