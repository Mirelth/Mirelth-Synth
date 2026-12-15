package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// evalFixture 在临时目录构造一套完整的 docs/evals/ 与 manifest.json，
// 返回根目录路径与各文件对应的 sha256。
func evalFixture(t *testing.T, override map[string]string) string {
	t.Helper()
	files := make(map[string]string)
	type manifestItem struct {
		File        string   `json:"file"`
		Count       int      `json:"count"`
		SHA256      string   `json:"sha256"`
		HoldoutCnt  int      `json:"holdout_count"`
		HoldoutRate float64  `json:"holdout_rate"`
		HoldoutIDs  []string `json:"holdout_ids"`
		VisibleIDs  []string `json:"visible_ids"`
	}
	var manifestFiles []manifestItem

	for i, name := range evalRegistryFiles {
		rel := "docs/evals/" + name
		content, ok := override[rel]
		if !ok {
			// 默认构造 10 条样本，其中 4 条 holdout（40% >= 30%）
			items := make([]map[string]any, 0, 10)
			for j := 0; j < 10; j++ {
				items = append(items, map[string]any{
					"id":      fmt.Sprintf("item-%d-%02d", i, j),
					"holdout": j < 4,
				})
			}
			raw, err := json.MarshalIndent(items, "", "  ")
			if err != nil {
				t.Fatalf("序列化测试题面失败: %v", err)
			}
			content = string(raw)
		}
		files[rel] = content
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
		manifestFiles = append(manifestFiles, manifestItem{
			File:        rel,
			Count:       10,
			SHA256:      sum,
			HoldoutCnt:  4,
			HoldoutRate: 0.4,
		})
	}

	if mContent, ok := override["docs/evals/manifest.json"]; ok {
		files["docs/evals/manifest.json"] = mContent
	} else {
		mRaw, err := json.MarshalIndent(map[string]any{
			"schema": "synth-eval-registry/v1",
			"files":  manifestFiles,
		}, "", " ")
		if err != nil {
			t.Fatalf("序列化 manifest.json 失败: %v", err)
		}
		files["docs/evals/manifest.json"] = string(mRaw)
	}

	return writeFixture(t, files)
}

func TestEvalManifestVerify_Pass(t *testing.T) {
	root := evalFixture(t, nil)
	report, err := verifyEvalManifestAt(root)
	if err != nil {
		t.Fatalf("verifyEvalManifestAt: %v", err)
	}
	if !report.OK() {
		t.Fatalf("台账一致时不应失败: %v", report.Failures)
	}
	if report.Checks == 0 {
		t.Fatal("Checks 应大于 0")
	}
}

func TestEvalManifestVerify_DetectsDrift(t *testing.T) {
	root := evalFixture(t, nil)
	// 修改其中一个题面文件模拟漂移
	target := filepath.Join(root, "docs", "evals", "long-horizon-v1.json")
	modified := `[{"id":"lh-1","holdout":true},{"id":"lh-2","holdout":false},{"id":"lh-3","holdout":false}]`
	if err := os.WriteFile(target, []byte(modified), 0o644); err != nil {
		t.Fatalf("写入修改文件失败: %v", err)
	}

	report, err := verifyEvalManifestAt(root)
	if err != nil {
		t.Fatalf("verifyEvalManifestAt: %v", err)
	}
	if report.OK() {
		t.Fatal("题面 sha256 漂移应失败")
	}
	joined := strings.Join(report.Failures, "\n")
	if !strings.Contains(joined, "题面漂移") || !strings.Contains(joined, "long-horizon-v1.json") {
		t.Fatalf("失败信息应包含题面漂移与文件名，实际: %v", report.Failures)
	}
}

func TestEvalManifestVerify_MissingManifest(t *testing.T) {
	root := evalFixture(t, nil)
	if err := os.Remove(filepath.Join(root, "docs", "evals", "manifest.json")); err != nil {
		t.Fatalf("删除 manifest.json 失败: %v", err)
	}

	report, err := verifyEvalManifestAt(root)
	if err != nil {
		t.Fatalf("verifyEvalManifestAt: %v", err)
	}
	if report.OK() {
		t.Fatal("缺少 manifest.json 应失败")
	}
	if !strings.Contains(strings.Join(report.Failures, "\n"), "manifest.json 不存在") {
		t.Fatalf("失败信息应提示 manifest.json 不存在，实际: %v", report.Failures)
	}
}

