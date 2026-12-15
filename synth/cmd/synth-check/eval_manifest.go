package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
)

const minHoldoutRate = 0.30

// evalRegistryFiles 为 V7 弧线题面冻结台账中注册的评测集文件名清单。
var evalRegistryFiles = []string{
	"long-horizon-v1.json",
	"gap-tools-v1.json",
	"adversarial-holdout-v1.json",
	"external-general-v1.json",
	"judge-calibration-v1.json",
	"baseline-probe-v1.json",
	"embedding-corpus-v1.json",
}

type evalItem struct {
	ID      string `json:"id"`
	Holdout bool   `json:"holdout"`
}

type evalEntry struct {
	File         string
	Count        int
	SHA256       string
	HoldoutCount int
	HoldoutRate  float64
	HoldoutIDs   []string
	VisibleIDs   []string
}

type manifestDoc struct {
	Schema string          `json:"schema"`
	Files  []manifestEntry `json:"files"`
}

type manifestEntry struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
}

// buildEvalEntries 读取全部注册题面文件并计算 sha256 与留出/可见子集统计，
// 同时校验 R4 留出比例下限（>= 30%）与 id 不重叠。
func buildEvalEntries(root string) ([]evalEntry, []string, error) {
	evalsDir := filepath.Join(root, "docs", "evals")
	entries := make([]evalEntry, 0, len(evalRegistryFiles))
	var failures []string

	for _, name := range evalRegistryFiles {
		relFile := "docs/evals/" + name
		fullPath := filepath.Join(evalsDir, name)
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			if os.IsNotExist(err) {
				failures = append(failures, fmt.Sprintf("注册文件缺失: %s", relFile))
				continue
			}
			return nil, nil, fmt.Errorf("读取 %s: %w", relFile, err)
		}

		var items []evalItem
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, nil, fmt.Errorf("解析 %s JSON 失败: %w", relFile, err)
		}

		var hold, vis []string
		for _, it := range items {
			if it.Holdout {
				hold = append(hold, it.ID)
			} else {
				vis = append(vis, it.ID)
			}
		}
		sort.Strings(hold)
		sort.Strings(vis)

		rate := 0.0
		if len(items) > 0 {
			rate = math.Round(float64(len(hold))/float64(len(items))*10000) / 10000
		}

		sum := fmt.Sprintf("%x", sha256.Sum256(raw))
		entry := evalEntry{
			File:         relFile,
			Count:        len(items),
			SHA256:       sum,
			HoldoutCount: len(hold),
			HoldoutRate:  rate,
			HoldoutIDs:   hold,
			VisibleIDs:   vis,
		}
		entries = append(entries, entry)

		if entry.Count > 0 && entry.HoldoutRate < minHoldoutRate {
			failures = append(failures, fmt.Sprintf("R4 违规：%s 留出比例 %.2f%% < 30%%", entry.File, entry.HoldoutRate*100))
		}
		if hasIDOverlap(entry.HoldoutIDs, entry.VisibleIDs) {
			failures = append(failures, fmt.Sprintf("%s 留出/可见 id 重叠", entry.File))
		}
	}

	return entries, failures, nil
}

func hasIDOverlap(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(a))
	for _, id := range a {
		set[id] = struct{}{}
	}
	for _, id := range b {
		if _, ok := set[id]; ok {
			return true
		}
	}
	return false
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

// checkEvalManifestStructureAt 执行题面台账结构自检（等价原 eval-manifest.py --check）。
func checkEvalManifestStructureAt(root string) (Report, error) {
	var report Report
	entries, failures, err := buildEvalEntries(root)
	if err != nil {
		return report, err
	}
	report.Checks += len(evalRegistryFiles)
	report.Failures = append(report.Failures, failures...)
	if len(failures) == 0 {
		for _, e := range entries {
			report.addInfo("%s: %d 条，留出 %d (%.0f%%)", e.File, e.Count, e.HoldoutCount, e.HoldoutRate*100)
		}
	}
	return report, nil
}

// verifyEvalManifestAt 执行题面冻结门对账（等价原 eval-manifest.py --verify）。
func verifyEvalManifestAt(root string) (Report, error) {
	var report Report
	entries, failures, err := buildEvalEntries(root)
	if err != nil {
		return report, err
	}
	report.Checks += len(evalRegistryFiles)
	report.Failures = append(report.Failures, failures...)
	if len(failures) > 0 {
		return report, nil
	}

	manifestPath := filepath.Join(root, "docs", "evals", "manifest.json")
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			report.addFailure("manifest.json 不存在——题面未冻结")
			return report, nil
		}
		return report, fmt.Errorf("读取 docs/evals/manifest.json: %w", err)
	}

	var doc manifestDoc
	if err := json.Unmarshal(rawManifest, &doc); err != nil {
		return report, fmt.Errorf("解析 docs/evals/manifest.json 失败: %w", err)
	}

	registered := make(map[string]manifestEntry, len(doc.Files))
	for _, f := range doc.Files {
		registered[f.File] = f
	}

	entryFiles := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		entryFiles[e.File] = struct{}{}
		report.Checks++
		old, ok := registered[e.File]
		if !ok {
			report.addFailure("未注册文件出现在台账之外: %s", e.File)
			continue
		}
		if old.SHA256 != e.SHA256 {
			report.addFailure("题面漂移 %s: 台账 %s ≠ 实际 %s（一经冻结不得修改，扩充走 *-v2.json）",
				e.File, shortHash(old.SHA256), shortHash(e.SHA256))
		}
	}

	for name := range registered {
		if _, ok := entryFiles[name]; !ok {
			report.Checks++
			report.addFailure("台账条目对应文件被删除: %s", name)
		}
	}

	if report.OK() {
		report.addInfo("题面台账对账通过（%d 个注册文件，sha256 全部一致）", len(entries))
	}
	return report, nil
}
