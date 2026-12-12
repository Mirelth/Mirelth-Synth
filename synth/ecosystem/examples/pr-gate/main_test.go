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

// ===== 夹具 =====

// writeCleanProject 生成一个可以通过全部检查的最小仓库。
func writeCleanProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":    "module example.com/demo\n\ngo 1.26.0\n",
		"LICENSE":   "Apache License 2.0\n",
		"README.md": "# demo\n\nclean repository\n",
		"main.go":   "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"clean\") }\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("写入夹具文件 %s 失败: %v", name, err)
		}
	}
	return dir
}

// writeRiskyProject 生成一个命中全部高危/中危规则的仓库。
func writeRiskyProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":    "module example.com/risky\n\ngo 1.26.0\n\nrequire github.com/golang/mock v1.6.0\n",
		"README.md": "# risky\n\nfixture only\n",
		"main.go": `package main

import (
	"crypto/md5"
	"crypto/tls"
	"os"
	"os/exec"
)

func main() {
	_ = &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10}
	_, _ = exec.Command("sh", "-c", "ls").Output()
	_ = md5.New()
	_ = os.WriteFile("out.bin", []byte("x"), 0o777)
}
`,
		"config.yaml": "database:\n  password: \"supersecret123\"\n",
		"key.pem":     "-----BEGIN RSA PRIVATE KEY-----\nMIIEfixtureonly\n-----END RSA PRIVATE KEY-----\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("写入夹具文件 %s 失败: %v", name, err)
		}
	}
	return dir
}

const (
	shellGoPass = "#!/bin/sh\nexit 0\n"
	shellGoFail = "#!/bin/sh\necho \"synthetic go failure: checks reported issues\" >&2\nexit 1\n"
	shellGoSlow = "#!/bin/sh\ncd /tmp 2>/dev/null || true\nsleep 5\nexit 0\n"
	batchGoPass = "@echo off\r\nexit /b 0\r\n"
	batchGoFail = "@echo off\r\necho synthetic go failure: checks reported issues 1>&2\r\nexit /b 1\r\n"
	// 先切到 %TEMP%，避免被 kill 后残留的 ping 子进程占用目标仓库目录，干扰测试清理。
	batchGoSlow = "@echo off\r\ncd /d \"%TEMP%\"\r\nping -n 6 127.0.0.1 > nul\r\nexit /b 0\r\n"
)

// installFakeGo 写入假 go 并通过 PATH 注入，让门禁测试完全不依赖真实编译链耗时。
func installFakeGo(t *testing.T, pass bool) string {
	t.Helper()
	shell, batch := shellGoPass, batchGoPass
	if !pass {
		shell, batch = shellGoFail, batchGoFail
	}
	return writeFakeGo(t, shell, batch)
}

// installFakeGoSlow 安装一个阻塞时间远大于测试超时阈值的假 go，用于验证超时归类。
func installFakeGoSlow(t *testing.T) string {
	t.Helper()
	return writeFakeGo(t, shellGoSlow, batchGoSlow)
}

