// Command synth-check 是 Synth 仓库的纯 Go 文档与版本校验门。
//
// 它承接原 scripts/check-docs-links.mjs 与 scripts/doc-version-consistency.mjs
// 的职责，不依赖 Node / Python：
//
//  1. Markdown 相对链接死链校验（文件与目录必须真实存在，按大小写精确匹配）。
//  2. 版本一致性校验：synth/pkg/agent.go 的 const Version 为唯一真值，
//     synth/VERSION、Helm values/Chart 与文档版本锚点必须与之相等。
//
// 用法（在仓库根或 synth/ 下均可）：
//
//	go run ./synth/cmd/synth-check          # 仓库根
//	cd synth && go run ./cmd/synth-check    # synth 目录
//
// 退出码：0 通过；1 存在失败项；2 参数或运行错误。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	root := flag.String("root", ".", "扫描根目录；默认从当前目录向上查找仓库根（含 synth/pkg/agent.go 与 go.mod）")
	checkLinks := flag.Bool("links", true, "校验 Markdown 相对链接")
	checkVersion := flag.Bool("version", true, "校验版本真值与文档锚点")
	checkBudget := flag.Bool("budget", true, "校验架构防膨胀预算（agent 子目录/go.work use/api_surface 符号上限）")
	evalManifestVerify := flag.Bool("eval-manifest-verify", false, "校验题面台账冻结（docs/evals/manifest.json 与磁盘 sha256 对账）")
	evalManifestCheck := flag.Bool("eval-manifest-check", false, "校验题面台账结构（留出比例 ≥30% 与 id 唯一性）")
	verbose := flag.Bool("v", false, "输出逐项通过信息")
	maxReport := flag.Int("max-report", 50, "最多打印的失败条数，0 表示不限制")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "synth-check — 纯 Go 文档死链与版本一致性校验\n\n用法: synth-check [flags]\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	absRoot, err := resolveRoot(*root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "synth-check: %v\n", err)
		os.Exit(2)
	}

	report := Report{Version: ""}
	if *checkLinks {
		linkReport, err := checkLinksAt(absRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "synth-check: 链接校验失败: %v\n", err)
			os.Exit(2)
		}
		report.Merge(linkReport)
	}
	if *checkVersion {
		versionReport, err := checkVersionAt(absRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "synth-check: 版本校验失败: %v\n", err)
			os.Exit(2)
		}
		report.Merge(versionReport)
	}
	if *checkBudget {
		budgetReport, err := checkArchitectureBudgetAt(absRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "synth-check: 架构预算校验失败: %v\n", err)
			os.Exit(2)
		}
		report.Merge(budgetReport)
	}
	if *evalManifestCheck {
		evalCheckReport, err := checkEvalManifestStructureAt(absRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "synth-check: 题面台账结构校验失败: %v\n", err)
			os.Exit(2)
		}
		report.Merge(evalCheckReport)
	}
	if *evalManifestVerify {
		evalVerifyReport, err := verifyEvalManifestAt(absRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "synth-check: 题面冻结台账校验失败: %v\n", err)
			os.Exit(2)
		}
		report.Merge(evalVerifyReport)
	}

	report.Print(*verbose, *maxReport)
	if !report.OK() {
		os.Exit(1)
	}
}

// resolveRoot 解析扫描根目录。默认值 "." 会从当前工作目录向上查找仓库根，
// 因此既支持在仓库根运行，也支持在 synth/ 子目录运行。
func resolveRoot(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if root != "." {
		info, statErr := os.Stat(abs)
		if statErr != nil {
			return "", fmt.Errorf("root %q 不可访问: %w", root, statErr)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("root %q 不是目录", root)
		}
		return abs, nil
	}
	for dir := abs; ; dir = filepath.Dir(dir) {
		if isRepoRoot(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
	}
	return "", fmt.Errorf("从 %q 向上未找到仓库根（应包含 go.mod 与 synth/pkg/agent.go）；可用 --root 显式指定", abs)
}

func isRepoRoot(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "synth", "pkg", "agent.go")); err != nil {
		return false
	}
	return true
}
