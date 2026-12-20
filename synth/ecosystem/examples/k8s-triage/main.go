// k8s-triage — 只读 Kubernetes 集群故障巡检单二进制（Synth v8 参考应用）。
//
// 设计要点：
//  1. 零依赖：仅使用 Go 标准库 + github.com/Mirelth/Mirelth-Synth/v9/synth/pkg 公共 API，
//     不引入 k8s.io/client-go 等第三方包；集群访问全部通过 os/exec 调用 kubectl。
//  2. 只读边界：子命令白名单 + 写操作参数黑名单 + argv 直exec（不经 shell），
//     任何 apply/delete/patch/exec/port-forward 等请求在调用 kubectl 前即被拒绝。
//  3. 零凭据可跑：未配置模型时使用确定性离线编排器驱动真实 kubectl 采样，
//     输出结构化诊断报告，适合内网/空气隔离环境与 CI。
//  4. CI 门禁：按 --fail-on 阈值返回退出码（0 通过 / 2 阻断 / 1 执行错误）。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"reflect"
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

const triageSystemPrompt = `你是 Kubernetes 集群故障巡检专家（k8s-triage），只拥有只读诊断能力。
请严格按顺序调用工具：
1. scan_node_health 检查节点 Ready 与压力条件；
2. scan_pod_failures 检查 CrashLoopBackOff/OOMKilled/ImagePullBackOff/高重启/未就绪；
3. scan_warning_events 聚合 Warning 事件；
4. 若需要定位单个对象，再调用 kubectl_readonly（只读白名单）。
禁止臆测：所有结论必须来自工具真实输出，并给出结构化 Markdown 诊断表格与处置建议。`

type triageOptions struct {
	Namespace string
	Kubectl   string
	Timeout   time.Duration
	FailOn    string
	JSON      bool

	OllamaModel string
	OllamaURL   string
	LLMAPIKey   string

	Output io.Writer

	// Provider 非空时覆盖模型选择（测试注入 MockLLM 用）。
	Provider     synth.Provider
	ProviderMode string
}

// triageReport 是一次巡检的机器可读结果。
type triageReport struct {
	GeneratedAt   string         `json:"generated_at"`
	ProviderMode  string         `json:"provider_mode"`
	Namespace     string         `json:"namespace"`
	Kubectl       string         `json:"kubectl"`
	ToolCalls     int            `json:"tool_calls"`
	Nodes         int            `json:"nodes"`
	ReadyNodes    int            `json:"ready_nodes"`
	Pods          int            `json:"pods"`
	ProblemPods   int            `json:"problem_pods"`
	WarningEvents int            `json:"warning_events"`
	Findings      []finding      `json:"findings"`
	Counts        severityCounts `json:"counts"`
	Errors        []string       `json:"errors,omitempty"`
	Gate          gateDecision   `json:"gate"`
	Report        string         `json:"report,omitempty"`
}

// toolOutput 记录一次工具结果及其失败标记（失败标记由框架事件 Data 提供）。
type toolOutput struct {
	content string
	isError bool
}

// toolResultIsError 读取事件 Data 中的工具失败标记。
// 事件 Data 是框架内部的 core.ToolResult（与 pkg.ToolResult 不是同一 Go 类型），
// 示例不允许 import internal/*，因此按框架稳定导出的 IsError 字段读取。
func toolResultIsError(data any) bool {
	if data == nil {
		return false
	}
	v := reflect.ValueOf(data)
	for v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return false
	}
	field := v.FieldByName("IsError")
	return field.IsValid() && field.Kind() == reflect.Bool && field.Bool()
}

// summarizeToolOutputs 归集本轮工具产物并区分成败：
//   - 所有 JSON 载荷都交给 snapshot 解析（scan_* 与 kubectl_readonly 统一带 source）；
//   - JSON 中的 error 字段计入采集错误；
//   - 失败且非 JSON 的文本同样计入采集错误；
//   - 成功的纯文本输出（非 JSON）属于正常查询结果，直接忽略，不算采集错误。
func summarizeToolOutputs(outputs []toolOutput) ([]string, []string) {
	contents := make([]string, 0, len(outputs))
	var errs []string
	for _, o := range outputs {
		contents = append(contents, o.content)

		var probe struct {
			Source string `json:"source"`
			Error  string `json:"error"`
		}
		if json.Unmarshal([]byte(o.content), &probe) != nil {
			if o.isError {
				errs = append(errs, "工具执行失败: "+truncateText([]byte(o.content), 200))
			}
			continue
		}
		if probe.Error != "" {
			label := probe.Source
			if label == "" {
				label = "tool"
			}
			errs = append(errs, label+": "+probe.Error)
		} else if o.isError {
			errs = append(errs, "工具执行失败: "+truncateText([]byte(o.content), 200))
		}
	}
	return contents, errs
}

