package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckArchitectureBudget_PassAndFail(t *testing.T) {
	// 1. 合成合规仓库
	okRoot := t.TempDir()
	agentDir := filepath.Join(okRoot, "synth", "internal", "agent")
	if err := os.MkdirAll(filepath.Join(agentDir, "a2a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(okRoot, "synth", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(okRoot, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(okRoot, "docs", "README.md"), []byte("# ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(okRoot, "go.work"), []byte("go 1.26.0\nuse .\nuse ./wasm\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(okRoot, "synth", "pkg", "api_surface.golden"), []byte("# header\ntype A struct{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rep, err := checkArchitectureBudgetAt(okRoot)
	if err != nil {
		t.Fatalf("checkArchitectureBudgetAt(okRoot) error: %v", err)
	}
	if !rep.OK() || rep.Checks != 4 {
		t.Fatalf("期望 4 项全通过，实际 checks=%d failures=%v", rep.Checks, rep.Failures)
	}

	// 2. 合成超标仓库（子目录、use、符号、一级文档全部超限）
	badRoot := t.TempDir()
	badAgent := filepath.Join(badRoot, "synth", "internal", "agent")
	for i := 0; i < budgetMaxAgentSubdirs+1; i++ {
		if err := os.MkdirAll(filepath.Join(badAgent, fmt.Sprintf("sub-%02d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(badRoot, "synth", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	badDocs := filepath.Join(badRoot, "docs")
	if err := os.MkdirAll(badDocs, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < budgetMaxTopLevelDocs+1; i++ {
		if err := os.WriteFile(filepath.Join(badDocs, fmt.Sprintf("doc-%02d.md", i)), []byte("# d\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var gw strings.Builder
	gw.WriteString("go 1.26.0\n")
	for i := 0; i < budgetMaxWorkspaceUses+1; i++ {
		fmt.Fprintf(&gw, "use ./m%d\n", i)
	}
	if err := os.WriteFile(filepath.Join(badRoot, "go.work"), []byte(gw.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	var golden strings.Builder
	golden.WriteString("# header\n")
	for i := 0; i < budgetMaxAPISurfaceLines+1; i++ {
		fmt.Fprintf(&golden, "type T%d int\n", i)
	}
	if err := os.WriteFile(filepath.Join(badRoot, "synth", "pkg", "api_surface.golden"), []byte(golden.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	badRep, err := checkArchitectureBudgetAt(badRoot)
	if err != nil {
		t.Fatalf("checkArchitectureBudgetAt(badRoot) error: %v", err)
	}
	if len(badRep.Failures) != 4 {
		t.Fatalf("期望 4 项超标失败，实际 %d: %v", len(badRep.Failures), badRep.Failures)
	}
}
