package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg"
)

const (
	// maxAuditFileBytes 限制单文件读取上限（512KB），防止超大二进制/日志拖慢巡检。
	maxAuditFileBytes = 512 * 1024
	// maxAuditFiles 限制单次扫描文件数上限，保证内网大仓库下可预期返回。
	maxAuditFiles = 2000
)

// skippedDirs 默认跳过的目录名（不扫描依赖与版本库元数据）。
var skippedDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	".venv":        true,
	"dist":         true,
	"build":        true,
}

// ===== 公共结果结构 =====

type auditFinding struct {
	RuleID   string `json:"rule_id"`
	Severity string `json:"severity"` // high / medium / low
	File     string `json:"file"`
	Line     int    `json:"line"`
	Summary  string `json:"summary"`
	Snippet  string `json:"snippet"`
}

type inventoryOutput struct {
	RootDir    string         `json:"root_dir"`
	TotalFiles int            `json:"total_files"`
	TotalBytes int64          `json:"total_bytes"`
	ByExt      map[string]int `json:"by_ext"`
}

type secretScanOutput struct {
	ScannedFiles int            `json:"scanned_files"`
	Findings     []auditFinding `json:"findings"`
}

type configRiskOutput struct {
	ScannedFiles int            `json:"scanned_files"`
	Findings     []auditFinding `json:"findings"`
}

// ===== 目录禁锢校验（fail-closed） =====

// resolveInJail 将工具入参中的相对路径解析到根目录禁锢边界内。
// 拒绝绝对路径、Windows 卷标路径、.. 越界及指向根外围的符号链接。
func resolveInJail(rootDir, subdir string) (string, error) {
	if rootDir == "" {
		return "", fmt.Errorf("根目录不能为空")
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", fmt.Errorf("解析根目录失败: %w", err)
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		realRoot = absRoot
	}

	sub := strings.TrimSpace(subdir)
	if sub == "" || sub == "." {
		return realRoot, nil
	}
	// 拒绝绝对路径、反斜杠/正斜杠根路径及卷标路径（跨平台 fail-closed）
	if filepath.IsAbs(sub) || filepath.VolumeName(sub) != "" ||
		strings.HasPrefix(sub, "/") || strings.HasPrefix(sub, `\`) {
		return "", fmt.Errorf("越界路径被拒绝（不允许绝对路径）: %q", sub)
	}

	joined := filepath.Clean(filepath.Join(realRoot, sub))
	rel, err := filepath.Rel(realRoot, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("越界路径被拒绝（路径穿越）: %q", sub)
	}

	realTarget, err := filepath.EvalSymlinks(joined)
	if err == nil {
		relReal, relErr := filepath.Rel(realRoot, realTarget)
		if relErr != nil || relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("越界路径被拒绝（符号链接逃逸）: %q", sub)
		}
		return realTarget, nil
	}
	return joined, nil
}

type subdirArgs struct {
	Subdir string `json:"subdir"`
}

func parseSubdirArg(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return ".", nil
	}
	var a subdirArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", fmt.Errorf("参数 JSON 无效: %w", err)
	}
	if a.Subdir == "" {
		return ".", nil
	}
	return a.Subdir, nil
}

// ===== 工具 1：只读目录清单 inventory_workspace =====

type inventoryTool struct {
	rootDir string
}

var _ synth.Tool = (*inventoryTool)(nil)

func newInventoryTool(rootDir string) *inventoryTool {
	return &inventoryTool{rootDir: rootDir}
}

func (t *inventoryTool) Name() string { return "inventory_workspace" }
func (t *inventoryTool) Description() string {
	return "只读盘点目标仓库内的文件总数、体积与扩展名分布（受目录禁锢限制）"
}
func (t *inventoryTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"subdir":{"type":"string","description":"相对根目录的子路径，默认为 '.'"}}}`)
}