func TestEvalManifestVerify_DeletedManifestEntry(t *testing.T) {
	root := evalFixture(t, map[string]string{
		"docs/evals/manifest.json": `{"schema":"synth-eval-registry/v1","files":[{"file":"docs/evals/extra-old-v1.json","sha256":"000000000000"}]}`,
	})

	report, err := verifyEvalManifestAt(root)
	if err != nil {
		t.Fatalf("verifyEvalManifestAt: %v", err)
	}
	if report.OK() {
		t.Fatal("台账存在多余已删文件条目应失败")
	}
	joined := strings.Join(report.Failures, "\n")
	if !strings.Contains(joined, "台账条目对应文件被删除") {
		t.Fatalf("失败信息应提示台账条目对应文件被删除，实际: %v", report.Failures)
	}
}

func TestEvalManifestCheck_Pass(t *testing.T) {
	root := evalFixture(t, nil)
	report, err := checkEvalManifestStructureAt(root)
	if err != nil {
		t.Fatalf("checkEvalManifestStructureAt: %v", err)
	}
	if !report.OK() {
		t.Fatalf("结构合规时不应失败: %v", report.Failures)
	}
	if len(report.Infos) != len(evalRegistryFiles) {
		t.Fatalf("Infos = %d，期望 %d", len(report.Infos), len(evalRegistryFiles))
	}
}

func TestEvalManifestCheck_HoldoutRateBelow30(t *testing.T) {
	// 10 条中仅 2 条 holdout（20% < 30%）
	lowHoldout := `[
		{"id":"a1","holdout":true},{"id":"a2","holdout":true},
		{"id":"a3","holdout":false},{"id":"a4","holdout":false},
		{"id":"a5","holdout":false},{"id":"a6","holdout":false},
		{"id":"a7","holdout":false},{"id":"a8","holdout":false},
		{"id":"a9","holdout":false},{"id":"a10","holdout":false}
	]`
	root := evalFixture(t, map[string]string{
		"docs/evals/gap-tools-v1.json": lowHoldout,
	})

	report, err := checkEvalManifestStructureAt(root)
	if err != nil {
		t.Fatalf("checkEvalManifestStructureAt: %v", err)
	}
	if report.OK() {
		t.Fatal("留出比例 < 30% 应判定为 R4 违规")
	}
	joined := strings.Join(report.Failures, "\n")
	if !strings.Contains(joined, "R4 违规") || !strings.Contains(joined, "gap-tools-v1.json") {
		t.Fatalf("失败信息应包含 R4 违规与文件名，实际: %v", report.Failures)
	}
}

func TestEvalManifestCheck_OverlappingIDs(t *testing.T) {
	overlap := `[
		{"id":"dup-1","holdout":true},
		{"id":"dup-2","holdout":true},
		{"id":"dup-1","holdout":false},
		{"id":"vis-1","holdout":false},
		{"id":"vis-2","holdout":false}
	]`
	root := evalFixture(t, map[string]string{
		"docs/evals/external-general-v1.json": overlap,
	})

	report, err := checkEvalManifestStructureAt(root)
	if err != nil {
		t.Fatalf("checkEvalManifestStructureAt: %v", err)
	}
	if report.OK() {
		t.Fatal("留出与可见 id 重叠应失败")
	}
	joined := strings.Join(report.Failures, "\n")
	if !strings.Contains(joined, "留出/可见 id 重叠") {
		t.Fatalf("失败信息应包含留出/可见 id 重叠，实际: %v", report.Failures)
	}
}

func TestEvalManifestCheck_MissingRegisteredFile(t *testing.T) {
	root := evalFixture(t, nil)
	if err := os.Remove(filepath.Join(root, "docs", "evals", "baseline-probe-v1.json")); err != nil {
		t.Fatalf("删除测试文件失败: %v", err)
	}

	report, err := checkEvalManifestStructureAt(root)
	if err != nil {
		t.Fatalf("checkEvalManifestStructureAt: %v", err)
	}
	if report.OK() {
		t.Fatal("缺少注册文件应失败")
	}
	if !strings.Contains(strings.Join(report.Failures, "\n"), "注册文件缺失") {
		t.Fatalf("失败信息应提示注册文件缺失，实际: %v", report.Failures)
	}
}
