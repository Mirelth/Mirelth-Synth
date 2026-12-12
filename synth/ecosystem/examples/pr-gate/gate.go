package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

const (
	severityHigh   = "high"
	severityMedium = "medium"
	severityLow    = "low"
	severityNone   = "none"

	defaultMaxFileBytes = 512 * 1024
)

// severityRank 将级别映射为可比较的数值，none 永远不触发门禁。
func severityRank(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case severityHigh:
		return 3
	case severityMedium:
		return 2
	case severityLow:
		return 1
	default:
		return 0
	}
}

// normalizeFailOn 校验并规范化门禁阈值。
func normalizeFailOn(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return severityHigh, nil
	}
	switch v {
	case severityHigh, severityMedium, severityLow, severityNone:
		return v, nil
	default:
		return "", fmt.Errorf("非法 --fail-on 取值 %q（允许 high/medium/low/none）", raw)
	}
}

// finding 是一条门禁结论，severity 取值 high/medium/low。
type finding struct {
	RuleID   string `json:"rule_id"`
	Severity string `json:"severity"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Summary  string `json:"summary"`
	Evidence string `json:"evidence,omitempty"`
}

type severityCounts struct {
	High   int `json:"high"`
	Medium int `json:"medium"`
	Low    int `json:"low"`
}

// policy 是门禁策略，来自 --policy 指定的 JSON 文件；未指定时使用内置默认策略。
type policy struct {
	Version             int      `json:"version"`
	FailOn              string   `json:"fail_on"`
	RequiredFiles       []string `json:"required_files"`
	ForbiddenModules    []string `json:"forbidden_modules"`
	ForbiddenExtensions []string `json:"forbidden_extensions"`
	MaxFileBytes        int64    `json:"max_file_bytes"`
}

func builtinPolicy() policy {
	return policy{
		Version:             1,
		FailOn:              severityHigh,
		RequiredFiles:       []string{"LICENSE", "README.md"},
		ForbiddenModules:    []string{"github.com/golang/mock"},
		ForbiddenExtensions: []string{".pem", ".key", ".p12", ".pfx"},
		MaxFileBytes:        defaultMaxFileBytes,
	}
}

// loadPolicy 读取并校验策略文件；absent 或字段缺省时回填内置默认值。
func loadPolicy(path, overrideFailOn string) (policy, error) {
	pol := builtinPolicy()
	if strings.TrimSpace(path) != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return policy{}, fmt.Errorf("读取策略文件失败: %w", err)
		}
		if err := json.Unmarshal(raw, &pol); err != nil {
			return policy{}, fmt.Errorf("解析策略文件失败: %w", err)
		}
	}
	if strings.TrimSpace(overrideFailOn) != "" {
		pol.FailOn = overrideFailOn
	}
	failOn, err := normalizeFailOn(pol.FailOn)
	if err != nil {
		return policy{}, err
	}
	pol.FailOn = failOn
	if pol.MaxFileBytes <= 0 {
		pol.MaxFileBytes = defaultMaxFileBytes
	}
	return pol, nil
}

// checkResult 是单个检查项（vet/test/rules/compliance）的机器可读结果。
type checkResult struct {
	Name     string    `json:"name"`
	Passed   bool      `json:"passed"`
	Summary  string    `json:"summary"`
	Findings []finding `json:"findings,omitempty"`
	Output   string    `json:"output,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// gateReport 是一次门禁判定的机器可读结果。
type gateReport struct {
	GeneratedAt   string         `json:"generated_at"`
	TargetDir     string         `json:"target_dir"`
	ProviderMode  string         `json:"provider_mode"`
	PolicyVersion int            `json:"policy_version"`
	FailOn        string         `json:"fail_on"`
	Checks        []checkResult  `json:"checks"`
	Findings      []finding      `json:"findings"`
	Counts        severityCounts `json:"counts"`
	Errors        []string       `json:"errors,omitempty"`
	Blocked       bool           `json:"blocked"`
	Verdict       string         `json:"verdict"`
	Report        string         `json:"report,omitempty"`
}

func sortFindings(findings []finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		ri, rj := severityRank(findings[i].Severity), severityRank(findings[j].Severity)
		if ri != rj {
			return ri > rj
		}
		if findings[i].RuleID != findings[j].RuleID {
			return findings[i].RuleID < findings[j].RuleID
		}
		if findings[i].File != findings[j].File {
			return findings[i].File < findings[j].File
		}
		return findings[i].Line < findings[j].Line
	})
}