func (t *inventoryTool) Execute(ctx context.Context, args json.RawMessage) (*synth.ToolResult, error) {
	sub, err := parseSubdirArg(args)
	if err != nil {
		return synth.NewToolErrorResult(err.Error()), nil
	}
	target, err := resolveInJail(t.rootDir, sub)
	if err != nil {
		return synth.NewToolErrorResult(err.Error()), nil
	}

	out := inventoryOutput{
		RootDir: filepath.Base(target),
		ByExt:   make(map[string]int),
	}
	walkErr := filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if skippedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if out.TotalFiles >= maxAuditFiles {
			return filepath.SkipAll
		}
		out.TotalFiles++
		if info, infoErr := d.Info(); infoErr == nil {
			out.TotalBytes += info.Size()
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext == "" {
			ext = "(no-ext)"
		}
		out.ByExt[ext]++
		return nil
	})
	if walkErr != nil {
		return synth.NewToolErrorResult(fmt.Sprintf("遍历目录失败: %v", walkErr)), nil
	}

	b, _ := json.Marshal(out)
	return synth.NewToolResult(string(b)), nil
}

// ===== 工具 2：硬编码密钥扫描 scan_secrets（输出强制脱敏） =====

type secretRule struct {
	id       string
	severity string
	summary  string
	pattern  *regexp.Regexp
}

var defaultSecretRules = []secretRule{
	{
		id:       "SEC-001",
		severity: "high",
		summary:  "疑似 OpenAI API Key 泄露",
		pattern:  regexp.MustCompile(`sk-(?:proj-)?[A-Za-z0-9_-]{20,}`),
	},
	{
		id:       "SEC-002",
		severity: "high",
		summary:  "疑似 AWS Access Key ID 泄露",
		pattern:  regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	},
	{
		id:       "SEC-003",
		severity: "high",
		summary:  "疑似 GitHub Personal Access Token 泄露",
		pattern:  regexp.MustCompile(`(?:ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`),
	},
	{
		id:       "SEC-004",
		severity: "high",
		summary:  "检测到私钥 PEM 头部",
		pattern:  regexp.MustCompile(`-----BEGIN (?:RSA |EC |OPENSSH |DSA )?PRIVATE KEY-----`),
	},
	{
		id:       "SEC-005",
		severity: "medium",
		summary:  "疑似硬编码口令赋值",
		pattern:  regexp.MustCompile(`(?i)(?:password|passwd|db_secret)\s*[:=]\s*["'][^"']{8,}["']`),
	},
}

// redactSecret 将命中片段脱敏，仅保留前后极短前缀，避免审计报告二次泄密。
func redactSecret(matched string) string {
	if len(matched) <= 8 {
		return "****"
	}
	return matched[:4] + "****" + matched[len(matched)-2:]
}

type secretScanTool struct {
	rootDir string
}

var _ synth.Tool = (*secretScanTool)(nil)

func newSecretScanTool(rootDir string) *secretScanTool {
	return &secretScanTool{rootDir: rootDir}
}

