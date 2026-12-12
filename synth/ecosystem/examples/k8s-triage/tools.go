package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg"
)

// agentToolOutputLimit 限制回传给 Agent 的原始文本长度，避免大日志撑爆上下文。
const agentToolOutputLimit = 32 * 1024

// namespaceSelector 生成命名空间选择参数：空表示全集群只读采样。
func namespaceSelector(namespace string) []string {
	if strings.TrimSpace(namespace) == "" {
		return []string{"--all-namespaces"}
	}
	return []string{"-n", namespace}
}

// scanErrorResult 返回可解析的错误载荷：Agent 能看到 IsError，
// 巡检编排侧也能按 source 归集采集失败（fail-closed）。
func scanErrorResult(tool, source string, err error) *synth.ToolResult {
	payload, _ := json.Marshal(map[string]string{
		"source": source,
		"tool":   tool,
		"error":  err.Error(),
	})
	return synth.NewToolErrorResult(string(payload))
}

func truncateText(raw []byte, limit int) string {
	s := string(raw)
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "\n…（输出已截断）"
}

// ===== 工具 1：节点健康 scan_node_health =====

type scanNodeTool struct {
	runner *kubectlRunner
}

var _ synth.Tool = (*scanNodeTool)(nil)

func newScanNodeTool(runner *kubectlRunner) *scanNodeTool {
	return &scanNodeTool{runner: runner}
}

