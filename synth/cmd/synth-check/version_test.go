package main

import (
	"strings"
	"testing"
)

// versionFixture 构造一个版本完全一致的最小仓库。
func versionFixture(truth string) map[string]string {
	return map[string]string{
		"synth/pkg/agent.go": "package synth\n\nconst Version = \"" + truth + "\"\n",
		"synth/VERSION":      truth + "\n",
		"README.md":          "![version](https://img.shields.io/badge/version-" + truth + "-blue)\n",
		"README.zh-CN.md":    "![version](https://img.shields.io/badge/version-" + truth + "-blue)\n",
		"synth/docs/版本规范.md": "当前版本：`" + truth + "`\n\n| 组件 | 版本 |\n|------|------|\n| Go SDK | v" + truth + " |\n",
		"docs/部署指南.md":       "镜像 tag v" + truth + "\n",
		"synth/docs/CHANGELOG-v" + majorMinor(truth) + ".md": "# CHANGELOG\n",
		"synth/deploy/helm/synth/values.yaml":                "image:\n  tag: \"v" + truth + "\"\n",
		"synth/deploy/helm/synth/Chart.yaml":                 "appVersion: \"" + truth + "\"\n",
	}
}

func TestCheckVersionConsistent(t *testing.T) {
	root := writeFixture(t, versionFixture("8.0.0"))

	report, err := checkVersionAt(root)
	if err != nil {
		t.Fatalf("checkVersionAt: %v", err)
	}
	if !report.OK() {
		t.Fatalf("版本一致时不应失败: %v", report.Failures)
	}
	if report.Version != "8.0.0" {
		t.Fatalf("Version = %q，期望 8.0.0", report.Version)
	}
}

func TestCheckVersionDetectsSecondTruthDrift(t *testing.T) {
	files := versionFixture("8.0.0")
	files["synth/VERSION"] = "7.9.0\n"
	root := writeFixture(t, files)

	report, err := checkVersionAt(root)
	if err != nil {
		t.Fatalf("checkVersionAt: %v", err)
	}
	if report.OK() {
		t.Fatal("synth/VERSION 漂移应失败")
	}
	if !strings.Contains(report.Failures[0], "synth/VERSION") {
		t.Fatalf("失败项未指向 synth/VERSION: %v", report.Failures)
	}
}

func TestCheckVersionDetectsAnchorDrift(t *testing.T) {
	files := versionFixture("8.0.0")
	files["synth/docs/版本规范.md"] = "当前版本：`7.9.0`\n\n| Go SDK | v8.0.0 |\n"
	root := writeFixture(t, files)

	report, err := checkVersionAt(root)
	if err != nil {
		t.Fatalf("checkVersionAt: %v", err)
	}
	if report.OK() {
		t.Fatal("文档锚点漂移应失败")
	}
	if !strings.Contains(strings.Join(report.Failures, "\n"), "版本规范") {
		t.Fatalf("失败项未指向版本规范: %v", report.Failures)
	}
}

func TestCheckVersionDetectsMissingAnchor(t *testing.T) {
	files := versionFixture("8.0.0")
	delete(files, "docs/部署指南.md")
	root := writeFixture(t, files)

	report, err := checkVersionAt(root)
	if err != nil {
		t.Fatalf("checkVersionAt: %v", err)
	}
	if report.OK() {
		t.Fatal("缺失必需锚点文件应失败")
	}
}

func TestCheckVersionDetectsMissingChangelog(t *testing.T) {
	files := versionFixture("8.0.0")
	delete(files, "synth/docs/CHANGELOG-v8.0.md")
	root := writeFixture(t, files)

	report, err := checkVersionAt(root)
	if err != nil {
		t.Fatalf("checkVersionAt: %v", err)
	}
	if report.OK() {
		t.Fatal("缺少 CHANGELOG 应失败")
	}
}

func TestCheckVersionRejectsInvalidSemver(t *testing.T) {
	root := writeFixture(t, map[string]string{
		"synth/pkg/agent.go": "package synth\n\nconst Version = \"v8\"\n",
	})
	if _, err := checkVersionAt(root); err == nil {
		t.Fatal("非法语义化版本应返回错误")
	}
}

func TestCheckVersionRejectsMissingVersionConst(t *testing.T) {
	root := writeFixture(t, map[string]string{
		"synth/pkg/agent.go": "package synth\n\nvar Version = \"8.0.0\"\n",
	})
	if _, err := checkVersionAt(root); err == nil {
		t.Fatal("缺少 const Version 应返回错误")
	}
}

func TestHelmSecondTruths(t *testing.T) {
	files := versionFixture("8.0.0")
	root := writeFixture(t, files)

	report, err := checkVersionAt(root)
	if err != nil {
		t.Fatalf("checkVersionAt: %v", err)
	}
	if !report.OK() {
		t.Fatalf("Helm 版本一致时不应失败: %v", report.Failures)
	}

	files["synth/deploy/helm/synth/Chart.yaml"] = "appVersion: \"7.0.0\"\n"
	root = writeFixture(t, files)
	report, err = checkVersionAt(root)
	if err != nil {
		t.Fatalf("checkVersionAt: %v", err)
	}
	if report.OK() {
		t.Fatal("Helm appVersion 漂移应失败")
	}
}

func TestHelmSecondTruthsRequired(t *testing.T) {
	files := versionFixture("8.0.0")
	delete(files, "synth/deploy/helm/synth/values.yaml")
	root := writeFixture(t, files)

	report, err := checkVersionAt(root)
	if err != nil {
		t.Fatalf("checkVersionAt: %v", err)
	}
	if report.OK() {
		t.Fatal("缺少 Helm values.yaml 应失败（第二真值已改为必需）")
	}
}