func (t *secretScanTool) Name() string { return "scan_secrets" }
func (t *secretScanTool) Description() string {
	return "只读扫描目录中的明文密钥、私钥与硬编码口令，输出严格脱敏"
}
func (t *secretScanTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"subdir":{"type":"string","description":"相对根目录的子路径，默认为 '.'"}}}`)
}

func (t *secretScanTool) Execute(ctx context.Context, args json.RawMessage) (*synth.ToolResult, error) {
	sub, err := parseSubdirArg(args)
	if err != nil {
		return synth.NewToolErrorResult(err.Error()), nil
	}
	target, err := resolveInJail(t.rootDir, sub)
	if err != nil {
		return synth.NewToolErrorResult(err.Error()), nil
	}

	out := secretScanOutput{Findings: []auditFinding{}}
	walkErr := filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if skippedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if out.ScannedFiles >= maxAuditFiles {
			return filepath.SkipAll
		}
		info, infoErr := d.Info()
		if infoErr != nil || info.Size() > maxAuditFileBytes || info.Size() == 0 {
			return nil
		}
		rel, _ := filepath.Rel(target, path)
		rel = filepath.ToSlash(rel)

		f, openErr := os.Open(path)
		if openErr != nil {
			return nil
		}
		defer f.Close()

		out.ScannedFiles++
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), maxAuditFileBytes)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			line := sc.Text()
			if strings.ContainsRune(line, '\x00') {
				break // 跳过二进制文件
			}
			for _, rule := range defaultSecretRules {
				if loc := rule.pattern.FindString(line); loc != "" {
					out.Findings = append(out.Findings, auditFinding{
						RuleID:   rule.id,
						Severity: rule.severity,
						File:     rel,
						Line:     lineNo,
						Summary:  rule.summary,
						Snippet:  redactSecret(loc),
					})
				}
			}
		}
		return nil
	})
	if walkErr != nil {
		return synth.NewToolErrorResult(fmt.Sprintf("密钥扫描失败: %v", walkErr)), nil
	}

	b, _ := json.Marshal(out)
	return synth.NewToolResult(string(b)), nil
}

// ===== 工具 3：配置与代码基线风险扫描 scan_config_risks =====

type configRule struct {
	id         string
	severity   string
	summary    string
	fileFilter func(name string) bool
	pattern    *regexp.Regexp
}

func isDockerFile(name string) bool {
	lower := strings.ToLower(name)
	return lower == "dockerfile" || strings.HasPrefix(lower, "dockerfile.")
}

func isConfigFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".yaml" || ext == ".yml" || ext == ".json" || ext == ".toml"
}

func isGoFile(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), ".go")
}

var defaultConfigRules = []configRule{
	{
		id:         "CFG-001",
		severity:   "high",
		summary:    "Dockerfile 以 root 用户运行容器",
		fileFilter: isDockerFile,
		pattern:    regexp.MustCompile(`(?i)^\s*USER\s+root\b`),
	},
	{
		id:         "CFG-002",
		severity:   "high",
		summary:    "Dockerfile 使用 curl|sh 管道执行远程脚本",
		fileFilter: isDockerFile,
		pattern:    regexp.MustCompile(`(?i)curl\s+.*\|\s*(?:ba)?sh`),
	},
	{
		id:         "CFG-003",
		severity:   "medium",
		summary:    "配置文件显式禁用 TLS 加密",
		fileFilter: isConfigFile,
		pattern:    regexp.MustCompile(`(?i)\btls\s*[:=]\s*false\b`),
	},
	{
		id:         "CFG-004",
		severity:   "high",
		summary:    "配置文件启用特权容器 privileged: true",
		fileFilter: isConfigFile,
		pattern:    regexp.MustCompile(`(?i)\bprivileged\s*[:=]\s*true\b`),
	},
	{
		id:         "CFG-005",
		severity:   "high",
		summary:    "Go 代码跳过 TLS 证书校验（InsecureSkipVerify: true）",
		fileFilter: isGoFile,
		pattern:    regexp.MustCompile(`InsecureSkipVerify\s*:\s*true`),
	},
}

type configRiskTool struct {
	rootDir string
}

var _ synth.Tool = (*configRiskTool)(nil)

func newConfigRiskTool(rootDir string) *configRiskTool {
	return &configRiskTool{rootDir: rootDir}
}

func (t *configRiskTool) Name() string { return "scan_config_risks" }
func (t *configRiskTool) Description() string {
	return "只读检查 Dockerfile、YAML/JSON 配置与 Go 代码中的高危安全基线偏差"
}
func (t *configRiskTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"subdir":{"type":"string","description":"相对根目录的子路径，默认为 '.'"}}}`)
}

