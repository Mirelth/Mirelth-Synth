package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// versionSource 是版本真值的唯一来源（Single Source of Truth）。
const versionSource = "synth/pkg/agent.go"

var (
	versionConstRe = regexp.MustCompile(`(?m)^\s*const\s+Version\s*=\s*"([^"]+)"`)
	semverRe       = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	helmImageTagRe = regexp.MustCompile(`(?m)^\s*tag:\s*"v?([0-9]+\.[0-9]+\.[0-9]+)"`)
	helmAppVerRe   = regexp.MustCompile(`(?m)^\s*appVersion:\s*"v?([0-9]+\.[0-9]+\.[0-9]+)"`)
)

// secondTruth 描述一个必须与真值相等的第二真值文件。
type secondTruth struct {
	file     string
	label    string
	required bool
	extract  func(string) (string, bool)
}

// versionAnchor 描述文档中的“当前版本”锚点。
// 只收录“当前版本”语义；历史发布说明、CHANGELOG、路线图与归档文档不在此列。
type versionAnchor struct {
	file     string
	label    string
	pattern  *regexp.Regexp
	required bool
}

var secondTruths = []secondTruth{
	{
		file:     "synth/VERSION",
		label:    "synth/VERSION",
		required: true,
		extract: func(content string) (string, bool) {
			return strings.TrimSpace(content), strings.TrimSpace(content) != ""
		},
	},
	{
		file:     "synth/deploy/helm/synth/values.yaml",
		label:    "helm values.yaml (image.tag)",
		required: false,
		extract: func(content string) (string, bool) {
			return firstGroup(helmImageTagRe, content)
		},
	},
	{
		file:     "synth/deploy/helm/synth/Chart.yaml",
		label:    "helm Chart.yaml (appVersion)",
		required: false,
		extract: func(content string) (string, bool) {
			return firstGroup(helmAppVerRe, content)
		},
	},
}

var versionAnchors = []versionAnchor{
	{
		file:     "README.md",
		label:    "README.md 版本徽章",
		pattern:  regexp.MustCompile(`badge/version-([0-9]+\.[0-9]+\.[0-9]+)-`),
		required: true,
	},
	{
		file:     "README.zh-CN.md",
		label:    "README.zh-CN.md 版本徽章",
		pattern:  regexp.MustCompile(`badge/version-([0-9]+\.[0-9]+\.[0-9]+)-`),
		required: true,
	},
	{
		file:     "synth/docs/版本规范.md",
		label:    "synth/docs/版本规范.md「当前版本」",
		pattern:  regexp.MustCompile("当前版本：`([0-9]+\\.[0-9]+\\.[0-9]+)`"),
		required: true,
	},
	{
		file:     "synth/docs/版本规范.md",
		label:    "synth/docs/版本规范.md 版本表 Go SDK 行",
		pattern:  regexp.MustCompile(`\|\s*Go SDK\s*\|\s*v?([0-9]+\.[0-9]+\.[0-9]+)`),
		required: true,
	},
	{
		file:     "docs/部署指南.md",
		label:    "docs/部署指南.md 镜像 tag",
		pattern:  regexp.MustCompile(`镜像 tag v([0-9]+\.[0-9]+\.[0-9]+)`),
		required: true,
	},
}

// checkVersionAt 校验版本真值、第二真值与文档锚点的一致性。
func checkVersionAt(root string) (Report, error) {
	report := Report{}
	agentPath := filepath.Join(root, filepath.FromSlash(versionSource))
	content, err := os.ReadFile(agentPath)
	if err != nil {
		return report, fmt.Errorf("无法读取版本真值 %s: %w", versionSource, err)
	}
	truth, ok := firstGroup(versionConstRe, string(content))
	if !ok {
		return report, fmt.Errorf("%s 中未找到 `const Version = \"x.y.z\"`", versionSource)
	}
	if !semverRe.MatchString(truth) {
		return report, fmt.Errorf("%s 的 const Version = %q 不是合法语义化版本 MAJOR.MINOR.PATCH", versionSource, truth)
	}
	report.Version = truth
	report.addInfo("版本真值 %s = %s", versionSource, truth)

	for _, item := range secondTruths {
		path := filepath.Join(root, filepath.FromSlash(item.file))
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			if item.required {
				report.addFailure("%s 读取失败: %v", item.label, readErr)
			} else {
				report.addInfo("%s 不存在，跳过（可选）", item.label)
			}
			continue
		}
		got, matched := item.extract(string(data))
		if !matched {
			report.addFailure("%s 中未找到版本号", item.label)
			continue
		}
		report.Checks++
		if got != truth {
			report.addFailure("%s = %s，应等于真值 %s", item.label, got, truth)
			continue
		}
		report.addInfo("%s = %s", item.label, got)
	}

	for _, anchor := range versionAnchors {
		path := filepath.Join(root, filepath.FromSlash(anchor.file))
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			if anchor.required {
				report.addFailure("%s 读取失败: %v", anchor.label, readErr)
			} else {
				report.addInfo("%s 不存在，跳过（可选）", anchor.label)
			}
			continue
		}
		got, matched := firstGroup(anchor.pattern, string(data))
		if !matched {
			report.addFailure("%s 中未找到版本锚点 %s", anchor.label, anchor.pattern.String())
			continue
		}
		report.Checks++
		if got != truth {
			report.addFailure("%s 标注 %s，应等于真值 %s", anchor.label, got, truth)
			continue
		}
		report.addInfo("%s = %s", anchor.label, got)
	}

	// 版本 minor 必须有一份对应的 CHANGELOG：synth/docs/CHANGELOG-v<major>.<minor>.md。
	changelog := fmt.Sprintf("synth/docs/CHANGELOG-v%s.md", majorMinor(truth))
	report.Checks++
	if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(changelog))); statErr != nil {
		report.addFailure("缺少 %s（版本真值 %s 应有对应 CHANGELOG）", changelog, truth)
	} else {
		report.addInfo("%s 存在", changelog)
	}

	return report, nil
}

func firstGroup(re *regexp.Regexp, content string) (string, bool) {
	match := re.FindStringSubmatch(content)
	if len(match) < 2 {
		return "", false
	}
	return match[1], true
}

func majorMinor(version string) string {
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return version
	}
	return parts[0] + "." + parts[1]
}
