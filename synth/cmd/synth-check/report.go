package main

import (
	"fmt"
	"strings"
)

// Report 汇总一次校验的统计与失败项。
type Report struct {
	MarkdownFiles int
	LinksChecked  int
	Version       string
	Checks        int
	Failures      []string
	Infos         []string
}

// Merge 把另一份报告并入当前报告。
func (r *Report) Merge(other Report) {
	r.MarkdownFiles += other.MarkdownFiles
	r.LinksChecked += other.LinksChecked
	r.Checks += other.Checks
	if other.Version != "" {
		r.Version = other.Version
	}
	r.Failures = append(r.Failures, other.Failures...)
	r.Infos = append(r.Infos, other.Infos...)
}

// OK 表示没有任何失败项。
func (r *Report) OK() bool { return len(r.Failures) == 0 }

// Print 输出人类可读的报告；maxReport 为 0 时不限制失败条数。
func (r *Report) Print(verbose bool, maxReport int) {
	fmt.Println("synth-check — 文档死链与版本一致性")
	if r.MarkdownFiles > 0 || r.LinksChecked > 0 {
		fmt.Printf("  Markdown 文件: %d，相对链接: %d，校验项: %d\n", r.MarkdownFiles, r.LinksChecked, r.Checks)
	}
	if r.Version != "" {
		fmt.Printf("  版本真值 (synth/pkg/agent.go const Version): %s\n", r.Version)
	}
	if verbose {
		for _, info := range r.Infos {
			fmt.Printf("OK: %s\n", info)
		}
	}
	if r.OK() {
		fmt.Println("结果: 通过")
		return
	}

	limit := len(r.Failures)
	if maxReport > 0 && limit > maxReport {
		limit = maxReport
	}
	fmt.Printf("结果: 失败（%d 项）\n", len(r.Failures))
	for _, failure := range r.Failures[:limit] {
		fmt.Printf("  FAIL: %s\n", failure)
	}
	if limit < len(r.Failures) {
		fmt.Printf("  ... 其余 %d 项已省略（--max-report 0 可查看全部）\n", len(r.Failures)-limit)
	}
	fmt.Println()
	fmt.Println("提示: 修复真实死链或版本漂移；不要通过放宽校验绕过。")
}

// addFailure 记录一条失败并返回它，便于调用处继续汇总。
func (r *Report) addFailure(format string, args ...any) {
	r.Failures = append(r.Failures, fmt.Sprintf(format, args...))
}

// addInfo 记录一条通过项（-v 时输出）。
func (r *Report) addInfo(format string, args ...any) {
	r.Infos = append(r.Infos, fmt.Sprintf(format, args...))
}

// summarizeTargets 把路径列表压缩成一行，供失败信息展示。
func summarizeTargets(targets []string) string {
	if len(targets) == 0 {
		return ""
	}
	return strings.Join(targets, ", ")
}