func (t *configRiskTool) Execute(ctx context.Context, args json.RawMessage) (*synth.ToolResult, error) {
	sub, err := parseSubdirArg(args)
	if err != nil {
		return synth.NewToolErrorResult(err.Error()), nil
	}
	target, err := resolveInJail(t.rootDir, sub)
	if err != nil {
		return synth.NewToolErrorResult(err.Error()), nil
	}

	out := configRiskOutput{Findings: []auditFinding{}}
	walkErr := filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if skippedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if out.ScannedFiles >= maxAuditFiles {
			return filepath.SkipAll
		}
		name := d.Name()
		var activeRules []configRule
		for _, r := range defaultConfigRules {
			if r.fileFilter(name) {
				activeRules = append(activeRules, r)
			}
		}
		if len(activeRules) == 0 {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil || info.Size() > maxAuditFileBytes || info.Size() == 0 {
			return nil
		}

		f, openErr := os.Open(path)
		if openErr != nil {
			return nil
		}
		defer f.Close()

		rel, _ := filepath.Rel(target, path)
		rel = filepath.ToSlash(rel)
		out.ScannedFiles++

		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), maxAuditFileBytes)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			line := sc.Text()
			for _, rule := range activeRules {
				if rule.pattern.MatchString(line) {
					out.Findings = append(out.Findings, auditFinding{
						RuleID:   rule.id,
						Severity: rule.severity,
						File:     rel,
						Line:     lineNo,
						Summary:  rule.summary,
						Snippet:  strings.TrimSpace(line),
					})
				}
			}
		}
		return nil
	})
	if walkErr != nil {
		return synth.NewToolErrorResult(fmt.Sprintf("配置扫描失败: %v", walkErr)), nil
	}

	b, _ := json.Marshal(out)
	return synth.NewToolResult(string(b)), nil
}

// ===== 零凭据离线巡检编排 Provider（确定性触发全部 4 个真实工具并汇总报告） =====

type offlineAuditProvider struct {
	mu          sync.Mutex
	turn        int
	invRaw      string
	secretRaw   string
	configRaw   string
	wasmRaw     string
	targetLabel string
}

var _ synth.Provider = (*offlineAuditProvider)(nil)

func newOfflineAuditProvider(targetLabel string) *offlineAuditProvider {
	return &offlineAuditProvider{targetLabel: targetLabel}
}

func (p *offlineAuditProvider) Info() synth.ModelInfo {
	return synth.ModelInfo{
		Name:          "secops-offline-orchestrator",
		Provider:      "offline-deterministic",
		MaxContext:    32768,
		SupportsTools: true,
	}
}

func (p *offlineAuditProvider) Complete(_ context.Context, req *synth.CompletionRequest) (*synth.CompletionResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.captureToolMessages(req.Messages)
	return &synth.CompletionResponse{
		Content: p.renderMarkdownReport(),
		Role:    "assistant",
	}, nil
}

func (p *offlineAuditProvider) Stream(_ context.Context, req *synth.CompletionRequest) (<-chan synth.Chunk, error) {
	p.mu.Lock()
	p.captureToolMessages(req.Messages)
	ready := p.wasmRaw != ""
	var report string
	if ready {
		report = p.renderMarkdownReport()
	}
	p.mu.Unlock()

	ch := make(chan synth.Chunk, 2)
	if ready {
		ch <- synth.Chunk{Content: report}
	}
	ch <- synth.Chunk{Done: true}
	close(ch)
	return ch, nil
}

func (p *offlineAuditProvider) CallTools(_ context.Context, req *synth.ToolCallRequest) (*synth.ToolCallResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.captureToolMessages(req.Messages)
	p.turn++

	switch p.turn {
	case 1:
		return &synth.ToolCallResponse{
			ToolCalls: []synth.FunctionCall{
				{ID: "audit-1", Name: "inventory_workspace", Arguments: `{"subdir":"."}`},
				{ID: "audit-2", Name: "scan_secrets", Arguments: `{"subdir":"."}`},
				{ID: "audit-3", Name: "scan_config_risks", Arguments: `{"subdir":"."}`},
			},
		}, nil
	case 2:
		high, med, files := p.summarizeCounts()
		payload, _ := json.Marshal(map[string]int{
			"high":   high,
			"medium": med,
			"files":  files,
		})
		return &synth.ToolCallResponse{
			ToolCalls: []synth.FunctionCall{
				{ID: "audit-4", Name: wasmDigestToolName, Arguments: string(payload)},
			},
		}, nil
	default:
		// 重置轮次以支持 AG-UI 多次连续对话请求
		p.turn = 0
		return &synth.ToolCallResponse{
			Content: p.renderMarkdownReport(),
		}, nil
	}
}

