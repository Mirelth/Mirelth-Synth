package main

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// maxScanFiles 限制单次规则扫描的文件数，保证大仓库下耗时可控。
	maxScanFiles = 5000
	// maxScanFindings 限制单次扫描的命中上限，避免噪声刷屏。
	maxScanFindings = 500
)

// skippedScanDirs 跳过依赖目录与版本库元数据。
var skippedScanDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	".venv":        true,
	"dist":         true,
	"build":        true,
}

var configExtensions = []string{".yaml", ".yml", ".json", ".env", ".toml", ".ini", ".cfg", ".sh", ".bash", ".ps1"}

// codeRule 是基于单行正则的确定性安全规则。
type codeRule struct {
	ID         string
	Severity   string
	Summary    string
	Extensions []string // 为空表示扫描所有文件
	Pattern    *regexp.Regexp
}

var defaultCodeRules = []codeRule{
	{
		ID:       "PG-SEC-001",
		Severity: severityHigh,
		Summary:  "提交了私钥材料",
		Pattern:  regexp.MustCompile(`-----BEGIN (?:RSA |EC |OPENSSH |DSA )?PRIVATE KEY-----`),
	},
	{
		ID:         "PG-SEC-002",
		Severity:   severityHigh,
		Summary:    "硬编码凭据赋值",
		Extensions: append([]string{".go"}, configExtensions...),
		Pattern:    regexp.MustCompile(`(?i)(?:password|passwd|db_secret|secret|token|api[_-]?key)\s*[:=]\s*["'][^"']{8,}["']`),
	},
	{
		ID:         "PG-SEC-003",
		Severity:   severityHigh,
		Summary:    "TLS 证书校验被禁用（InsecureSkipVerify: true）",
		Extensions: []string{".go"},
		Pattern:    regexp.MustCompile(`InsecureSkipVerify\s*:\s*true`),
	},
	{
		ID:         "PG-SEC-004",
		Severity:   severityMedium,
		Summary:    "使用弱哈希 md5/sha1",
		Extensions: []string{".go"},
		Pattern:    regexp.MustCompile(`\b(?:md5|sha1)\.(?:New|Sum)\b`),
	},
	{
		ID:         "PG-SEC-005",
		Severity:   severityMedium,
		Summary:    "TLS 最低版本低于 1.2",
		Extensions: []string{".go"},
		Pattern:    regexp.MustCompile(`MinVersion\s*:\s*tls\.VersionTLS1[01]\b`),
	},
	{
		ID:         "PG-SEC-006",
		Severity:   severityMedium,
		Summary:    "通过 shell -c 执行命令",
		Extensions: []string{".go"},
		Pattern:    regexp.MustCompile(`exec\.Command(?:Context)?\([^)]*"-c"`),
	},
	{
		ID:         "PG-SEC-007",
		Severity:   severityMedium,
		Summary:    "文件权限被设为 0777",
		Extensions: []string{".go"},
		Pattern:    regexp.MustCompile(`(?i)(?:os\.Chmod|WriteFile)\(.*0o?777`),
	},
}

func extMatches(exts []string, ext string) bool {
	if len(exts) == 0 {
		return true
	}
	for _, candidate := range exts {
		if strings.EqualFold(candidate, ext) {
			return true
		}
	}
	return false
}

// activeRules 返回适用于该扩展名的规则集合。
func activeRules(ext string) []codeRule {
	active := make([]codeRule, 0, len(defaultCodeRules))
	for _, rule := range defaultCodeRules {
		if extMatches(rule.Extensions, ext) {
			active = append(active, rule)
		}
	}
	return active
}

func truncateEvidence(line string) string {
	evidence := strings.TrimSpace(line)
	if len(evidence) > 160 {
		return evidence[:160] + "…"
	}
	return evidence
}

