package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg"
)

// ===== 集群状态夹具（全部为合成数据，不含真实集群信息） =====

const fixtureNodes = `{"items":[{"metadata":{"name":"node-a"},"spec":{},"status":{"conditions":[{"type":"Ready","status":"True"}]}},{"metadata":{"name":"node-b"},"spec":{"unschedulable":true},"status":{"conditions":[{"type":"Ready","status":"False","reason":"KubeletNotReady","message":"kubelet stopped posting node status"},{"type":"MemoryPressure","status":"True","reason":"KubeletHasInsufficientMemory","message":"kubelet has insufficient memory available"}]}}]}`

const fixturePods = `{"items":[{"metadata":{"name":"api-1","namespace":"prod"},"status":{"phase":"Running","containerStatuses":[{"name":"api","ready":true,"restartCount":0,"state":{"running":{}}}]}},{"metadata":{"name":"worker-1","namespace":"prod"},"status":{"phase":"Running","containerStatuses":[{"name":"worker","ready":false,"restartCount":7,"state":{"waiting":{"reason":"CrashLoopBackOff","message":"back-off 5m0s restarting failed container"}},"lastState":{"terminated":{"reason":"OOMKilled","exitCode":137}}}]}},{"metadata":{"name":"job-1","namespace":"batch"},"status":{"phase":"Failed","reason":"BackoffLimitExceeded","message":"Job has reached the specified backoff limit","containerStatuses":[{"name":"job","ready":false,"restartCount":0,"state":{"terminated":{"reason":"Error","exitCode":1}}}]}},{"metadata":{"name":"pending-1","namespace":"prod"},"status":{"phase":"Pending","reason":"Unschedulable","message":"0/2 nodes are available: 2 Insufficient cpu","containerStatuses":[]}}]}`

const fixtureEvents = `{"items":[{"metadata":{"name":"e1","namespace":"prod"},"type":"Warning","reason":"BackOff","message":"Back-off restarting failed container worker","count":12,"involvedObject":{"kind":"Pod","name":"worker-1","namespace":"prod"}},{"metadata":{"name":"e2","namespace":"prod"},"type":"Warning","reason":"FailedScheduling","message":"0/2 nodes are available","count":1,"involvedObject":{"kind":"Pod","name":"pending-1","namespace":"prod"}},{"metadata":{"name":"e3","namespace":"prod"},"type":"Normal","reason":"Pulled","message":"Successfully pulled image","count":1,"involvedObject":{"kind":"Pod","name":"api-1","namespace":"prod"}}]}`

// fixtureDescribeText 是 kubectl describe 的纯文本输出（非 JSON），
// 用于验证成功的 kubectl_readonly 不会被报告循环误判为解析失败。
const fixtureDescribeText = "NAME     STATUS   ROLES           AGE   VERSION\nnode-a   Ready    control-plane   10d   v1.30.0\nnode-b   NotReady <none>          10d   v1.30.0"

const shellKubectlTemplate = `#!/bin/sh
printf '%s\n' "$*" >> "__MARKER__"
if [ "$1" = "describe" ]; then
  cat <<'TEXT'
__DESCRIBE__
TEXT
  exit 0
fi
if [ "$1" = "get" ] && [ "$2" = "nodes" ]; then
  cat <<'JSON'
__NODES__
JSON
  exit 0
fi
if [ "$1" = "get" ] && [ "$2" = "pods" ]; then
  cat <<'JSON'
__PODS__
JSON
  exit 0
fi
if [ "$1" = "get" ] && [ "$2" = "events" ]; then
  cat <<'JSON'
__EVENTS__
JSON
  exit 0
fi
echo "fake kubectl: unsupported args: $*" >&2
exit 1
`

const batchKubectlTemplate = `@echo off
echo %* >> "__MARKER__"
if "%1"=="get" goto dispatch
if "%1"=="describe" goto describe
goto fail
:dispatch
if "%2"=="nodes" goto nodes
if "%2"=="pods" goto pods
if "%2"=="events" goto events
goto fail
:describe
echo NAME     STATUS   ROLES           AGE   VERSION
echo node-a   Ready    control-plane   10d   v1.30.0
echo node-b   NotReady ^<none^>          10d   v1.30.0
exit /b 0
:nodes
echo __NODES__
exit /b 0
:pods
echo __PODS__
exit /b 0
:events
echo __EVENTS__
exit /b 0
:fail
echo fake kubectl: unsupported args: %* 1>&2
exit /b 1
`