func (t *scanNodeTool) Name() string { return "scan_node_health" }
func (t *scanNodeTool) Description() string {
	return "只读采集集群节点列表并检查 Ready/MemoryPressure/DiskPressure 等故障信号"
}
func (t *scanNodeTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (t *scanNodeTool) Execute(ctx context.Context, _ json.RawMessage) (*synth.ToolResult, error) {
	raw, err := t.runner.runReadOnly(ctx, "get", "nodes", "-o", "json")
	if err != nil {
		return scanErrorResult(t.Name(), "nodes", err), nil
	}
	var list k8sNodeList
	if err := json.Unmarshal(raw, &list); err != nil {
		return scanErrorResult(t.Name(), "nodes", fmt.Errorf("解析节点 JSON 失败: %w", err)), nil
	}

	scan := nodeScan{
		Source:   "nodes",
		Nodes:    len(list.Items),
		Ready:    countReadyNodes(list),
		Findings: analyzeNodes(list),
	}
	payload, _ := json.Marshal(scan)
	return synth.NewToolResult(string(payload)), nil
}

func countReadyNodes(list k8sNodeList) int {
	ready := 0
	for _, node := range list.Items {
		for _, cond := range node.Status.Conditions {
			if cond.Type == "Ready" && cond.Status == "True" {
				ready++
				break
			}
		}
	}
	return ready
}

// ===== 工具 2：Pod 故障 scan_pod_failures =====

type scanPodTool struct {
	runner    *kubectlRunner
	namespace string
}

var _ synth.Tool = (*scanPodTool)(nil)

func newScanPodTool(runner *kubectlRunner, namespace string) *scanPodTool {
	return &scanPodTool{runner: runner, namespace: namespace}
}

func (t *scanPodTool) Name() string { return "scan_pod_failures" }
func (t *scanPodTool) Description() string {
	return "只读采集 Pod 列表并检查 CrashLoopBackOff、OOMKilled、ImagePullBackOff、高重启与未就绪"
}
func (t *scanPodTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (t *scanPodTool) Execute(ctx context.Context, _ json.RawMessage) (*synth.ToolResult, error) {
	args := append([]string{"pods"}, namespaceSelector(t.namespace)...)
	args = append(args, "-o", "json")

	raw, err := t.runner.runReadOnly(ctx, "get", args...)
	if err != nil {
		return scanErrorResult(t.Name(), "pods", err), nil
	}
	var list k8sPodList
	if err := json.Unmarshal(raw, &list); err != nil {
		return scanErrorResult(t.Name(), "pods", fmt.Errorf("解析 Pod JSON 失败: %w", err)), nil
	}

	findings := analyzePods(list)
	problem := make(map[string]bool)
	for _, f := range findings {
		if f.Kind == "Pod" {
			problem[f.Namespace+"/"+f.Name] = true
		}
	}
	scan := podScan{
		Source:      "pods",
		Pods:        len(list.Items),
		ProblemPods: len(problem),
		Findings:    findings,
	}
	payload, _ := json.Marshal(scan)
	return synth.NewToolResult(string(payload)), nil
}

// ===== 工具 3：Warning 事件 scan_warning_events =====

type scanEventTool struct {
	runner    *kubectlRunner
	namespace string
}

var _ synth.Tool = (*scanEventTool)(nil)

func newScanEventTool(runner *kubectlRunner, namespace string) *scanEventTool {
	return &scanEventTool{runner: runner, namespace: namespace}
}

func (t *scanEventTool) Name() string { return "scan_warning_events" }
func (t *scanEventTool) Description() string {
	return "只读采集集群事件并按命名空间/原因聚合 Warning 事件，识别事件风暴"
}
func (t *scanEventTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (t *scanEventTool) Execute(ctx context.Context, _ json.RawMessage) (*synth.ToolResult, error) {
	args := append([]string{"events"}, namespaceSelector(t.namespace)...)
	args = append(args, "-o", "json")

	raw, err := t.runner.runReadOnly(ctx, "get", args...)
	if err != nil {
		return scanErrorResult(t.Name(), "events", err), nil
	}
	var list k8sEventList
	if err := json.Unmarshal(raw, &list); err != nil {
		return scanErrorResult(t.Name(), "events", fmt.Errorf("解析事件 JSON 失败: %w", err)), nil
	}

	warnings := 0
	for _, ev := range list.Items {
		if ev.Type == "Warning" {
			warnings++
		}
	}
	scan := eventScan{
		Source:   "events",
		Warnings: warnings,
		Findings: analyzeEvents(list),
	}
	payload, _ := json.Marshal(scan)
	return synth.NewToolResult(string(payload)), nil
}

// readOnlyKubectlOutput 是 kubectl_readonly 的统一 JSON 信封。
// 统一 JSON 输出让报告生成循环可以严格校验载荷，不必猜测纯文本是否为错误；
// 成功与失败都带 source=adhoc，失败时带 error 字段。
type readOnlyKubectlOutput struct {
	Source    string `json:"source"`
	Verb      string `json:"verb"`
	Resource  string `json:"resource,omitempty"`
	Name      string `json:"name,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Output    string `json:"output,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"error,omitempty"`
}

// readOnlyErrorResult 返回带 source 的失败信封，便于报告层归集采集错误。
func readOnlyErrorResult(verb string, err error) *synth.ToolResult {
	payload, _ := json.Marshal(readOnlyKubectlOutput{
		Source: "adhoc",
		Verb:   verb,
		Error:  err.Error(),
	})
	return synth.NewToolErrorResult(string(payload))
}

type readOnlyKubectlTool struct {
	runner *kubectlRunner
}

var _ synth.Tool = (*readOnlyKubectlTool)(nil)

func newReadOnlyKubectlTool(runner *kubectlRunner) *readOnlyKubectlTool {
	return &readOnlyKubectlTool{runner: runner}
}

func (t *readOnlyKubectlTool) Name() string { return "kubectl_readonly" }
func (t *readOnlyKubectlTool) Description() string {
	return "在只读白名单内执行单条 kubectl 查询（get/describe/logs/top/events 等），拒绝任何写操作"
}
func (t *readOnlyKubectlTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"verb":{"type":"string","description":"只读子命令，如 get/describe/logs/top/events"},` +
		`"resource":{"type":"string","description":"资源类型，如 pods/nodes/deployments"},` +
		`"name":{"type":"string","description":"可选：资源名称"},` +
		`"namespace":{"type":"string","description":"可选：命名空间"},` +
		`"output":{"type":"string","description":"可选：kubectl -o 输出格式，如 json/wide"` +
		`},"required":["verb"]}`)
}

func (t *readOnlyKubectlTool) Execute(ctx context.Context, args json.RawMessage) (*synth.ToolResult, error) {
	var req struct {
		Verb      string `json:"verb"`
		Resource  string `json:"resource"`
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
		Output    string `json:"output"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &req); err != nil {
			return readOnlyErrorResult("", fmt.Errorf("参数 JSON 无效: %w", err)), nil
		}
	}
	if strings.TrimSpace(req.Verb) == "" {
		return readOnlyErrorResult(req.Verb, errors.New("verb 不能为空")), nil
	}
	if strings.TrimSpace(req.Name) != "" && strings.TrimSpace(req.Resource) == "" {
		return readOnlyErrorResult(req.Verb, errors.New("指定 name 时必须同时指定 resource")), nil
	}

	// 模型提供的值只应作为位置参数或 -n 的值出现；任何以 '-' 开头的值都会被
	// kubectl 解释为 flag（例如 resource="--server=http://evil"），必须在 exec 前拒绝。
	for _, field := range []struct {
		name  string
		value string
	}{
		{"resource", req.Resource},
		{"name", req.Name},
		{"namespace", req.Namespace},
		{"output", req.Output},
	} {
		value := strings.TrimSpace(field.value)
		if strings.HasPrefix(value, "-") {
			return readOnlyErrorResult(req.Verb, fmt.Errorf("参数 %s 不允许以 '-' 开头: %q", field.name, value)), nil
		}
	}

	var cmd []string
	if r := strings.TrimSpace(req.Resource); r != "" {
		cmd = append(cmd, r)
	}
	if n := strings.TrimSpace(req.Name); n != "" {
		cmd = append(cmd, n)
	}
	if ns := strings.TrimSpace(req.Namespace); ns != "" {
		cmd = append(cmd, "-n", ns)
	}
	if out := strings.TrimSpace(req.Output); out != "" {
		cmd = append(cmd, "-o", out)
	}

	raw, err := t.runner.runReadOnly(ctx, req.Verb, cmd...)
	if err != nil {
		return readOnlyErrorResult(req.Verb, err), nil
	}

	output := string(raw)
	truncated := len(output) > agentToolOutputLimit
	if truncated {
		output = output[:agentToolOutputLimit] + "…（输出已截断）"
	}
	payload, _ := json.Marshal(readOnlyKubectlOutput{
		Source:    "adhoc",
		Verb:      req.Verb,
		Resource:  req.Resource,
		Name:      req.Name,
		Namespace: req.Namespace,
		Output:    output,
		Truncated: truncated,
	})
	return synth.NewToolResult(string(payload)), nil
}
