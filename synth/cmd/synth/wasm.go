package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	synthwasm "github.com/Mirelth/Mirelth-Synth/v9/synth/wasm"
)

const wasmUsage = `Usage: synth wasm <subcommand> [arguments]

Subcommands:
  keygen    生成 Ed25519 WASM 插件签名密钥对
  sign      使用私钥对 .wasm 工件生成 Ed25519 签名
  verify    fail-closed 校验签名与导入段白名单（A6/A7）
  inspect   审计 .wasm 模块的导入段、导出函数与内存 ABI
  init      初始化 WASM Guest 插件骨架（默认 TinyGo 纯 Go，推荐）

Examples:
  synth wasm keygen --out-priv plugin.priv --out-pub plugin.pub
  synth wasm sign --wasm tool.wasm --key plugin.priv --out tool.wasm.sig
  synth wasm verify --wasm tool.wasm --sig @tool.wasm.sig --pub @plugin.pub
  synth wasm inspect --wasm tool.wasm
  synth wasm init ./my-wasm-tool              # 默认 TinyGo（推荐：纯 Go、零 CGO）
  synth wasm init ./my-wasm-tool --lang rust  # 备选：Rust guest
`

func runWASM(args []string) error {
	return runWASMWithOut(os.Stdout, args)
}

func runWASMWithOut(w io.Writer, args []string) error {
	if len(args) == 0 {
		fmt.Fprint(w, wasmUsage)
		return nil
	}
	switch args[0] {
	case "keygen":
		return runWASMKeygen(w, args[1:])
	case "sign":
		return runWASMSign(w, args[1:])
	case "verify":
		return runWASMVerify(w, args[1:])
	case "inspect":
		return runWASMInspect(w, args[1:])
	case "init":
		return runWASMInit(w, args[1:])
	case "--help", "-h", "help":
		fmt.Fprint(w, wasmUsage)
		return nil
	default:
		return fmt.Errorf("unknown wasm subcommand %q, run \"synth wasm --help\"", args[0])
	}
}

