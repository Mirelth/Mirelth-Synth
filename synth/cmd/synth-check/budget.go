package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// 架构防膨胀预算上限（随着 v9 后续阶段收敛只许调低、不许随意放宽）。
	budgetMaxAgentSubdirs    = 12
	budgetMaxWorkspaceUses   = 4
	budgetMaxAPISurfaceLines = 180
	budgetMaxTopLevelDocs    = 20
)

// checkArchitectureBudgetAt 校验仓库防膨胀预算：
//  1. synth/internal/agent/ 直接子目录数；
//  2. go.work 中活跃的 use 模块数；
//  3. synth/pkg/api_surface.golden 中的导出符号行数；
//  4. docs/ 一级目录中的 .md 文档数。
func checkArchitectureBudgetAt(absRoot string) (Report, error) {
	rep := Report{}

	agentDir := filepath.Join(absRoot, "synth", "internal", "agent")
	entries, err := os.ReadDir(agentDir)
	if err != nil {
		return rep, fmt.Errorf("读取 %s 失败: %w", agentDir, err)
	}
	subdirs := 0
	for _, e := range entries {
		if e.IsDir() {
			subdirs++
		}
	}
	rep.Checks++
	if subdirs > budgetMaxAgentSubdirs {
		rep.addFailure("架构预算超标: synth/internal/agent/ 子目录数 = %d，上限 %d", subdirs, budgetMaxAgentSubdirs)
	} else {
		rep.addInfo("架构预算通过: synth/internal/agent/ 子目录数 %d <= %d", subdirs, budgetMaxAgentSubdirs)
	}

	goWorkPath := filepath.Join(absRoot, "go.work")
	goWorkRaw, err := os.ReadFile(goWorkPath)
	if err != nil {
		return rep, fmt.Errorf("读取 %s 失败: %w", goWorkPath, err)
	}
	uses := 0
	for _, line := range strings.Split(string(goWorkRaw), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "use ") {
			uses++
		}
	}
	rep.Checks++
	if uses > budgetMaxWorkspaceUses {
		rep.addFailure("架构预算超标: go.work use 模块数 = %d，上限 %d", uses, budgetMaxWorkspaceUses)
	} else {
		rep.addInfo("架构预算通过: go.work use 模块数 %d <= %d", uses, budgetMaxWorkspaceUses)
	}

	goldenPath := filepath.Join(absRoot, "synth", "pkg", "api_surface.golden")
	goldenRaw, err := os.ReadFile(goldenPath)
	if err != nil {
		return rep, fmt.Errorf("读取 %s 失败: %w", goldenPath, err)
	}
	symbols := 0
	for _, line := range strings.Split(string(goldenRaw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		symbols++
	}
	rep.Checks++
	if symbols > budgetMaxAPISurfaceLines {
		rep.addFailure("架构预算超标: synth/pkg/api_surface.golden 符号数 = %d，上限 %d", symbols, budgetMaxAPISurfaceLines)
	} else {
		rep.addInfo("架构预算通过: synth/pkg/api_surface.golden 符号数 %d <= %d", symbols, budgetMaxAPISurfaceLines)
	}

	docsDir := filepath.Join(absRoot, "docs")
	docEntries, err := os.ReadDir(docsDir)
	if err != nil {
		return rep, fmt.Errorf("读取 %s 失败: %w", docsDir, err)
	}
	topDocs := 0
	for _, e := range docEntries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			topDocs++
		}
	}
	rep.Checks++
	if topDocs > budgetMaxTopLevelDocs {
		rep.addFailure("架构预算超标: docs/ 一级文档数 = %d，上限 %d", topDocs, budgetMaxTopLevelDocs)
	} else {
		rep.addInfo("架构预算通过: docs/ 一级文档数 %d <= %d", topDocs, budgetMaxTopLevelDocs)
	}

	return rep, nil
}
