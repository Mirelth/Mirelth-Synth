// gomod_template_test.go — synth init/plugin 脚手架 go.mod 生成策略测试。
//
// v6.0 复测发现的问题（本组测试锁定修复行为）：
//  1. 模板硬编码 go 1.23 / 框架 v1.0.0，落后框架实际要求（go 1.26）与版本（v6.0.0）
//  2. 根模块的 replace github.com/Mirelth/Mirelth-Synth/pgvector => ../pgvector 不具传递性——
//     生成的独立子项目 import pkg → internal/memory → pgvector 链路无法解析，
//     go mod tidy 直接失败（workspace 模式掩盖了该问题，独立构建必现）
//
// 生成策略：
//   - 从项目目录向上探测框架模块（go.mod 声明 module github.com/Mirelth/Mirelth-Synth）：
//     找到 → emit 相对路径 replace，并连带 pgvector 的 require+replace
//   - 未找到（standalone）→ 不 emit replace，调用方提示依赖 GOPROXY 发布版
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// makeFakeFramework 构造最小假框架布局：<dir>/frame/go.mod(module github.com/Mirelth/Mirelth-Synth/v8)
// + <dir>/pgvector/go.mod + <dir>/frame/wasm/go.mod（根 wasm 子模块，M3 收口后
// 主模块 require 它，脚手架必须同步 emit replace）。
func makeFakeFramework(t *testing.T, dir string) string {
	t.Helper()
	frame := filepath.Join(dir, "frame")
	pgv := filepath.Join(dir, "pgvector")
	wasm := filepath.Join(frame, "wasm")
	for _, d := range []string{frame, pgv, wasm} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	write := func(p, content string) {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	write(filepath.Join(frame, "go.mod"), "module github.com/Mirelth/Mirelth-Synth/v8\n\ngo 1.26\n")
	write(filepath.Join(pgv, "go.mod"), "module github.com/Mirelth/Mirelth-Synth/pgvector\n\ngo 1.26\n")
	write(filepath.Join(wasm, "go.mod"), "module github.com/Mirelth/Mirelth-Synth/wasm\n\ngo 1.26\n")
	return frame
}

// TestBuildGoMod_Standalone 独立目录：无 replace、版本对齐 v6.0.0、go 1.26。
func TestBuildGoMod_Standalone(t *testing.T) {
	tmpDir := t.TempDir()
	content, standalone := buildGoMod("my-agent", filepath.Join(tmpDir, "my-agent"))
	if !standalone {
		t.Error("空目录应判定为 standalone")
	}
	if !strings.Contains(content, "go 1.26") {
		t.Errorf("go.mod 应声明 go 1.26:\n%s", content)
	}
	if !strings.Contains(content, "github.com/Mirelth/Mirelth-Synth/v8 v8.0.0") {
		t.Errorf("go.mod 应包含 require github.com/Mirelth/Mirelth-Synth/v8（SIV 合法占位版本 v8.0.0）:\n%s", content)
	}
	if strings.Contains(content, "replace") {
		t.Errorf("standalone 场景不应包含 replace:\n%s", content)
	}
}

// TestBuildGoMod_InRepoWithPgvector 框架内：emit 多 replace（pgvector 与根 wasm
// 子模块的依赖链闭合）。
func TestBuildGoMod_InRepoWithPgvector(t *testing.T) {
	tmpDir := t.TempDir()
	frame := makeFakeFramework(t, tmpDir)

	content, standalone := buildGoMod("demo", filepath.Join(frame, "demo"))
	if standalone {
		t.Error("框架内应判定为非 standalone")
	}
	for _, want := range []string{
		"go 1.26",
		"github.com/Mirelth/Mirelth-Synth/v8 v8.0.0",
		"github.com/Mirelth/Mirelth-Synth/pgvector v0.0.0",
		"github.com/Mirelth/Mirelth-Synth/wasm v0.0.0",
		"replace github.com/Mirelth/Mirelth-Synth/v8 => ..",
		"replace github.com/Mirelth/Mirelth-Synth/pgvector => ../../pgvector",
		"replace github.com/Mirelth/Mirelth-Synth/wasm => ../wasm",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("go.mod 缺少 %q:\n%s", want, content)
		}
	}
}

// TestBuildGoMod_InRepoWithoutWasmSubmodule 本地框架没有 wasm/ 子模块时
// 不得 emit 指向不存在目录的 wasm replace（避免 tidy 报 replace 目标缺失）。
func TestBuildGoMod_InRepoWithoutWasmSubmodule(t *testing.T) {
	tmpDir := t.TempDir()
	frame := makeFakeFramework(t, tmpDir)
	if err := os.RemoveAll(filepath.Join(frame, "wasm")); err != nil {
		t.Fatalf("移除 wasm 子模块失败: %v", err)
	}

	content, _ := buildGoMod("demo", filepath.Join(frame, "demo"))
	if strings.Contains(content, "Mirelth-Synth/wasm") {
		t.Errorf("本地无 wasm 子模块时不应 emit wasm require/replace:\n%s", content)
	}
}