func runWASMKeygen(w io.Writer, args []string) error {
	fs := flag.NewFlagSet("wasm keygen", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	outPriv := fs.String("out-priv", "", "私钥输出路径（hex）")
	outPub := fs.String("out-pub", "", "公钥输出路径（hex）")
	if err := fs.Parse(args); err != nil {
		return err
	}

	priv, pub, err := synthwasm.GenerateKeyPair()
	if err != nil {
		return fmt.Errorf("生成密钥对失败: %w", err)
	}
	privHex := hex.EncodeToString(priv)
	pubHex := hex.EncodeToString(pub)
	fp := synthwasm.KeyFingerprint(pub)

	if *outPriv != "" {
		if err := os.WriteFile(*outPriv, []byte(privHex+"\n"), 0o600); err != nil {
			return fmt.Errorf("写入私钥失败: %w", err)
		}
	}
	if *outPub != "" {
		if err := os.WriteFile(*outPub, []byte(pubHex+"\n"), 0o644); err != nil {
			return fmt.Errorf("写入公钥失败: %w", err)
		}
	}
	fmt.Fprintf(w, "fingerprint=%s\npublic_key=%s\n", fp, pubHex)
	if *outPriv == "" {
		fmt.Fprintf(w, "private_key=%s\n", privHex)
	} else {
		fmt.Fprintf(w, "private_key_file=%s\n", *outPriv)
	}
	if *outPub != "" {
		fmt.Fprintf(w, "public_key_file=%s\n", *outPub)
	}
	return nil
}

func runWASMSign(w io.Writer, args []string) error {
	fs := flag.NewFlagSet("wasm sign", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	wasmPath := fs.String("wasm", "", ".wasm 文件路径")
	keySpec := fs.String("key", "", "私钥文件路径或 hex 字符串")
	outSig := fs.String("out", "", "签名输出路径（可选，默认打印到 stdout）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *wasmPath == "" || *keySpec == "" {
		return fmt.Errorf("必须指定 --wasm 与 --key")
	}

	wasmBytes, err := os.ReadFile(*wasmPath)
	if err != nil {
		return fmt.Errorf("读取 wasm 文件失败: %w", err)
	}
	privBytes, err := loadHexOrFile(*keySpec, true)
	if err != nil {
		return fmt.Errorf("读取私钥失败: %w", err)
	}
	if len(privBytes) != ed25519.PrivateKeySize {
		return fmt.Errorf("私钥长度非法: %d（期望 %d 字节）", len(privBytes), ed25519.PrivateKeySize)
	}

	sig, pub, err := synthwasm.SignWASM(wasmBytes, ed25519.PrivateKey(privBytes))
	if err != nil {
		return fmt.Errorf("签名失败: %w", err)
	}
	sigHex := hex.EncodeToString(sig)
	sum := sha256.Sum256(wasmBytes)
	if *outSig != "" {
		if err := os.WriteFile(*outSig, []byte(sigHex+"\n"), 0o644); err != nil {
			return fmt.Errorf("写入签名文件失败: %w", err)
		}
	}
	fmt.Fprintf(w, "sha256=%x\nfingerprint=%s\nsignature=%s\n", sum, synthwasm.KeyFingerprint(pub), sigHex)
	return nil
}

func runWASMVerify(w io.Writer, args []string) error {
	fs := flag.NewFlagSet("wasm verify", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	wasmPath := fs.String("wasm", "", ".wasm 文件路径")
	sigSpec := fs.String("sig", "", "签名 hex 或 @文件路径")
	pubSpec := fs.String("pub", "", "公钥 hex 或 @文件路径")
	allowImports := fs.String("allow-imports", "", "逗号分隔允许的导入模块名（默认空集 fail-closed）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *wasmPath == "" || *sigSpec == "" || *pubSpec == "" {
		return fmt.Errorf("必须指定 --wasm、--sig 与 --pub")
	}

	wasmBytes, err := os.ReadFile(*wasmPath)
	if err != nil {
		return fmt.Errorf("读取 wasm 文件失败: %w", err)
	}
	sigBytes, err := loadHexOrFile(*sigSpec, false)
	if err != nil {
		return fmt.Errorf("读取签名失败: %w", err)
	}
	pubBytes, err := loadHexOrFile(*pubSpec, false)
	if err != nil {
		return fmt.Errorf("读取公钥失败: %w", err)
	}

	if err := synthwasm.VerifySignature(wasmBytes, sigBytes, pubBytes); err != nil {
		return fmt.Errorf("A6 验签失败: %w", err)
	}

	info, err := synthwasm.InspectWASM(wasmBytes)
	if err != nil {
		return fmt.Errorf("编译审计 WASM 失败: %w", err)
	}

	allowed := map[string]bool{}
	for _, item := range strings.Split(*allowImports, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			allowed[item] = true
		}
	}
	for _, imp := range info.Imports {
		modName := imp
		if idx := strings.IndexByte(imp, '.'); idx >= 0 {
			modName = imp[:idx]
		}
		if !allowed[modName] {
			return fmt.Errorf("A7 导入段白名单拒绝未批准宿主导入: %s", imp)
		}
	}

	fmt.Fprintf(w, "OK fingerprint=%s exports=%d has_memory=%v has_alloc=%v\n",
		synthwasm.KeyFingerprint(pubBytes), len(info.Exports), info.HasMemory, info.HasAlloc)
	return nil
}

func runWASMInspect(w io.Writer, args []string) error {
	fs := flag.NewFlagSet("wasm inspect", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	wasmPath := fs.String("wasm", "", ".wasm 文件路径")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *wasmPath == "" {
		return fmt.Errorf("必须指定 --wasm")
	}
	wasmBytes, err := os.ReadFile(*wasmPath)
	if err != nil {
		return fmt.Errorf("读取 wasm 文件失败: %w", err)
	}
	info, err := synthwasm.InspectWASM(wasmBytes)
	if err != nil {
		return err
	}
	sort.Strings(info.Imports)
	sort.Strings(info.Exports)
	sum := sha256.Sum256(wasmBytes)
	fmt.Fprintf(w, "sha256=%x\nsize=%d\nhas_memory=%v\nhas_alloc=%v\nimports=%s\nexports=%s\n",
		sum, len(wasmBytes), info.HasMemory, info.HasAlloc,
		strings.Join(info.Imports, ","), strings.Join(info.Exports, ","))
	return nil
}

func runWASMInit(w io.Writer, args []string) error {
	// 支持 `synth wasm init <dir> --lang rust` 与 `synth wasm init --lang rust <dir>` 两种参数顺序
	var dirArgs []string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flagArgs = append(flagArgs, a)
			if !strings.Contains(a, "=") && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		} else {
			dirArgs = append(dirArgs, a)
		}
	}

	fs := flag.NewFlagSet("wasm init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	lang := fs.String("lang", "tinygo", "Guest SDK 模板语言（默认 tinygo，推荐：纯 Go / 零 CGO；备选 rust）")
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	dir := "."
	if len(dirArgs) > 0 {
		dir = dirArgs[0]
	}
	pkgName := filepath.Base(filepath.Clean(dir))
	if pkgName == "." || pkgName == string(filepath.Separator) || pkgName == "" {
		pkgName = "synth-wasm-tool"
	}

	switch strings.ToLower(*lang) {
	case "tinygo", "go":
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		files := map[string]string{
			"go.mod":  fmt.Sprintf("module %s\n\ngo 1.24\n", pkgName),
			"main.go": tinygoGuestTemplate,
			"README.md": fmt.Sprintf("# %s (Synth WASM Guest - TinyGo，推荐)\n\n"+
				"Synth WASM 插件默认首选 **TinyGo 纯 Go**：零 CGO、单文件构建，与宿主沙箱同语言栈。\n"+
				"Rust 模板为备选（`synth wasm init --lang rust`）。\n\n"+
				"```bash\ntinygo build -o tool.wasm -target=wasm-unknown -no-debug .\n"+
				"synth wasm keygen --out-priv plugin.priv --out-pub plugin.pub\n"+
				"synth wasm sign --wasm tool.wasm --key plugin.priv --out tool.wasm.sig\n"+
				"synth wasm verify --wasm tool.wasm --sig @tool.wasm.sig --pub @plugin.pub\n```\n\n"+
				"ABI：导出 memory / alloc / free / execute，execute(ptr,len) -> (ret_ptr,ret_len)；\n"+
				"输入 {\"tool_name\":\"...\",\"args\":{...}}，输出 {\"content\":\"...\",\"is_error\":false}。\n", pkgName),
		}
		for rel, body := range files {
			if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
				return err
			}
		}
	case "rust":
		if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
			return err
		}
		crateName := strings.ReplaceAll(pkgName, "-", "_")
		files := map[string]string{
			"Cargo.toml":                   fmt.Sprintf("[package]\nname = %q\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[lib]\ncrate-type = [\"cdylib\"]\n\n[profile.release]\nopt-level = \"z\"\nlto = true\n", crateName),
			filepath.Join("src", "lib.rs"): rustGuestTemplate,
			"README.md":                    fmt.Sprintf("# %s (Synth WASM Guest - Rust)\n\n```bash\nrustup target add wasm32-unknown-unknown\ncargo build --target wasm32-unknown-unknown --release\nsynth wasm keygen --out-priv plugin.priv --out-pub plugin.pub\nsynth wasm sign --wasm target/wasm32-unknown-unknown/release/%s.wasm --key plugin.priv --out tool.wasm.sig\nsynth wasm verify --wasm target/wasm32-unknown-unknown/release/%s.wasm --sig @tool.wasm.sig --pub @plugin.pub\n```\n", pkgName, crateName, crateName),
		}
		for rel, body := range files {
			if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("不支持的模板语言 %q（默认 tinygo；可选 tinygo | rust）", *lang)
	}

	fmt.Fprintf(w, "initialized %s WASM plugin template in %s\n", *lang, dir)
	return nil
}

func loadHexOrFile(spec string, preferFile bool) ([]byte, error) {
	trimmed := strings.TrimSpace(spec)
	if strings.HasPrefix(trimmed, "@") {
		raw, err := os.ReadFile(strings.TrimPrefix(trimmed, "@"))
		if err != nil {
			return nil, err
		}
		return hex.DecodeString(strings.TrimSpace(string(raw)))
	}
	if preferFile {
		if raw, err := os.ReadFile(trimmed); err == nil {
			return hex.DecodeString(strings.TrimSpace(string(raw)))
		}
	}
	return hex.DecodeString(trimmed)
}

const tinygoGuestTemplate = `// TinyGo 纯 Go WASM 工具骨架（Synth ABI v1，推荐默认模板）。
//
// 构建：tinygo build -o tool.wasm -target=wasm-unknown -no-debug .
// 签名：synth wasm sign --wasm tool.wasm --key plugin.priv --out tool.wasm.sig
// 校验：synth wasm verify --wasm tool.wasm --sig @tool.wasm.sig --pub @plugin.pub
//
// ABI：导出 memory / alloc / free / execute；execute(ptr,len) -> (ret_ptr,ret_len)。
package main

import "unsafe"

// arena 是宿主与 guest 共享的线性内存区，alloc 从这里切片分配。
// 必须静态分配：make([]byte) 返回的切片在 alloc 返回后不可达，TinyGo GC
// 可能回收它，宿主随后写入的就是已释放内存（沙箱内数据损坏且不可复现）。
var arena [1 << 16]byte

var arenaOffset uint64

//export alloc
func alloc(size uint64) uint64 {
	if size == 0 {
		size = 1
	}
	if arenaOffset+size > uint64(len(arena)) {
		return 0 // 0 = 分配失败；宿主会以 "alloc returned no offset" 拒绝本次调用
	}
	off := arenaOffset
	arenaOffset += size
	return uint64(uintptr(unsafe.Pointer(&arena[off])))
}

//export free
func free(ptr, size uint64) {
	// 骨架使用 bump 分配器（不回收）；生产 guest 应实现真正的回收策略。
	_, _ = ptr, size
}

//export execute
func execute(ptr, length uint64) (uint64, uint64) {
	input := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), length)
	// 在此解析 input JSON（格式: {"tool_name":"...","args":{...}}）。
	// 返回 {"content":"...","is_error":false}；结果同样落在 arena 里，
	// 避免返回指向临时切片的指针。
	prefix := []byte("{\"content\":\"echo:")
	suffix := []byte("\",\"is_error\":false}")
	total := uint64(len(prefix)) + uint64(len(input)) + uint64(len(suffix))
	outPtr := alloc(total)
	if outPtr == 0 {
		return 0, 0
	}
	out := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(outPtr))), total)
	n := copy(out, prefix)
	n += copy(out[n:], input)
	copy(out[n:], suffix)
	return outPtr, total
}

func main() {}
`

const rustGuestTemplate = `use std::slice;

#[no_mangle]
pub extern "C" fn alloc(len: u64) -> u64 {
    let mut buf = Vec::<u8>::with_capacity(len.max(1) as usize);
    let ptr = buf.as_mut_ptr();
    std::mem::forget(buf);
    ptr as u64
}

#[no_mangle]
pub extern "C" fn free(ptr: u64, len: u64) {
    if ptr != 0 && len > 0 {
        unsafe {
            let _ = Vec::from_raw_parts(ptr as *mut u8, len as usize, len as usize);
        }
    }
}

// 返回 packed (ptr, len)：Synth wazero 沙箱支持多返回值 (i64, i64) 或通过辅助 ABI 包装。
#[no_mangle]
pub extern "C" fn execute(ptr: u64, len: u64) -> (u64, u64) {
    let input = unsafe { slice::from_raw_parts(ptr as *const u8, len as usize) };
    let mut out = Vec::from(br#"{"content":""#.as_slice());
    out.extend_from_slice(input);
    out.extend_from_slice(br#"","is_error":false}"#.as_slice());
    let out_len = out.len() as u64;
    let out_ptr = out.as_mut_ptr() as u64;
    std::mem::forget(out);
    (out_ptr, out_len)
}
`