func countSeverities(findings []finding) severityCounts {
	var c severityCounts
	for _, f := range findings {
		switch f.Severity {
		case severityHigh:
			c.High++
		case severityMedium:
			c.Medium++
		case severityLow:
			c.Low++
		}
	}
	return c
}

// shouldBlock 判断是否存在达到或超过门禁级别的结论（none 永不阻断）。
func shouldBlock(findings []finding, failOn string) bool {
	threshold := severityRank(failOn)
	if threshold == 0 {
		return false
	}
	for _, f := range findings {
		if severityRank(f.Severity) >= threshold {
			return true
		}
	}
	return false
}

// mdCell 转义 Markdown 表格单元格内容。
func mdCell(s string) string {
	replacer := strings.NewReplacer("|", "\\|", "\n", " ", "\r", " ")
	return strings.TrimSpace(replacer.Replace(s))
}

// renderGateMarkdown 渲染门禁报告（结论 + 检查项 + 阻断明细 + 采集错误）。
func renderGateMarkdown(targetDir string, policyVersion int, failOn string, checks []checkResult, errs []string) string {
	var findings []finding
	for _, c := range checks {
		findings = append(findings, c.Findings...)
	}
	sortFindings(findings)
	counts := countSeverities(findings)
	blocked := shouldBlock(findings, failOn)

	verdict := "PASS（放行）"
	if blocked {
		verdict = "BLOCKED（阻断）"
	}

	var b strings.Builder
	b.WriteString("# pr-gate 代码安全与合规门禁报告\n\n")
	fmt.Fprintf(&b, "- **目标目录**: `%s`\n", targetDir)
	fmt.Fprintf(&b, "- **策略版本**: v%d（fail-on: %s）\n", policyVersion, failOn)
	fmt.Fprintf(&b, "- **判定**: **%s**\n", verdict)
	fmt.Fprintf(&b, "- **风险统计**: high %d / medium %d / low %d\n", counts.High, counts.Medium, counts.Low)

	b.WriteString("\n## 检查项\n\n")
	b.WriteString("| 检查 | 结果 | 说明 |\n")
	b.WriteString("|------|------|------|\n")
	for _, c := range checks {
		status := "通过"
		switch {
		case c.Error != "":
			status = "执行错误"
		case !c.Passed:
			status = "未通过"
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", mdCell(c.Name), status, mdCell(c.Summary))
	}

	b.WriteString("\n## 阻断明细\n\n")
	if len(findings) == 0 {
		b.WriteString("未检出安全或合规问题。\n")
	} else {
		b.WriteString("| 级别 | 规则 | 文件 | 行 | 说明 | 证据 |\n")
		b.WriteString("|------|------|------|----|------|------|\n")
		for _, f := range findings {
			fmt.Fprintf(&b, "| %s | %s | `%s` | %d | %s | %s |\n",
				strings.ToUpper(f.Severity), f.RuleID, mdCell(f.File), f.Line, mdCell(f.Summary), mdCell(f.Evidence))
		}
	}

	if len(errs) > 0 {
		b.WriteString("\n## 采集错误（fail-closed）\n\n")
		for _, e := range errs {
			fmt.Fprintf(&b, "- %s\n", mdCell(e))
		}
	}
	return b.String()
}