func writeFakeGo(t *testing.T, shellScript, batchScript string) string {
	t.Helper()

	dir := t.TempDir()
	name := "go"
	script := shellScript
	if runtime.GOOS == "windows" {
		name = "go.bat"
		script = batchScript
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatalf("写入假 go 失败: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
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
		return "mock 门禁完成"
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

func ruleSet(findings []finding) map[string]int {
	out := make(map[string]int, len(findings))
	for _, f := range findings {
		out[f.RuleID]++
	}
	return out
}

// ===== 规则集与合规基线 =====

func TestScanCodeRulesDetectsSecurityPatterns(t *testing.T) {
	dir := writeRiskyProject(t)

	findings, err := scanCodeRules(dir, defaultMaxFileBytes)
	if err != nil {
		t.Fatalf("规则扫描失败: %v", err)
	}
	got := ruleSet(findings)
	for _, rule := range []string{
		"PG-SEC-001", // 私钥 PEM
		"PG-SEC-002", // 硬编码凭据
		"PG-SEC-003", // InsecureSkipVerify
		"PG-SEC-004", // 弱哈希
		"PG-SEC-005", // TLS MinVersion
		"PG-SEC-006", // shell -c
		"PG-SEC-007", // 0777 权限
	} {
		if got[rule] == 0 {
			t.Errorf("规则 %s 未命中（命中统计: %+v, findings=%+v）", rule, got, findings)
		}
	}
	for _, f := range findings {
		if f.Line <= 0 || f.File == "" {
			t.Errorf("finding 缺少文件/行号定位: %+v", f)
		}
	}
}

func TestScanCodeRulesCleanProjectHasNoFindings(t *testing.T) {
	dir := writeCleanProject(t)

	findings, err := scanCodeRules(dir, defaultMaxFileBytes)
	if err != nil {
		t.Fatalf("规则扫描失败: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("干净仓库不应有命中，实际 %+v", findings)
	}
}

func TestScanCodeRulesSkipsVendorAndBinary(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "vendor", "dep"), 0o755); err != nil {
		t.Fatal(err)
	}
	vendorFile := "package dep\n\nvar cfg = &tls.Config{InsecureSkipVerify: true}\n"
	if err := os.WriteFile(filepath.Join(dir, "vendor", "dep", "risky.go"), []byte(vendorFile), 0o644); err != nil {
		t.Fatal(err)
	}
	// 含 NUL 的二进制 Go 文件必须在扫描时被跳过
	binaryContent := "package main\n\x00\x01InsecureSkipVerify: true\n"
	if err := os.WriteFile(filepath.Join(dir, "bin.go"), []byte(binaryContent), 0o644); err != nil {
		t.Fatal(err)
	}

	findings, err := scanCodeRules(dir, defaultMaxFileBytes)
	if err != nil {
		t.Fatalf("规则扫描失败: %v", err)
	}
	for _, f := range findings {
		if strings.Contains(f.File, "vendor/") {
			t.Errorf("vendor 目录不应被扫描: %+v", f)
		}
		if f.File == "bin.go" {
			t.Errorf("二进制文件不应被扫描: %+v", f)
		}
	}
}

func TestCheckComplianceFindsPolicyViolations(t *testing.T) {
	dir := writeRiskyProject(t)
	pol := builtinPolicy()

	findings, err := checkCompliance(dir, pol)
	if err != nil {
		t.Fatalf("合规检查失败: %v", err)
	}
	got := ruleSet(findings)
	if got["PG-COMP-001"] != 1 {
		t.Errorf("缺少 LICENSE 应命中一次 PG-COMP-001，实际 %+v", got)
	}
	if got["PG-COMP-002"] != 1 {
		t.Errorf("禁止模块应命中 PG-COMP-002，实际 %+v", got)
	}
	if got["PG-COMP-003"] != 1 {
		t.Errorf("key.pem 应命中 PG-COMP-003，实际 %+v", got)
	}
	if got["PG-COMP-004"] != 0 {
		t.Errorf("存在 go.mod 时不应报 PG-COMP-004，实际 %+v", got)
	}
}

func TestCheckComplianceReportsMissingGoMod(t *testing.T) {
	dir := t.TempDir()
	pol := policy{RequiredFiles: nil}
	findings, err := checkCompliance(dir, pol)
	if err != nil {
		t.Fatalf("合规检查失败: %v", err)
	}
	if ruleSet(findings)["PG-COMP-004"] != 1 {
		t.Fatalf("缺少 go.mod 应命中 PG-COMP-004，实际 %+v", findings)
	}
}

func TestLoadPolicyAndValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "policy.json")
	raw := `{"version":2,"fail_on":"medium","required_files":["LICENSE"],"forbidden_modules":["example.com/bad"],"forbidden_extensions":[".pem"],"max_file_bytes":2048}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}

	pol, err := loadPolicy(path, "")
	if err != nil {
		t.Fatalf("加载策略失败: %v", err)
	}
	if pol.Version != 2 || pol.FailOn != severityMedium || pol.MaxFileBytes != 2048 {
		t.Fatalf("策略字段解析错误: %+v", pol)
	}
	if len(pol.RequiredFiles) != 1 || pol.RequiredFiles[0] != "LICENSE" {
		t.Fatalf("required_files 解析错误: %+v", pol.RequiredFiles)
	}

	// 命令行覆盖阈值优先于策略文件
	pol, err = loadPolicy(path, "high")
	if err != nil || pol.FailOn != severityHigh {
		t.Fatalf("--fail-on 覆盖失败: pol=%+v err=%v", pol, err)
	}

	// 非法阈值
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"fail_on":"critical"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadPolicy(badPath, ""); err == nil {
		t.Fatal("非法 fail_on 应报错")
	}

	if _, err := loadPolicy(filepath.Join(dir, "missing.json"), ""); err == nil {
		t.Fatal("策略文件不存在应报错")
	}

	// 未指定策略文件时使用内置默认值
	defaulted, err := loadPolicy("", "")
	if err != nil {
		t.Fatalf("内置策略失败: %v", err)
	}
	if defaulted.FailOn != severityHigh || defaulted.Version != 1 {
		t.Fatalf("内置策略字段异常: %+v", defaulted)
	}
}

func TestParseChecks(t *testing.T) {
	all, err := parseChecks("")
	if err != nil {
		t.Fatalf("默认检查项解析失败: %v", err)
	}
	if strings.Join(all, ",") != "vet,test,rules,compliance" {
		t.Fatalf("默认检查项错误: %v", all)
	}

	got, err := parseChecks(" vet , test ,vet")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if strings.Join(got, ",") != "vet,test" {
		t.Fatalf("去重/裁剪错误: %v", got)
	}

	if _, err := parseChecks("sast"); err == nil {
		t.Fatal("未知检查项应报错")
	}
	if _, err := parseChecks(" , "); err == nil {
		t.Fatal("空检查列表应报错")
	}
}

// ===== 工具链检查与门禁判定 =====

func TestGateBlocksOnToolchainFailure(t *testing.T) {
	installFakeGo(t, false)
	dir := writeCleanProject(t)

	var out bytes.Buffer
	report, err := runGate(context.Background(), gateOptions{
		Dir:     dir,
		Checks:  "vet,test",
		GoBin:   "go",
		Timeout: 30 * time.Second,
		Output:  &out,
	})
	if err != nil {
		t.Fatalf("门禁执行失败: %v", err)
	}
	if len(report.Checks) != 2 {
		t.Fatalf("期望 2 个检查项，实际 %d", len(report.Checks))
	}
	if !report.Blocked {
		t.Fatal("go vet/go test 失败必须阻断")
	}
	if report.Verdict != "blocked" {
		t.Fatalf("Verdict = %q, want blocked", report.Verdict)
	}
	if code := gateExitCode(report); code != exitGateBlocked {
		t.Fatalf("期望退出码 %d，实际 %d", exitGateBlocked, code)
	}
	if !strings.Contains(out.String(), "BLOCKED") {
		t.Fatalf("报告缺少 BLOCKED 判定: %s", out.String())
	}
}

func TestGatePassesCleanProjectWithToolchainOK(t *testing.T) {
	installFakeGo(t, true)
	dir := writeCleanProject(t)

	report, err := runGate(context.Background(), gateOptions{
		Dir:     dir,
		Checks:  "vet,test,rules,compliance",
		GoBin:   "go",
		Timeout: 30 * time.Second,
		Output:  io.Discard,
	})
	if err != nil {
		t.Fatalf("门禁执行失败: %v", err)
	}
	if len(report.Checks) != 4 {
		t.Fatalf("期望 4 个检查项，实际 %d", len(report.Checks))
	}
	if report.Blocked || report.Verdict != "pass" {
		t.Fatalf("干净仓库应放行，实际 blocked=%v verdict=%q findings=%+v", report.Blocked, report.Verdict, report.Findings)
	}
	if code := gateExitCode(report); code != exitOK {
		t.Fatalf("期望退出码 %d，实际 %d", exitOK, code)
	}
}

func TestRunGateEndToEndWithMockLLM(t *testing.T) {
	installFakeGo(t, true)
	dir := writeRiskyProject(t)

	mock := NewMockLLM("mock 门禁完成").
		WithToolCalls(synth.FunctionCall{ID: "g1", Name: "run_go_vet", Arguments: "{}"}).
		WithToolCalls(synth.FunctionCall{ID: "g2", Name: "run_go_test", Arguments: "{}"}).
		WithToolCalls(synth.FunctionCall{ID: "g3", Name: "scan_code_rules", Arguments: "{}"}).
		WithToolCalls(synth.FunctionCall{ID: "g4", Name: "check_compliance", Arguments: "{}"})

	var out bytes.Buffer
	report, err := runGate(context.Background(), gateOptions{
		Dir:          dir,
		Checks:       "vet,test,rules,compliance",
		GoBin:        "go",
		Timeout:      30 * time.Second,
		Output:       &out,
		Provider:     mock,
		ProviderMode: "mock-llm",
	})
	if err != nil {
		t.Fatalf("端到端门禁失败: %v", err)
	}
	if mock.CallCount() == 0 {
		t.Fatal("MockLLM 未被调用")
	}
	if len(report.Checks) != 4 {
		t.Fatalf("期望 4 个检查项，实际 %d: %+v", len(report.Checks), report.Checks)
	}
	if report.ProviderMode != "mock-llm" {
		t.Fatalf("ProviderMode = %q", report.ProviderMode)
	}
	if !report.Blocked {
		t.Fatalf("风险仓库必须阻断，findings=%+v", report.Findings)
	}
	if report.Counts.High < 3 {
		t.Fatalf("期望至少 3 条高危，实际 %+v", report.Counts)
	}
	got := ruleSet(report.Findings)
	for _, rule := range []string{"PG-SEC-001", "PG-SEC-003", "PG-COMP-002", "PG-COMP-003"} {
		if got[rule] == 0 {
			t.Errorf("门禁报告缺少规则 %s（命中统计 %+v）", rule, got)
		}
	}
	if code := gateExitCode(report); code != exitGateBlocked {
		t.Fatalf("期望退出码 %d，实际 %d", exitGateBlocked, code)
	}
	if strings.TrimSpace(report.Report) == "" || out.Len() == 0 {
		t.Fatal("报告内容为空")
	}
}

func TestRunGateOfflineProviderZeroCredential(t *testing.T) {
	installFakeGo(t, true)
	dir := writeRiskyProject(t)

	report, err := runGate(context.Background(), gateOptions{
		Dir:     dir,
		GoBin:   "go",
		Timeout: 30 * time.Second,
		Output:  io.Discard,
	})
	if err != nil {
		t.Fatalf("离线门禁失败: %v", err)
	}
	if report.ProviderMode != "offline-deterministic" {
		t.Fatalf("零凭据模式应走离线编排器，实际 %q", report.ProviderMode)
	}
	if len(report.Checks) != 4 {
		t.Fatalf("离线编排器应执行 4 个检查，实际 %d", len(report.Checks))
	}
	if !report.Blocked {
		t.Fatal("风险仓库在离线模式下也必须阻断")
	}
	if got := strings.Count(report.Report, "pr-gate 代码安全与合规门禁报告"); got != 1 {
		t.Fatalf("报告标题应只出现一次，实际 %d 次: %s", got, report.Report)
	}
}

// TestOfflineProviderRendersOnlyAfterAllToolRounds 回归 P2-2：
// 工具轮次未完成时必须返回空 chunk，避免每轮流式输出把同一报告累加成多份。
func TestOfflineProviderRendersOnlyAfterAllToolRounds(t *testing.T) {
	provider := newOfflineGateProvider(t.TempDir(), 1, severityHigh, supportedChecks)
	ctx := context.Background()

	pending := []synth.ChatMessage{{Role: "user", Content: "门禁"}}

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
	for _, name := range supportedChecks {
		done = append(done, synth.ChatMessage{
			Role:    "tool",
			Content: `{"name":"` + name + `","passed":true,"summary":"ok"}`,
		})
	}
	resp, err = provider.Complete(ctx, &synth.CompletionRequest{Messages: done})
	if err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if got := strings.Count(resp.Content, "pr-gate 代码安全与合规门禁报告"); got != 1 {
		t.Fatalf("全部工具轮次完成后应只渲染一次报告，标题实际出现 %d 次", got)
	}
}

func TestGateFailsClosedWhenGoMissing(t *testing.T) {
	dir := writeCleanProject(t)

	report, err := runGate(context.Background(), gateOptions{
		Dir:     dir,
		Checks:  "vet",
		GoBin:   "pr-gate-definitely-missing-go",
		Timeout: 5 * time.Second,
		Output:  io.Discard,
	})
	if err != nil {
		t.Logf("门禁返回错误（可接受）: %v", err)
		return
	}
	if len(report.Errors) == 0 {
		t.Fatal("Go 工具链缺失必须记录执行错误（fail-closed）")
	}
	if report.Verdict != "error" {
		t.Fatalf("Verdict = %q, want error", report.Verdict)
	}
	if code := gateExitCode(report); code != exitError {
		t.Fatalf("期望退出码 %d，实际 %d", exitError, code)
	}
	if report.Blocked {
		t.Fatal("工具链缺失不应被归类为违规阻断")
	}
}

// TestGateTimeoutIsExecutionErrorNotViolation 回归 P2-2：
// 阻塞的工具链在 --timeout 触发后必须走退出码 1，而不是被当成高危违规（2）。
func TestGateTimeoutIsExecutionErrorNotViolation(t *testing.T) {
	installFakeGoSlow(t)
	dir := writeCleanProject(t)

	report, err := runGate(context.Background(), gateOptions{
		Dir:     dir,
		Checks:  "vet",
		GoBin:   "go",
		Timeout: time.Second,
		Output:  io.Discard,
	})
	if err != nil {
		t.Fatalf("runGate 不应返回 Go error（应以 report.Errors 表达执行错误）: %v", err)
	}
	if len(report.Errors) == 0 {
		t.Fatal("超时必须记录执行错误")
	}
	if report.Verdict != "error" {
		t.Fatalf("Verdict = %q, want error", report.Verdict)
	}
	if report.Blocked {
		t.Fatal("超时不得被归类为高危违规阻断")
	}
	if len(report.Findings) != 0 {
		t.Fatalf("超时不应产生违规 findings: %+v", report.Findings)
	}
	if code := gateExitCode(report); code != exitError {
		t.Fatalf("超时期望退出码 %d，实际 %d", exitError, code)
	}
}

func TestGateMissingCheckOutputFailsClosed(t *testing.T) {
	installFakeGo(t, true)
	dir := writeCleanProject(t)

	// MockLLM 不做任何工具调用，直接给出结论 —— 门禁必须识别为缺少检查输出
	mock := NewMockLLM("跳过检查，直接放行")
	report, err := runGate(context.Background(), gateOptions{
		Dir:          dir,
		GoBin:        "go",
		Timeout:      30 * time.Second,
		Output:       io.Discard,
		Provider:     mock,
		ProviderMode: "mock-llm",
	})
	if err != nil {
		t.Fatalf("门禁执行失败: %v", err)
	}
	if len(report.Checks) != 0 {
		t.Fatalf("不应有检查结果，实际 %d", len(report.Checks))
	}
	if len(report.Errors) < len(supportedChecks) {
		t.Fatalf("每个缺失检查项都应记录错误，实际 %+v", report.Errors)
	}
	if code := gateExitCode(report); code != exitError {
		t.Fatalf("缺失检查输出必须返回退出码 %d，实际 %d", exitError, code)
	}
}

func TestRunGateJSONOutput(t *testing.T) {
	installFakeGo(t, true)
	dir := writeCleanProject(t)

	var buf bytes.Buffer
	if _, err := runGate(context.Background(), gateOptions{
		Dir:     dir,
		GoBin:   "go",
		Timeout: 30 * time.Second,
		JSON:    true,
		Output:  &buf,
	}); err != nil {
		t.Fatalf("JSON 模式失败: %v", err)
	}

	var decoded gateReport
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("JSON 输出不可解析: %v\n%s", err, buf.String())
	}
	if decoded.Verdict != "pass" || decoded.Blocked {
		t.Fatalf("JSON 判定异常: %+v", decoded)
	}
	if decoded.Report != "" {
		t.Fatal("JSON 模式不应内联 Markdown 报告")
	}
	if len(decoded.Checks) != len(supportedChecks) {
		t.Fatalf("JSON checks 数量异常: %d", len(decoded.Checks))
	}
}

func TestGateExitCodes(t *testing.T) {
	if got := gateExitCode(nil); got != exitError {
		t.Errorf("nil 报告应为 %d，实际 %d", exitError, got)
	}
	if got := gateExitCode(&gateReport{Errors: []string{"go missing"}}); got != exitError {
		t.Errorf("执行错误应优先返回 %d，实际 %d", exitError, got)
	}
	if got := gateExitCode(&gateReport{Blocked: true}); got != exitGateBlocked {
		t.Errorf("阻断应为 %d，实际 %d", exitGateBlocked, got)
	}
	if got := gateExitCode(&gateReport{Verdict: "pass"}); got != exitOK {
		t.Errorf("放行应为 %d，实际 %d", exitOK, got)
	}
}

func TestShouldBlockAndCounts(t *testing.T) {
	findings := []finding{
		{RuleID: "PG-SEC-003", Severity: severityHigh},
		{RuleID: "PG-SEC-004", Severity: severityMedium},
	}
	if !shouldBlock(findings, severityHigh) || !shouldBlock(findings, severityMedium) {
		t.Error("阈值命中时 shouldBlock 应为 true")
	}
	if shouldBlock(findings, severityNone) {
		t.Error("fail-on=none 永不阻断")
	}
	if shouldBlock(nil, severityHigh) {
		t.Error("无 findings 不应阻断")
	}
	counts := countSeverities(findings)
	if counts.High != 1 || counts.Medium != 1 || counts.Low != 0 {
		t.Fatalf("级别统计错误: %+v", counts)
	}
}