func (p *offlineAuditProvider) captureToolMessages(msgs []synth.ChatMessage) {
	for _, m := range msgs {
		if m.Role != "tool" {
			continue
		}
		switch {
		case strings.Contains(m.Content, `"by_ext"`):
			p.invRaw = m.Content
		case strings.Contains(m.Content, `"SEC-`) || (strings.Contains(m.Content, `"scanned_files"`) && p.secretRaw == ""):
			p.secretRaw = m.Content
		case strings.Contains(m.Content, `"CFG-`) || (strings.Contains(m.Content, `"scanned_files"`) && m.Content != p.secretRaw):
			p.configRaw = m.Content
		case strings.Contains(m.Content, "wasm-audit-digest:"):
			p.wasmRaw = m.Content
		}
	}
}

func (p *offlineAuditProvider) summarizeCounts() (high, med, files int) {
	var inv inventoryOutput
	if p.invRaw != "" {
		_ = json.Unmarshal([]byte(p.invRaw), &inv)
		files = inv.TotalFiles
	}
	var sec secretScanOutput
	if p.secretRaw != "" {
		_ = json.Unmarshal([]byte(p.secretRaw), &sec)
	}
	var cfg configRiskOutput
	if p.configRaw != "" {
		_ = json.Unmarshal([]byte(p.configRaw), &cfg)
	}
	for _, f := range append(sec.Findings, cfg.Findings...) {
		switch f.Severity {
		case "high":
			high++
		case "medium":
			med++
		}
	}
	return high, med, files
}

func (p *offlineAuditProvider) renderMarkdownReport() string {
	var inv inventoryOutput
	_ = json.Unmarshal([]byte(p.invRaw), &inv)
	var sec secretScanOutput
	_ = json.Unmarshal([]byte(p.secretRaw), &sec)
	var cfg configRiskOutput
	_ = json.Unmarshal([]byte(p.configRaw), &cfg)

	allFindings := append([]auditFinding{}, sec.Findings...)
	allFindings = append(allFindings, cfg.Findings...)
	sort.Slice(allFindings, func(i, j int) bool {
		if allFindings[i].Severity != allFindings[j].Severity {
			return allFindings[i].Severity == "high"
		}
		return allFindings[i].File < allFindings[j].File
	})

	high, med, _ := p.summarizeCounts()

	var b strings.Builder
	fmt.Fprintf(&b, "# secops-audit 安全巡检报告\n\n")
	fmt.Fprintf(&b, "- **目标目录**: `%s`\n", p.targetLabel)
	fmt.Fprintf(&b, "- **资产盘点**: 共扫描 %d 个文件（%d 字节）\n", inv.TotalFiles, inv.TotalBytes)
	fmt.Fprintf(&b, "- **风险统计**: 高危 %d 项 / 中危 %d 项\n", high, med)
	if p.wasmRaw != "" {
		fmt.Fprintf(&b, "- **WASM 沙箱完整性摘要**: `%s`\n", strings.TrimSpace(p.wasmRaw))
	}
	b.WriteString("\n## 检出明细\n\n")
	if len(allFindings) == 0 {
		b.WriteString("未检出密钥泄露或高危配置偏差。\n")
	} else {
		b.WriteString("| 级别 | 规则 | 文件 | 行号 | 说明 | 脱敏片段 |\n")
		b.WriteString("|------|------|------|------|------|----------|\n")
		for _, f := range allFindings {
			fmt.Fprintf(&b, "| %s | %s | `%s` | %d | %s | `%s` |\n",
				strings.ToUpper(f.Severity), f.RuleID, f.File, f.Line, f.Summary, f.Snippet)
		}
	}
	return b.String()
}
