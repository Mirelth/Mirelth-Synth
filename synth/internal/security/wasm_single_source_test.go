// wasm_single_source_test.go — WASM 收口后的单一事实源断言（M3 / V7 计划 §3.2 L3）
//
// 收口目标（AGENTS.md §2.3 INV-0 的执行面）：
//   - 根 wasm 模块（github.com/Mirelth/Mirelth-Synth/wasm）是唯一运行时内核：
//     唯一 wazero 使用点、唯一 alloc→write→call→read 协议实现、唯一 Ed25519
//     签名实现；
//   - 主模块 synth/wasm 是宿主集成层：只做注册策略（A6 签名前置、A7 导入段
//     白名单）与 tools.Tool 桥接，运行时/签名一律薄转发，不得出现第二份实现。
//
// R3 口径：判定是算法（源码枚举 + 文件集合比对），集合有限可穷举，
// 0 重复是结构性质而非统计宣称。
package security

import (
	"path/filepath"
	"strings"
	"testing"
)

// wasmPackageDirs 受单一事实源约束的两个包目录（相对仓库根）。
var wasmPackageDirs = []string{"wasm", "synth/wasm"}

// scanProductionHits 在 wasm 包目录的生产代码（非 _test.go）中扫描 pattern，
// 返回「相对路径 → 命中行数」。
func scanProductionHits(t *testing.T, root, pattern string) map[string]int {
	t.Helper()
	targets := make([]string, 0, len(wasmPackageDirs))
	for _, d := range wasmPackageDirs {
		targets = append(targets, filepath.Join(root, d))
	}
	counts := make(map[string]int)
	for _, hit := range grepRepo(t, root, pattern, targets...) {
		rel := strings.SplitN(hit, ":", 2)[0]
		if strings.HasSuffix(rel, "_test.go") {
			continue
		}
		counts[rel]++
	}
	return counts
}

// scanProductionHitsAny 对多个等价写法取并集（例如常量形式与字面量形式），
// 返回「相对路径 → 命中行数」。
func scanProductionHitsAny(t *testing.T, root string, patterns ...string) map[string]int {
	t.Helper()
	merged := make(map[string]int)
	for _, p := range patterns {
		for file, n := range scanProductionHits(t, root, p) {
			merged[file] += n
		}
	}
	return merged
}

// assertSingleFile 断言命中文件集合恰好为 {want}；返回实际集合便于错误信息。
func assertSingleFile(t *testing.T, what, pattern string, hits map[string]int, want string) {
	t.Helper()
	if len(hits) != 1 {
		t.Fatalf("%s 必须只有一处真实实现（pattern %q），实际命中 %d 个文件: %v", what, pattern, len(hits), keysOf(hits))
	}
	for file := range hits {
		if file != want {
			t.Fatalf("%s 的实现归属漂移：期望 %s，实际 %s（pattern %q）", what, want, file, pattern)
		}
	}
}

func keysOf(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestWASM_SigningSingleSource 签名/验签实现全仓唯一：
// Ed25519 原语只出现在根 wasm 模块的 signing.go，且签名对象是 SHA-256 摘要
// （与 cosign / lifecycle 签名口径一致）。synth/wasm 只允许薄转发。
func TestWASM_SigningSingleSource(t *testing.T) {
	root := findRepoRoot(t)

	signHits := scanProductionHits(t, root, "ed25519.Sign(")
	assertSingleFile(t, "Ed25519 签名原语", "ed25519.Sign(", signHits, "wasm/signing.go")

	verifyHits := scanProductionHits(t, root, "ed25519.Verify(")
	assertSingleFile(t, "Ed25519 验签原语", "ed25519.Verify(", verifyHits, "wasm/signing.go")

	// 签名对象必须是 SHA-256 摘要（A6 口径：篡改任一字节即失败）。
	digestHits := scanProductionHits(t, root, "sha256.Sum256(")
	if _, ok := digestHits["wasm/signing.go"]; !ok {
		t.Fatalf("wasm/signing.go 必须以 SHA-256 摘要为签名对象，实际命中: %v", keysOf(digestHits))
	}

	// 主模块薄层：必须转发到根模块，且不得出现 Ed25519 原语。
	wrapper, ok := scanProductionHits(t, root, "wasm.VerifySignature")["synth/wasm/signing.go"]
	if !ok || wrapper == 0 {
		t.Fatal("synth/wasm/signing.go 必须转发到根模块 wasm.VerifySignature（薄封装，不得自带实现）")
	}
	for file := range signHits {
		if strings.HasPrefix(file, "synth/wasm/") {
			t.Fatalf("synth/wasm 出现第二份签名实现: %s", file)
		}
	}
}

// TestWASM_MemoryABISingleSource alloc→write→call→read 协议全仓唯一：
// ExportedFunction("alloc") 只出现在根 wasm 模块的执行内核里，
// synth/wasm 不得直接操作 wazero 内存 ABI（否则即第二份协议实现）。
func TestWASM_MemoryABISingleSource(t *testing.T) {
	root := findRepoRoot(t)

	allocHits := scanProductionHitsAny(t, root,
		`.ExportedFunction("alloc")`,
		`.ExportedFunction(FuncAlloc)`,
	)
	if len(allocHits) != 1 {
		t.Fatalf("WASM 内存 ABI 必须只有一份实现，实际命中 %d 个文件: %v", len(allocHits), keysOf(allocHits))
	}
	for file := range allocHits {
		if !strings.HasPrefix(file, "wasm/") {
			t.Fatalf("内存 ABI 实现必须落在根 wasm 模块（唯一运行时内核），实际: %s", file)
		}
	}

	// synth/wasm 不得直接使用 wazero API（薄层保证）。
	for _, pattern := range []string{
		".InstantiateModule(",
		".CompileModule(",
		".ExportedMemory(",
	} {
		for file, n := range scanProductionHits(t, root, pattern) {
			if strings.HasPrefix(file, "synth/wasm/") {
				t.Fatalf("synth/wasm 出现 wazero 执行面（%s，%d 处）：%s —— 运行时必须下沉到根 wasm 模块", pattern, n, file)
			}
		}
	}
}

// TestWASM_WazeroImportOnlyKernel synth/wasm 生产代码不得 import wazero：
// 收口后 wazero 依赖面只保留根 wasm 模块（A1 白名单的收窄版本）。
func TestWASM_WazeroImportOnlyKernel(t *testing.T) {
	root := findRepoRoot(t)
	pkgDir := filepath.Join(root, "synth", "wasm")
	for _, hit := range grepRepo(t, root, "tetratelabs/wazero", pkgDir) {
		rel := strings.SplitN(hit, ":", 2)[0]
		if strings.HasSuffix(rel, "_test.go") {
			continue
		}
		t.Fatalf("synth/wasm 生产代码仍 import wazero（运行时未下沉）: %s", hit)
	}
}
