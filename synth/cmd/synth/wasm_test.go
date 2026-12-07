package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wasmSection(id byte, body []byte) []byte {
	out := []byte{id, byte(len(body))}
	return append(out, body...)
}

func buildTestToolWASM() []byte {
	// 最小合法 WASM 模块：导出 memory、alloc(i64)->i64、execute(i64,i64)->(i64,i64)
	out := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	out = append(out, wasmSection(0x01, []byte{
		0x02,
		0x60, 0x01, 0x7e, 0x01, 0x7e,
		0x60, 0x02, 0x7e, 0x7e, 0x02, 0x7e, 0x7e,
	})...)
	out = append(out, wasmSection(0x03, []byte{0x02, 0x00, 0x01})...)
	out = append(out, wasmSection(0x05, []byte{0x01, 0x00, 0x01})...)
	out = append(out, wasmSection(0x07, []byte{
		0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x00,
		0x07, 'e', 'x', 'e', 'c', 'u', 't', 'e', 0x00, 0x01,
	})...)
	out = append(out, wasmSection(0x0a, []byte{
		0x02,
		0x05, 0x00, 0x42, 0x80, 0x08, 0x0b,
		0x06, 0x00, 0x42, 0x00, 0x42, 0x00, 0x0b,
	})...)
	return out
}

func buildTestWASIImportWASM() []byte {
	out := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	out = append(out, 0x01, 0x04, 0x01, 0x60, 0x00, 0x00)
	modName := "wasi_snapshot_preview1"
	field := "fd_write"
	imp := []byte{0x01, byte(len(modName))}
	imp = append(imp, modName...)
	imp = append(imp, byte(len(field)))
	imp = append(imp, field...)
	imp = append(imp, 0x00, 0x00)
	out = append(out, 0x02, byte(len(imp)))
	out = append(out, imp...)
	return out
}

func TestWASMCLI_KeygenSignVerifyInspect(t *testing.T) {
	dir := t.TempDir()
	privPath := filepath.Join(dir, "plugin.priv")
	pubPath := filepath.Join(dir, "plugin.pub")
	wasmPath := filepath.Join(dir, "tool.wasm")
	sigPath := filepath.Join(dir, "tool.wasm.sig")

	if err := os.WriteFile(wasmPath, buildTestToolWASM(), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runWASMWithOut(&out, []string{"keygen", "--out-priv", privPath, "--out-pub", pubPath}); err != nil {
		t.Fatalf("keygen failed: %v", err)
	}
	if !strings.Contains(out.String(), "fingerprint") {
		t.Fatalf("keygen output missing fingerprint: %s", out.String())
	}

	out.Reset()
	if err := runWASMWithOut(&out, []string{"sign", "--wasm", wasmPath, "--key", privPath, "--out", sigPath}); err != nil {
		t.Fatalf("sign failed: %v", err)
	}
	if _, err := os.Stat(sigPath); err != nil {
		t.Fatalf("sig file missing: %v", err)
	}

	out.Reset()
	if err := runWASMWithOut(&out, []string{"verify", "--wasm", wasmPath, "--sig", "@" + sigPath, "--pub", "@" + pubPath}); err != nil {
		t.Fatalf("verify failed: %v", err)
	}
	if !strings.Contains(out.String(), "OK") {
		t.Fatalf("verify output unexpected: %s", out.String())
	}

	// 篡改后必须拒绝
	tampered := buildTestToolWASM()
	tampered[len(tampered)-2] ^= 0xFF
	tamperedPath := filepath.Join(dir, "tampered.wasm")
	_ = os.WriteFile(tamperedPath, tampered, 0o600)
	if err := runWASMWithOut(&out, []string{"verify", "--wasm", tamperedPath, "--sig", "@" + sigPath, "--pub", "@" + pubPath}); err == nil {
		t.Fatal("expected verify to reject tampered wasm")
	}

	// 含未批准 WASI 导入的已签名模块也必须被 verify 拦截（A7）
	wasiPath := filepath.Join(dir, "wasi.wasm")
	wasiSigPath := filepath.Join(dir, "wasi.wasm.sig")
	_ = os.WriteFile(wasiPath, buildTestWASIImportWASM(), 0o600)
	if err := runWASMWithOut(&out, []string{"sign", "--wasm", wasiPath, "--key", privPath, "--out", wasiSigPath}); err != nil {
		t.Fatalf("sign wasi failed: %v", err)
	}
	if err := runWASMWithOut(&out, []string{"verify", "--wasm", wasiPath, "--sig", "@" + wasiSigPath, "--pub", "@" + pubPath}); err == nil {
		t.Fatal("expected verify to reject WASI import under fail-closed policy")
	}

	// inspect 输出导入/导出与 ABI 标记
	out.Reset()
	if err := runWASMWithOut(&out, []string{"inspect", "--wasm", wasmPath}); err != nil {
		t.Fatalf("inspect failed: %v", err)
	}
	if !strings.Contains(out.String(), "has_memory=true") || !strings.Contains(out.String(), "has_alloc=true") {
		t.Fatalf("inspect output missing ABI flags: %s", out.String())
	}
}

func TestWASMCLI_InitTemplates(t *testing.T) {
	base := t.TempDir()

	tinyDir := filepath.Join(base, "tiny-plugin")
	var out bytes.Buffer
	if err := runWASMWithOut(&out, []string{"init", tinyDir, "--lang", "tinygo"}); err != nil {
		t.Fatalf("init tinygo failed: %v", err)
	}
	for _, rel := range []string{"go.mod", "main.go", "README.md"} {
		data, err := os.ReadFile(filepath.Join(tinyDir, rel))
		if err != nil || len(data) == 0 {
			t.Fatalf("missing generated tinygo file %s: %v", rel, err)
		}
	}
	mainGo, _ := os.ReadFile(filepath.Join(tinyDir, "main.go"))
	if !strings.Contains(string(mainGo), "//export alloc") || !strings.Contains(string(mainGo), "//export execute") {
		t.Fatalf("tinygo template missing ABI exports")
	}

	rustDir := filepath.Join(base, "rust-plugin")
	out.Reset()
	if err := runWASMWithOut(&out, []string{"init", rustDir, "--lang", "rust"}); err != nil {
		t.Fatalf("init rust failed: %v", err)
	}
	for _, rel := range []string{"Cargo.toml", filepath.Join("src", "lib.rs"), "README.md"} {
		data, err := os.ReadFile(filepath.Join(rustDir, rel))
		if err != nil || len(data) == 0 {
			t.Fatalf("missing generated rust file %s: %v", rel, err)
		}
	}
	libRs, _ := os.ReadFile(filepath.Join(rustDir, "src", "lib.rs"))
	if !strings.Contains(string(libRs), "pub extern \"C\" fn alloc") || !strings.Contains(string(libRs), "pub extern \"C\" fn execute") {
		t.Fatalf("rust template missing ABI exports")
	}
}