// buildTriageAgent 组装只读巡检 Agent：4 个真实 kubectl 工具 + 指定 Provider。
func buildTriageAgent(opts triageOptions, runner *kubectlRunner, provider synth.Provider) (*synth.CapabilityAgent, error) {
	registry := synth.NewToolRegistry()
	registered := []synth.Tool{
		newScanNodeTool(runner),
		newScanPodTool(runner, opts.Namespace),
		newScanEventTool(runner, opts.Namespace),
		newReadOnlyKubectlTool(runner),
	}
	for _, tool := range registered {
		if err := registry.Register(tool); err != nil {
			return nil, fmt.Errorf("注册只读工具 %s 失败: %w", tool.Name(), err)
		}
	}

	agent, err := synth.NewAgent(
		"k8s-triage",
		triageSystemPrompt,
		provider,
		synth.WithToolkit(registry),
		synth.WithMaxTurns(8),
	)
	if err != nil {
		return nil, fmt.Errorf("创建巡检 Agent 失败: %w", err)
	}
	return agent, nil
}

// runTriage 执行一次完整巡检并写出报告。
func runTriage(ctx context.Context, opts triageOptions) (*triageReport, error) {
	failOn, err := normalizeFailOn(opts.FailOn)
	if err != nil {
		return nil, err
	}
	opts.FailOn = failOn

	out := opts.Output
	if out == nil {
		out = io.Discard
	}

	runner := newKubectlRunner(opts.Kubectl, opts.Timeout)
	provider, mode, err := selectTriageProvider(opts)
	if err != nil {
		return nil, err
	}

	agent, err := buildTriageAgent(opts, runner, provider)
	if err != nil {
		return nil, err
	}

	report := &triageReport{
		GeneratedAt:  time.Now().UTC().Format(time.RFC3339),
		ProviderMode: mode,
		Namespace:    opts.Namespace,
		Kubectl:      opts.Kubectl,
		Gate:         gateDecision{FailOn: failOn},
	}

	var outputs []toolOutput
	var reportBuf strings.Builder
	prompt := "请对当前集群执行一次只读故障巡检，并输出结构化诊断报告。"

	for ev, evErr := range agent.EventsSeq(ctx, synth.UserMessage(prompt)) {
		if evErr != nil {
			return nil, fmt.Errorf("巡检事件流异常: %w", evErr)
		}
		switch ev.Type {
		case synth.StreamEventToolCall:
			report.ToolCalls++
		case synth.StreamEventToolResult:
			outputs = append(outputs, toolOutput{content: ev.Content, isError: toolResultIsError(ev.Data)})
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

	contents, outputErrs := summarizeToolOutputs(outputs)
	report.Errors = append(report.Errors, outputErrs...)

	snap := snapshotFromOutputs(contents)
	report.Nodes = snap.Nodes.Nodes
	report.ReadyNodes = snap.Nodes.Ready
	report.Pods = snap.Pods.Pods
	report.ProblemPods = snap.Pods.ProblemPods
	report.WarningEvents = snap.Events.Warnings
	report.Findings = snap.findings()
	report.Counts = countSeverities(report.Findings)
	report.Gate.Blocked = shouldBlock(report.Findings, failOn)

	if strings.TrimSpace(reportBuf.String()) == "" {
		reportBuf.WriteString(renderTriageMarkdown(snap, opts.Namespace, opts.Kubectl))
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

// triageExitCode 将报告映射为 CI 退出码：采集失败优先返回 1，其次按门禁返回 2。
func triageExitCode(report *triageReport) int {
	if report == nil {
		return exitError
	}
	if len(report.Errors) > 0 {
		return exitError
	}
	if report.Gate.Blocked {
		return exitGateBlocked
	}
	return exitOK
}

func main() {
	var opts triageOptions
	flag.StringVar(&opts.Namespace, "namespace", "", "只巡检指定命名空间（留空表示全部命名空间）")
	flag.StringVar(&opts.Namespace, "n", "", "同 --namespace")
	flag.StringVar(&opts.Kubectl, "kubectl", "kubectl", "kubectl 可执行文件（PATH 查找或绝对路径）")
	flag.DurationVar(&opts.Timeout, "timeout", 30*time.Second, "单次 kubectl 调用超时")
	flag.StringVar(&opts.FailOn, "fail-on", severityHigh, "CI 门禁阈值：high/medium/low/none")
	flag.BoolVar(&opts.JSON, "json", false, "以结构化 JSON 输出诊断报告")
	flag.StringVar(&opts.OllamaModel, "ollama-model", "", "可选：使用本地 Ollama 模型编排巡检")
	flag.StringVar(&opts.OllamaURL, "ollama-url", "http://localhost:11434", "可选：Ollama 服务地址")
	flag.Parse()

	opts.Output = os.Stdout
	if opts.LLMAPIKey == "" {
		opts.LLMAPIKey = strings.TrimSpace(os.Getenv("SYNTH_LLM_API_KEY"))
	}

	report, err := runTriage(context.Background(), opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "k8s-triage 巡检失败: %v\n", err)
		os.Exit(exitError)
	}

	for _, e := range report.Errors {
		fmt.Fprintf(os.Stderr, "k8s-triage 采集告警: %s\n", e)
	}
	if report.Gate.Blocked {
		fmt.Fprintf(os.Stderr, "k8s-triage 门禁阻断：存在 >= %s 级别的故障特征\n", report.Gate.FailOn)
	}

	os.Exit(triageExitCode(report))
}