// TestRunInit_GoModInRepo 端到端：在假框架内 init，生成的 go.mod 可闭合 pgvector 链路。
func TestRunInit_GoModInRepo(t *testing.T) {
	t.Setenv("GOPROXY", "off")
	tmpDir := t.TempDir()
	frame := makeFakeFramework(t, tmpDir)
	origDir, _ := os.Getwd()
	defer func() { _ = os.Chdir(origDir) }()
	if err := os.Chdir(frame); err != nil {
		t.Fatalf("chdir 失败: %v", err)
	}

	if err := runInit([]string{"demo"}); err != nil {
		t.Fatalf("runInit 失败: %v", err)
	}

	mod, err := os.ReadFile(filepath.Join(frame, "demo", "go.mod"))
	if err != nil {
		t.Fatalf("读取 go.mod 失败: %v", err)
	}
	s := string(mod)
	if !strings.Contains(s, "replace github.com/Mirelth/Mirelth-Synth/pgvector") {
		t.Errorf("框架内 init 的 go.mod 必须包含 pgvector replace（否则 tidy 断链）:\n%s", s)
	}
	if !strings.Contains(s, "replace github.com/Mirelth/Mirelth-Synth/wasm") {
		t.Errorf("框架内 init 的 go.mod 必须包含根 wasm 子模块 replace（否则 tidy 去 proxy 拉未发布的 v0.0.0）:\n%s", s)
	}
	if !strings.Contains(s, "go 1.26") {
		t.Errorf("go.mod 应声明 go 1.26:\n%s", s)
	}
}

// TestRunInit_GoModOfflineTidyWithWasmReplace 生成项目在 GOWORK=off + GOPROXY=off
// 下可 tidy + build：证明 wasm 子模块 replace 真正闭合（不依赖 proxy 上尚不存在的
// github.com/Mirelth/Mirelth-Synth/wasm@v0.0.0）。
func TestRunInit_GoModOfflineTidyWithWasmReplace(t *testing.T) {
	tmpDir := t.TempDir()
	frame := makeFakeFramework(t, tmpDir)
	writeFile := func(rel, content string) {
		t.Helper()
		p := filepath.Join(frame, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(p), err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	// 假 wasm 子模块提供可 import 的包（离线可编译，无需 wazero）。
	writeFile(filepath.Join("wasm", "wasm.go"), "package wasm\n\n// Version 假内核版本。\nconst Version = 1\n")
	// 假框架提供 stub 包，模拟生成项目对框架的依赖。
	writeFile(filepath.Join("synth", "stub", "stub.go"), "package stub\n\n// Ping 假框架符号。\nfunc Ping() string { return \"pong\" }\n")

	projectDir := filepath.Join(frame, "demo")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	goMod, _ := buildGoMod("demo", projectDir)
	if err := os.WriteFile(filepath.Join(projectDir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	mainGo := `package main

import (
	rootwasm "github.com/Mirelth/Mirelth-Synth/wasm"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/stub"
)

func main() {
	_ = rootwasm.Version
	_ = stub.Ping()
}
`
	if err := os.WriteFile(filepath.Join(projectDir, "main.go"), []byte(mainGo), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}

	env := setEnvVar(os.Environ(), "GOWORK", "off")
	env = setEnvVar(env, "GOPROXY", "off")
	for _, args := range [][]string{{"mod", "tidy"}, {"build", "./..."}} {
		cmd := exec.Command("go", args...)
		cmd.Dir = projectDir
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("GOWORK=off go %v 失败（wasm replace 未闭合？）: %v\n%s\ngo.mod:\n%s",
				args, err, out, goMod)
		}
	}
}

// TestGenerate_GoModVersion Generate() 与 init 同一策略：go 1.26 + SIV 合法占位版本。
func TestGenerate_GoModVersion(t *testing.T) {
	files, err := Generate(GenerateOptions{Name: "demo", Template: "basic"})
	if err != nil {
		t.Fatalf("Generate 失败: %v", err)
	}
	mod := string(files["go.mod"])
	if !strings.Contains(mod, "go 1.26") || !strings.Contains(mod, "github.com/Mirelth/Mirelth-Synth/v8 v8.0.0") {
		t.Errorf("go.mod 版本未对齐（期望 go 1.26 + github.com/Mirelth/Mirelth-Synth/v8 v8.0.0 占位）:\n%s", mod)
	}
}