// scanCodeRules 在目标目录上执行确定性安全规则集扫描。
func scanCodeRules(root string, maxFileBytes int64) ([]finding, error) {
	findings := make([]finding, 0)
	scanned := 0

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if skippedScanDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if len(findings) >= maxScanFindings || scanned >= maxScanFiles {
			return filepath.SkipAll
		}

		active := activeRules(filepath.Ext(d.Name()))
		if len(active) == 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 || (maxFileBytes > 0 && info.Size() > maxFileBytes) {
			return nil
		}

		file, err := os.Open(path)
		if err != nil {
			return nil
		}
		scanned++

		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}
		rel = filepath.ToSlash(rel)

		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 64*1024), int(maxFileBytes))
		lineNo := 0
		stop := false
		for scanner.Scan() {
			lineNo++
			line := scanner.Text()
			if strings.ContainsRune(line, '\x00') {
				break // 二进制文件
			}
			for _, rule := range active {
				if !rule.Pattern.MatchString(line) {
					continue
				}
				findings = append(findings, finding{
					RuleID:   rule.ID,
					Severity: rule.Severity,
					File:     rel,
					Line:     lineNo,
					Summary:  rule.Summary,
					Evidence: truncateEvidence(line),
				})
				if len(findings) >= maxScanFindings {
					stop = true
					break
				}
			}
			if stop {
				break
			}
		}
		_ = file.Close()
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("扫描目录失败: %w", err)
	}
	sortFindings(findings)
	return findings, nil
}

// checkCompliance 校验策略要求的合规基线：
// 必需文件、禁止依赖模块、禁止的敏感文件扩展名、go.mod 存在性。
func checkCompliance(root string, pol policy) ([]finding, error) {
	findings := make([]finding, 0)

	for _, name := range pol.RequiredFiles {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, trimmed)); err != nil {
			findings = append(findings, finding{
				RuleID:   "PG-COMP-001",
				Severity: severityMedium,
				File:     trimmed,
				Summary:  "缺少合规必需文件: " + trimmed,
			})
		}
	}

	goModPath := filepath.Join(root, "go.mod")
	goMod, goModErr := os.ReadFile(goModPath)
	if goModErr != nil {
		findings = append(findings, finding{
			RuleID:   "PG-COMP-004",
			Severity: severityLow,
			File:     "go.mod",
			Summary:  "目标目录缺少 go.mod（可能不是 Go 仓库）",
		})
	} else {
		for _, rawLine := range strings.Split(string(goMod), "\n") {
			line := strings.TrimSpace(rawLine)
			if line == "" || strings.HasPrefix(line, "//") {
				continue
			}
			for _, module := range pol.ForbiddenModules {
				mod := strings.TrimSpace(module)
				if mod == "" || !strings.Contains(line, mod) {
					continue
				}
				findings = append(findings, finding{
					RuleID:   "PG-COMP-002",
					Severity: severityHigh,
					File:     "go.mod",
					Summary:  "依赖了策略禁止的模块: " + mod,
					Evidence: truncateEvidence(line),
				})
			}
		}
	}

	extFindings, err := scanForbiddenExtensions(root, pol.ForbiddenExtensions)
	if err != nil {
		return nil, err
	}
	findings = append(findings, extFindings...)

	return findings, nil
}

// scanForbiddenExtensions 检出策略禁止提交的敏感文件类型（私钥、证书包等）。
func scanForbiddenExtensions(root string, extensions []string) ([]finding, error) {
	if len(extensions) == 0 {
		return nil, nil
	}
	findings := make([]finding, 0)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if skippedScanDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		for _, forbidden := range extensions {
			if ext != strings.ToLower(strings.TrimSpace(forbidden)) {
				continue
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				rel = path
			}
			findings = append(findings, finding{
				RuleID:   "PG-COMP-003",
				Severity: severityHigh,
				File:     filepath.ToSlash(rel),
				Summary:  "仓库中存在策略禁止提交的敏感文件类型: " + ext,
			})
			break
		}
		if len(findings) >= maxScanFindings {
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("扫描敏感文件失败: %w", err)
	}
	return findings, nil
}