// fakeKubectl 记录每次真实调用的 argv，用于断言“被拒绝的注入没有进入 exec”。
type fakeKubectl struct {
	dir    string
	marker string
}

// invocations 返回假 kubectl 实际被调用时记录的 argv 行。
func (f *fakeKubectl) invocations(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(f.marker)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("读取假 kubectl 调用记录失败: %v", err)
	}
	var lines []string
	for _, line := range strings.Split(string(raw), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

// installFakeKubectl 在 t.TempDir 中写入假 kubectl，并通过 PATH 注入优先命中。
// 这样测试既验证真实 os/exec + PATH 解析链路，又完全离线、不需要真实集群。
func installFakeKubectl(t *testing.T) *fakeKubectl {
	t.Helper()

	dir := t.TempDir()
	name := "kubectl"
	script := shellKubectlTemplate
	if runtime.GOOS == "windows" {
		name = "kubectl.bat"
		script = batchKubectlTemplate
	}

	marker := filepath.Join(dir, "invocations.log")
	script = strings.ReplaceAll(script, "__MARKER__", marker)
	script = strings.ReplaceAll(script, "__NODES__", fixtureNodes)
	script = strings.ReplaceAll(script, "__PODS__", fixturePods)
	script = strings.ReplaceAll(script, "__EVENTS__", fixtureEvents)
	script = strings.ReplaceAll(script, "__DESCRIBE__", fixtureDescribeText)

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("写入假 kubectl 失败: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return &fakeKubectl{dir: dir, marker: marker}
}

// ===== MockLLM：本地实现 synth.Provider，零 internal/* 依赖 =====

type MockLLM struct {
	mu            sync.Mutex
	completions   []string
	toolResponses []*synth.ToolCallResponse
	calls         int
}

var _ synth.Provider = (*MockLLM)(nil)

func NewMockLLM(responses ...string) *MockLLM {
	return &MockLLM{completions: append([]string(nil), responses...)}
}

func (m *MockLLM) WithToolCalls(calls ...synth.FunctionCall) *MockLLM {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.toolResponses = append(m.toolResponses, &synth.ToolCallResponse{ToolCalls: calls})
	return m
}

func (m *MockLLM) nextCompletion() string {
	if len(m.completions) == 0 {
		return "mock 巡检完成"
	}
	out := m.completions[0]
	m.completions = m.completions[1:]
	return out
}

func (m *MockLLM) Complete(_ context.Context, _ *synth.CompletionRequest) (*synth.CompletionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	return &synth.CompletionResponse{Content: m.nextCompletion(), Role: "assistant"}, nil
}

func (m *MockLLM) Stream(ctx context.Context, req *synth.CompletionRequest) (<-chan synth.Chunk, error) {
	resp, err := m.Complete(ctx, req)
	if err != nil {
		return nil, err
	}
	ch := make(chan synth.Chunk, 2)
	ch <- synth.Chunk{Content: resp.Content}
	ch <- synth.Chunk{Done: true}
	close(ch)
	return ch, nil
}

func (m *MockLLM) CallTools(_ context.Context, _ *synth.ToolCallRequest) (*synth.ToolCallResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	if len(m.toolResponses) == 0 {
		return &synth.ToolCallResponse{Content: m.nextCompletion()}, nil
	}
	resp := m.toolResponses[0]
	m.toolResponses = m.toolResponses[1:]
	return resp, nil
}

func (m *MockLLM) Info() synth.ModelInfo {
	return synth.ModelInfo{
		Name:              "mock-llm",
		Provider:          "mock",
		MaxContext:        8192,
		SupportsTools:     true,
		SupportsStreaming: true,
	}
}

func (m *MockLLM) CallCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

// ===== 纯分析函数测试 =====

func TestAnalyzeNodesDetectsNotReadyPressureAndCordon(t *testing.T) {
	var list k8sNodeList
	if err := json.Unmarshal([]byte(fixtureNodes), &list); err != nil {
		t.Fatalf("解析节点夹具失败: %v", err)
	}

	findings := analyzeNodes(list)
	perRule := countByRule(findings)
	for rule, want := range map[string]int{"NODE-001": 1, "NODE-002": 1, "NODE-003": 1} {
		if perRule[rule] != want {
			t.Errorf("规则 %s 期望 %d 条，实际 %d（findings=%+v）", rule, want, perRule[rule], findings)
		}
	}
	if countReadyNodesIn(fixtureNodes) != 1 {
		t.Fatalf("Ready 节点数统计错误")
	}
}

// countReadyNodesIn 复用真实解析路径统计 Ready 节点数。
func countReadyNodesIn(raw string) int {
	var list k8sNodeList
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return -1
	}
	return countReadyNodes(list)
}

func TestAnalyzePodsDetectsCrashLoopOOMAndFailed(t *testing.T) {
	var list k8sPodList
	if err := json.Unmarshal([]byte(fixturePods), &list); err != nil {
		t.Fatalf("解析 Pod 夹具失败: %v", err)
	}

	findings := analyzePods(list)
	perRule := countByRule(findings)
	for rule, want := range map[string]int{
		"POD-001": 1, // job-1 Failed
		"POD-003": 1, // pending-1 Pending
		"POD-004": 1, // worker-1 CrashLoopBackOff
		"POD-005": 1, // worker-1 OOMKilled（lastState）
		"POD-006": 1, // worker-1 重启 7 次
	} {
		if perRule[rule] != want {
			t.Errorf("规则 %s 期望 %d 条，实际 %d（findings=%+v）", rule, want, perRule[rule], findings)
		}
	}
	if counts := countSeverities(findings); counts.High != 3 {
		t.Errorf("期望 3 条高危，实际 %+v", counts)
	}
}

func TestAnalyzeEventsAggregatesWarnings(t *testing.T) {
	var list k8sEventList
	if err := json.Unmarshal([]byte(fixtureEvents), &list); err != nil {
		t.Fatalf("解析事件夹具失败: %v", err)
	}

	findings := analyzeEvents(list)
	if len(findings) != 2 {
		t.Fatalf("期望聚合出 2 类 Warning 事件，实际 %d: %+v", len(findings), findings)
	}
	var medium int
	for _, f := range findings {
		if f.Severity == severityMedium {
			medium++
		}
	}
	if medium != 1 {
		t.Fatalf("重复 12 次的 BackOff 事件应升级为中危，实际 medium=%d: %+v", medium, findings)
	}
}

func countByRule(findings []finding) map[string]int {
	out := make(map[string]int, len(findings))
	for _, f := range findings {
		out[f.RuleID]++
	}
	return out
}

// ===== 只读边界测试 =====

func TestKubectlRunnerEnforcesReadOnlyBoundary(t *testing.T) {
	runner := newKubectlRunner("kubectl", time.Second)

	mutatingVerbs := []string{
		"delete", "apply", "create", "replace", "patch", "edit", "scale",
		"exec", "attach", "port-forward", "proxy", "rollout", "drain", "taint", "label", "annotate",
	}
	for _, verb := range mutatingVerbs {
		if _, err := runner.runReadOnly(context.Background(), verb, "pods"); err == nil {
			t.Errorf("子命令 %q 必须被只读边界拒绝", verb)
		} else if !strings.Contains(err.Error(), "只读边界") {
			t.Errorf("子命令 %q 应以边界拒绝报错，实际: %v", verb, err)
		}
	}

	flagInjections := []string{
		"--force", "-f", "--filename=manifest.yaml", "--cascade=foreground", "--patch=x",
		// 连接目标与认证身份（纵深防御）
		"--server=http://evil.example.com", "--kubeconfig=/tmp/attacker.conf",
		"--context=prod", "--as=system:admin", "--as-group=system:masters",
		"--token=stolen", "--insecure-skip-tls-verify",
		"--certificate-authority=/tmp/ca.crt", "--client-certificate=/tmp/client.crt",
		"--client-key=/tmp/client.key",
	}
	for _, arg := range flagInjections {
		if _, err := runner.runReadOnly(context.Background(), "get", "pods", arg); err == nil {
			t.Errorf("参数 %q 必须被只读边界拒绝", arg)
		} else if !strings.Contains(err.Error(), "只读边界") {
			t.Errorf("参数 %q 应以边界拒绝报错，实际: %v", arg, err)
		}
	}

	// 合法只读命令应进入真实执行分支（此处 kubectl 不存在，报的是执行错误而非边界拒绝）
	_, err := runner.runReadOnly(context.Background(), "get", "pods", "-o", "json")
	if err == nil {
		t.Fatal("缺少 kubectl 时应返回执行错误")
	}
	if strings.Contains(err.Error(), "只读边界") {
		t.Fatalf("合法只读命令被误判为越界: %v", err)
	}
}

func TestReadOnlyToolRejectsMutatingVerbBeforeExec(t *testing.T) {
	tool := newReadOnlyKubectlTool(newKubectlRunner("kubectl", time.Second))
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"verb":"delete","resource":"pods"}`))
	if err != nil {
		t.Fatalf("工具不应返回 Go error: %v", err)
	}
	if !res.IsError {
		t.Fatalf("写操作必须在调用 kubectl 前被拒绝，实际返回成功: %s", res.Content)
	}
	if !strings.Contains(res.Content, "只读边界") {
		t.Fatalf("拒绝原因应指明只读边界，实际: %s", res.Content)
	}
}

// TestReadOnlyToolRejectsFlagInjectionBeforeExec 回归安全评审 P2-1：
// resource/name/namespace/output 中以 '-' 开头的值能被 kubectl 解释成 flag
// （--server/--token/--kubeconfig/--as 等），必须在 exec 前拒绝。
func TestReadOnlyToolRejectsFlagInjectionBeforeExec(t *testing.T) {
	fake := installFakeKubectl(t)
	tool := newReadOnlyKubectlTool(newKubectlRunner("kubectl", 5*time.Second))
	ctx := context.Background()

	injections := []struct {
		field string
		value string
	}{
		{"resource", "--server=http://evil.example.com"},
		{"resource", "--insecure-skip-tls-verify"},
		{"resource", "--kubeconfig=/tmp/attacker.conf"},
		{"resource", "-f"},
		{"name", "--token=stolen"},
		{"name", "-o"},
		{"namespace", "--as=system:admin"},
		{"namespace", "--as-group=system:masters"},
		{"namespace", "--context=prod"},
		{"output", "--certificate-authority=/tmp/ca.crt"},
		{"output", "--client-certificate=/tmp/client.crt"},
		{"output", "--client-key=/tmp/client.key"},
	}

	for _, inj := range injections {
		payload := map[string]string{"verb": "get"}
		switch inj.field {
		case "resource":
			payload["resource"] = inj.value
		case "name":
			payload["verb"] = "describe"
			payload["resource"] = "nodes"
			payload["name"] = inj.value
		case "namespace":
			payload["resource"] = "pods"
			payload["namespace"] = inj.value
		case "output":
			payload["resource"] = "pods"
			payload["output"] = inj.value
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("构造注入载荷失败: %v", err)
		}

		res, err := tool.Execute(ctx, raw)
		if err != nil {
			t.Fatalf("注入 %s=%q 时工具不应返回 Go error: %v", inj.field, inj.value, err)
		}
		if !res.IsError {
			t.Errorf("注入 %s=%q 必须被拒绝，实际返回成功: %s", inj.field, inj.value, res.Content)
		}
	}

	// 关键断言：所有注入都在 exec 之前被拦下，假 kubectl 一次都没被调用
	if got := fake.invocations(t); len(got) != 0 {
		t.Fatalf("注入请求不得进入 exec，实际调用: %v", got)
	}

	// 正向对照：合法调用确实会执行（证明调用记录机制有效，上面的空断言不是假阳性）
	res, err := tool.Execute(ctx, json.RawMessage(`{"verb":"get","resource":"nodes"}`))
	if err != nil || res.IsError {
		t.Fatalf("合法只读调用应成功: err=%v res=%s", err, res.Content)
	}
	if got := fake.invocations(t); len(got) != 1 || !strings.Contains(got[0], "get nodes") {
		t.Fatalf("合法调用应记录一次 argv，实际: %v", got)
	}
}

// ===== 假 kubectl + PATH 注入的集成测试 =====

func TestScanToolsReadViaPathInjectedFakeKubectl(t *testing.T) {
	installFakeKubectl(t)
	runner := newKubectlRunner("kubectl", 10*time.Second)
	ctx := context.Background()

	nodeRes, err := newScanNodeTool(runner).Execute(ctx, json.RawMessage(`{}`))
	if err != nil || nodeRes.IsError {
		t.Fatalf("节点采样失败: err=%v res=%s", err, nodeRes.Content)
	}
	var nodes nodeScan
	if err := json.Unmarshal([]byte(nodeRes.Content), &nodes); err != nil {
		t.Fatalf("节点采样输出不是合法 JSON: %v\n%s", err, nodeRes.Content)
	}
	if nodes.Source != "nodes" || nodes.Nodes != 2 || nodes.Ready != 1 {
		t.Fatalf("节点采样结果异常: %+v", nodes)
	}
	if len(nodes.Findings) != 3 {
		t.Fatalf("期望 3 条节点诊断，实际 %d: %+v", len(nodes.Findings), nodes.Findings)
	}

	podRes, err := newScanPodTool(runner, "").Execute(ctx, json.RawMessage(`{}`))
	if err != nil || podRes.IsError {
		t.Fatalf("Pod 采样失败: err=%v res=%s", err, podRes.Content)
	}
	var pods podScan
	if err := json.Unmarshal([]byte(podRes.Content), &pods); err != nil {
		t.Fatalf("Pod 采样输出不是合法 JSON: %v", err)
	}
	if pods.Pods != 4 || pods.ProblemPods != 3 {
		t.Fatalf("Pod 采样统计异常: %+v", pods)
	}

	eventRes, err := newScanEventTool(runner, "prod").Execute(ctx, json.RawMessage(`{}`))
	if err != nil || eventRes.IsError {
		t.Fatalf("事件采样失败: err=%v res=%s", err, eventRes.Content)
	}
	var events eventScan
	if err := json.Unmarshal([]byte(eventRes.Content), &events); err != nil {
		t.Fatalf("事件采样输出不是合法 JSON: %v", err)
	}
	if events.Warnings != 2 || len(events.Findings) != 2 {
		t.Fatalf("事件采样统计异常: %+v", events)
	}
}

// TestKubectlReadonlySuccessTextDoesNotFailGate 回归 P2-1：
// 成功的 kubectl_readonly（describe 纯文本）不得被报告循环当成“输出无法解析”。
func TestKubectlReadonlySuccessTextDoesNotFailGate(t *testing.T) {
	installFakeKubectl(t)

	// 先确认 describe 输出经工具统一包装为 JSON 信封，且 output 内仍是纯文本。
	res, err := newReadOnlyKubectlTool(newKubectlRunner("kubectl", 10*time.Second)).
		Execute(context.Background(), json.RawMessage(`{"verb":"describe","resource":"nodes"}`))
	if err != nil || res.IsError {
		t.Fatalf("describe 调用失败: err=%v res=%s", err, res.Content)
	}
	var envelope readOnlyKubectlOutput
	if err := json.Unmarshal([]byte(res.Content), &envelope); err != nil {
		t.Fatalf("kubectl_readonly 应返回 JSON 信封: %v\n%s", err, res.Content)
	}
	if envelope.Source != "adhoc" {
		t.Fatalf("信封 source = %q, want adhoc", envelope.Source)
	}
	if !strings.Contains(envelope.Output, "node-a") || json.Valid([]byte(envelope.Output)) {
		t.Fatalf("信封 output 应为 kubectl 原始纯文本: %q", envelope.Output)
	}

	mock := NewMockLLM("节点 describe 完成").
		WithToolCalls(synth.FunctionCall{
			ID:        "r1",
			Name:      "kubectl_readonly",
			Arguments: `{"verb":"describe","resource":"nodes"}`,
		})

	var out bytes.Buffer
	report, err := runTriage(context.Background(), triageOptions{
		Kubectl:      "kubectl",
		Timeout:      10 * time.Second,
		FailOn:       severityHigh,
		Output:       &out,
		Provider:     mock,
		ProviderMode: "mock-llm",
	})
	if err != nil {
		t.Fatalf("成功只读巡检不应失败: %v", err)
	}
	if report.ToolCalls != 1 {
		t.Fatalf("期望 1 次工具调用，实际 %d", report.ToolCalls)
	}
	if len(report.Errors) != 0 {
		t.Fatalf("成功的 kubectl_readonly 不应产生采集错误，实际 %+v", report.Errors)
	}
	if report.Gate.Blocked {
		t.Fatalf("无故障特征不应阻断: %+v", report.Findings)
	}
	if code := triageExitCode(report); code != exitOK {
		t.Fatalf("成功巡检期望退出码 %d，实际 %d", exitOK, code)
	}
}

// TestKubectlReadonlyFailureStaysFailClosed 确认“区分失败与成功文本”不会放过真正的采集失败。
func TestKubectlReadonlyFailureStaysFailClosed(t *testing.T) {
	installFakeKubectl(t)

	mock := NewMockLLM("参数被拒绝").WithToolCalls(synth.FunctionCall{
		ID:        "r1",
		Name:      "kubectl_readonly",
		Arguments: `{"verb":"get","name":"pod-a"}`,
	})

	report, err := runTriage(context.Background(), triageOptions{
		Kubectl:      "kubectl",
		Timeout:      10 * time.Second,
		FailOn:       severityHigh,
		Output:       io.Discard,
		Provider:     mock,
		ProviderMode: "mock-llm",
	})
	if err != nil {
		t.Fatalf("巡检执行失败: %v", err)
	}
	if len(report.Errors) == 0 {
		t.Fatal("失败的工具结果必须记录采集错误（fail-closed）")
	}
	if code := triageExitCode(report); code != exitError {
		t.Fatalf("失败工具结果期望退出码 %d，实际 %d", exitError, code)
	}
}

// TestSummarizeToolOutputsDistinguishesSuccessTextFromFailure 直接锁定归集语义：
// 成功纯文本忽略、JSON error 字段与失败文本计入采集错误。
func TestSummarizeToolOutputsDistinguishesSuccessTextFromFailure(t *testing.T) {
	outputs := []toolOutput{
		{content: "NAME     STATUS\nnode-a   Ready", isError: false},            // 成功纯文本
		{content: `{"source":"nodes","nodes":1,"ready":1}`, isError: false},     // 成功 JSON 载荷
		{content: `{"source":"adhoc","error":"forbidden verb"}`, isError: true}, // JSON 失败信封
		{content: "boom: tool crashed", isError: true},                          // 非 JSON 失败文本
	}

	contents, errs := summarizeToolOutputs(outputs)
	if len(contents) != len(outputs) {
		t.Fatalf("剖析载荷不应丢内容：got %d want %d", len(contents), len(outputs))
	}
	if len(errs) != 2 {
		t.Fatalf("期望 2 条采集错误，实际 %d: %+v", len(errs), errs)
	}
	if !strings.Contains(errs[0], "forbidden verb") || !strings.HasPrefix(errs[0], "adhoc:") {
		t.Errorf("JSON 失败信封未被正确归集: %q", errs[0])
	}
	if !strings.Contains(errs[1], "boom") {
		t.Errorf("非 JSON 失败文本未被正确归集: %q", errs[1])
	}
}

func TestRunTriageEndToEndWithMockLLM(t *testing.T) {
	installFakeKubectl(t)

	mock := NewMockLLM("mock 巡检完成").
		WithToolCalls(synth.FunctionCall{ID: "m1", Name: "scan_node_health", Arguments: "{}"}).
		WithToolCalls(synth.FunctionCall{ID: "m2", Name: "scan_pod_failures", Arguments: "{}"}).
		WithToolCalls(synth.FunctionCall{ID: "m3", Name: "scan_warning_events", Arguments: "{}"})

	var out bytes.Buffer
	report, err := runTriage(context.Background(), triageOptions{
		Kubectl:      "kubectl",
		Timeout:      10 * time.Second,
		FailOn:       severityHigh,
		Output:       &out,
		Provider:     mock,
		ProviderMode: "mock-llm",
	})
	if err != nil {
		t.Fatalf("端到端巡检失败: %v", err)
	}
	if mock.CallCount() == 0 {
		t.Fatal("MockLLM 未被调用")
	}
	if report.ToolCalls != 3 {
		t.Fatalf("期望 3 次真实工具调用，实际 %d", report.ToolCalls)
	}
	if report.Nodes != 2 || report.ReadyNodes != 1 || report.Pods != 4 {
		t.Fatalf("集群采样统计未汇总: %+v", report)
	}
	if report.Counts.High < 3 {
		t.Fatalf("期望至少 3 条高危诊断，实际 %+v（findings=%+v）", report.Counts, report.Findings)
	}
	if !report.Gate.Blocked {
		t.Fatal("存在高危故障时门禁应阻断")
	}
	if code := triageExitCode(report); code != exitGateBlocked {
		t.Fatalf("期望退出码 %d，实际 %d", exitGateBlocked, code)
	}
	if report.ProviderMode != "mock-llm" {
		t.Fatalf("ProviderMode = %q, want mock-llm", report.ProviderMode)
	}
	if strings.TrimSpace(report.Report) == "" {
		t.Fatal("报告内容为空")
	}
	if out.Len() == 0 {
		t.Fatal("未写出报告")
	}
}

func TestRunTriageOfflineProviderZeroCredential(t *testing.T) {
	installFakeKubectl(t)

	report, err := runTriage(context.Background(), triageOptions{
		Kubectl: "kubectl",
		Timeout: 10 * time.Second,
		FailOn:  severityMedium,
		Output:  io.Discard,
	})
	if err != nil {
		t.Fatalf("离线巡检失败: %v", err)
	}
	if report.ProviderMode != "offline-deterministic" {
		t.Fatalf("零凭据模式应走离线编排器，实际 %q", report.ProviderMode)
	}
	if report.ToolCalls < 3 {
		t.Fatalf("离线编排器应驱动至少 3 个真实工具，实际 %d", report.ToolCalls)
	}
	if !report.Gate.Blocked {
		t.Fatal("medium 阈值下应阻断")
	}
	if got := strings.Count(report.Report, "k8s-triage 集群故障巡检报告"); got != 1 {
		t.Fatalf("报告标题应只出现一次，实际 %d 次: %s", got, report.Report)
	}
	for _, want := range []string{"POD-004", "NODE-001"} {
		if !strings.Contains(report.Report, want) {
			t.Errorf("报告缺少诊断规则 %s", want)
		}
	}
}

// TestOfflineProviderRendersOnlyAfterAllToolRounds 回归 P2-2：
// 工具轮次未完成时必须返回空 chunk，避免每轮流式输出把同一报告累加成多份。
func TestOfflineProviderRendersOnlyAfterAllToolRounds(t *testing.T) {
	provider := newOfflineTriageProvider("", "kubectl")
	ctx := context.Background()

	pending := []synth.ChatMessage{{Role: "user", Content: "巡检"}}

	resp, err := provider.Complete(ctx, &synth.CompletionRequest{Messages: pending})
	if err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if resp.Content != "" {
		t.Fatalf("工具轮次未完成时 Complete 不得渲染报告，实际: %q", resp.Content)
	}

	ch, err := provider.Stream(ctx, &synth.CompletionRequest{Messages: pending})
	if err != nil {
		t.Fatalf("Stream 失败: %v", err)
	}
	var streamed strings.Builder
	for chunk := range ch {
		streamed.WriteString(chunk.Content)
	}
	if streamed.Len() != 0 {
		t.Fatalf("工具轮次未完成时 Stream 不得输出内容，实际: %q", streamed.String())
	}

	done := append([]synth.ChatMessage{}, pending...)
	done = append(done,
		synth.ChatMessage{Role: "tool", Content: `{"source":"nodes","nodes":1,"ready":1}`},
		synth.ChatMessage{Role: "tool", Content: `{"source":"pods","pods":0}`},
		synth.ChatMessage{Role: "tool", Content: `{"source":"events","warnings":0}`},
	)
	resp, err = provider.Complete(ctx, &synth.CompletionRequest{Messages: done})
	if err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if got := strings.Count(resp.Content, "k8s-triage 集群故障巡检报告"); got != 1 {
		t.Fatalf("全部工具轮次完成后应只渲染一次报告，标题实际出现 %d 次", got)
	}
}

func TestRunTriageFailClosedWhenKubectlMissing(t *testing.T) {
	report, err := runTriage(context.Background(), triageOptions{
		Kubectl: "k8s-triage-definitely-missing-binary",
		Timeout: 2 * time.Second,
		FailOn:  severityHigh,
		Output:  io.Discard,
	})
	if err != nil {
		t.Logf("巡检返回错误（可接受）: %v", err)
		return
	}
	if len(report.Errors) == 0 {
		t.Fatal("kubectl 不可用时必须记录采集错误（fail-closed），实际 Errors 为空")
	}
	// 三个 scan_* 各失败一次，且错误不得因 source 归集而重复
	if len(report.Errors) != 3 {
		t.Fatalf("期望恰好 3 条采集错误（无重复），实际 %d: %+v", len(report.Errors), report.Errors)
	}
	if code := triageExitCode(report); code != exitError {
		t.Fatalf("采集失败期望退出码 %d，实际 %d", exitError, code)
	}
}

func TestRunTriageJSONOutput(t *testing.T) {
	installFakeKubectl(t)

	var buf bytes.Buffer
	if _, err := runTriage(context.Background(), triageOptions{
		Kubectl: "kubectl",
		Timeout: 10 * time.Second,
		FailOn:  severityHigh,
		JSON:    true,
		Output:  &buf,
	}); err != nil {
		t.Fatalf("JSON 模式巡检失败: %v", err)
	}

	var decoded triageReport
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("JSON 输出不可解析: %v\n%s", err, buf.String())
	}
	if decoded.Gate.FailOn != severityHigh || !decoded.Gate.Blocked {
		t.Fatalf("JSON 门禁字段异常: %+v", decoded.Gate)
	}
	if decoded.Report != "" {
		t.Fatal("JSON 模式不应内联 Markdown 报告")
	}
	if len(decoded.Findings) == 0 {
		t.Fatal("JSON 模式缺少 findings")
	}
}

// ===== 门禁与退出码语义 =====

func TestShouldBlockAndExitCodes(t *testing.T) {
	findings := []finding{
		{RuleID: "POD-001", Severity: severityHigh, Kind: "Pod", Name: "x"},
		{RuleID: "POD-006", Severity: severityMedium, Kind: "Pod", Name: "y"},
	}

	if !shouldBlock(findings, severityHigh) {
		t.Error("high 阈值应被高危命中阻断")
	}
	if !shouldBlock(findings, severityMedium) {
		t.Error("medium 阈值应被命中阻断")
	}
	if shouldBlock(findings, severityNone) {
		t.Error("fail-on=none 永不阻断")
	}
	if shouldBlock(nil, severityHigh) {
		t.Error("无 findings 不应阻断")
	}

	if got := triageExitCode(nil); got != exitError {
		t.Errorf("nil 报告应为执行错误 %d，实际 %d", exitError, got)
	}
	if got := triageExitCode(&triageReport{Errors: []string{"kubectl missing"}}); got != exitError {
		t.Errorf("采集错误应优先返回 %d，实际 %d", exitError, got)
	}
	if got := triageExitCode(&triageReport{Gate: gateDecision{Blocked: true}}); got != exitGateBlocked {
		t.Errorf("门禁阻断应为 %d，实际 %d", exitGateBlocked, got)
	}
	if got := triageExitCode(&triageReport{Gate: gateDecision{FailOn: severityHigh}}); got != exitOK {
		t.Errorf("干净集群应为 %d，实际 %d", exitOK, got)
	}
}

func TestNormalizeFailOn(t *testing.T) {
	for _, raw := range []string{"", "HIGH", " medium ", "low", "none"} {
		if _, err := normalizeFailOn(raw); err != nil {
			t.Errorf("合法阈值 %q 被拒绝: %v", raw, err)
		}
	}
	if _, err := normalizeFailOn("critical"); err == nil {
		t.Error("非法阈值应报错")
	}
}

func TestCappedBufferTruncates(t *testing.T) {
	b := &cappedBuffer{limit: 8}
	if _, err := b.Write([]byte("0123456789")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if !strings.Contains(b.String(), "已截断") {
		t.Fatalf("超限输出应标记截断: %q", b.String())
	}
	if !strings.HasPrefix(b.String(), "01234567") {
		t.Fatalf("保留前缀不符: %q", b.String())
	}
}
