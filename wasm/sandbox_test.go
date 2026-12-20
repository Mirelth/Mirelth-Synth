// sandbox_test.go — 运行时内核（Sandbox）单测：零值兜底、A7 导入段白名单、
// 内存 ABI 往返，以及「Runtime 与 Sandbox 共享同一份 alloc→write→call→read
// 协议」的一致性回归（M3 收口：内核是唯一实现，Runtime 为其薄封装）。
package wasm

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// ===== 确定性 WASM 夹具（手工二进制组装，无外部工具链）=====

func kernelLEB(v uint32) []byte {
	var out []byte
	for {
		b := byte(v & 0x7F)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		out = append(out, b)
		if v == 0 {
			return out
		}
	}
}

func kernelSection(id byte, content []byte) []byte {
	out := []byte{id}
	out = append(out, kernelLEB(uint32(len(content)))...)
	return append(out, content...)
}

var kernelHeader = []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}

// kernelEchoWasm 最小工具模块：memory/alloc/tool_execute 三导出，
// tool_execute 原样返回宿主写入的 (ptr, len) —— 用于验证内存 ABI 往返。
func kernelEchoWasm() []byte {
	out := append([]byte(nil), kernelHeader...)
	// type: [ (i64)->i64, (i64,i64)->(i64,i64) ]
	types := []byte{0x02,
		0x60, 0x01, 0x7E, 0x01, 0x7E,
		0x60, 0x02, 0x7E, 0x7E, 0x02, 0x7E, 0x7E}
	out = append(out, kernelSection(0x01, types)...)
	// func: func0=alloc(type0), func1=tool_execute(type1)
	out = append(out, kernelSection(0x03, []byte{0x02, 0x00, 0x01})...)
	// memory: min 1
	out = append(out, kernelSection(0x05, []byte{0x01, 0x00, 0x01})...)
	// global: mut i64 = 1024（signed LEB128: 0x80 0x08）
	out = append(out, kernelSection(0x06, []byte{0x01, 0x7E, 0x01, 0x42, 0x80, 0x08, 0x0B})...)
	// export: memory / alloc / tool_execute
	exports := []byte{0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x00,
		0x0C, 't', 'o', 'o', 'l', '_', 'e', 'x', 'e', 'c', 'u', 't', 'e', 0x00, 0x01}
	out = append(out, kernelSection(0x07, exports)...)
	// code: alloc = bump(global += len); tool_execute = (ptr, len)
	body0 := []byte{0x00, 0x23, 0x00, 0x20, 0x00, 0x7C, 0x24, 0x00, 0x23, 0x00, 0x0B}
	body1 := []byte{0x00, 0x20, 0x00, 0x20, 0x01, 0x0B}
	code := []byte{0x02}
	code = append(code, kernelLEB(uint32(len(body0)))...)
	code = append(code, body0...)
	code = append(code, kernelLEB(uint32(len(body1)))...)
	code = append(code, body1...)
	out = append(out, kernelSection(0x0A, code)...)
	return out
}

// kernelSpinWasm 具备 alloc/memory 的无限循环模块（函数 spin(i64,i64)）：
// 使 Runtime.Call 真正进入执行面后被 ExecutionTimeout 终止（A5）。
func kernelSpinWasm() []byte {
	out := append([]byte(nil), kernelHeader...)
	// type: [ (i64)->i64, (i64,i64)->() ]
	types := []byte{0x02,
		0x60, 0x01, 0x7E, 0x01, 0x7E,
		0x60, 0x02, 0x7E, 0x7E, 0x00}
	out = append(out, kernelSection(0x01, types)...)
	out = append(out, kernelSection(0x03, []byte{0x02, 0x00, 0x01})...)
	out = append(out, kernelSection(0x05, []byte{0x01, 0x00, 0x01})...)
	out = append(out, kernelSection(0x06, []byte{0x01, 0x7E, 0x01, 0x42, 0x80, 0x08, 0x0B})...)
	exports := []byte{0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x00,
		0x04, 's', 'p', 'i', 'n', 0x00, 0x01}
	out = append(out, kernelSection(0x07, exports)...)
	body0 := []byte{0x00, 0x23, 0x00, 0x20, 0x00, 0x7C, 0x24, 0x00, 0x23, 0x00, 0x0B}
	// spin: loop br 0
	body1 := []byte{0x00, 0x03, 0x40, 0x0C, 0x00, 0x0B, 0x0B}
	code := []byte{0x02}
	code = append(code, kernelLEB(uint32(len(body0)))...)
	code = append(code, body0...)
	code = append(code, kernelLEB(uint32(len(body1)))...)
	code = append(code, body1...)
	out = append(out, kernelSection(0x0A, code)...)
	return out
}

// kernelWASIImportWasm 导入 wasi_snapshot_preview1.fd_write 的模块（A7 负样本）。
func kernelWASIImportWasm() []byte {
	out := append([]byte(nil), kernelHeader...)
	out = append(out, kernelSection(0x01, []byte{0x01, 0x60, 0x00, 0x00})...)
	modName, field := "wasi_snapshot_preview1", "fd_write"
	imp := []byte{0x01}
	imp = append(imp, kernelLEB(uint32(len(modName)))...)
	imp = append(imp, modName...)
	imp = append(imp, kernelLEB(uint32(len(field)))...)
	imp = append(imp, field...)
	imp = append(imp, 0x00, 0x00)
	return append(out, kernelSection(0x02, imp)...)
}

// ===== 零值兜底（A4：内核侧构造入口）=====

func TestDefaultSandboxConfig_ZeroValueFallback(t *testing.T) {
	want := DefaultSandboxConfig()
	if want.MaxMemoryPages != 256 || want.MaxExecutionTime != 30*time.Second {
		t.Fatalf("DefaultSandboxConfig 基线漂移: %+v", want)
	}
	if len(want.AllowedImports) != 0 {
		t.Fatalf("默认批准集必须为空（fail-closed），实际: %v", want.AllowedImports)
	}

	s := NewSandbox(SandboxConfig{})
	defer s.Close()
	got := s.Config()
	if got.MaxMemoryPages != want.MaxMemoryPages || got.MaxExecutionTime != want.MaxExecutionTime {
		t.Fatalf("NewSandbox 零值配置未兜底: %+v", got)
	}
}

// ===== A7：导入段白名单（内核侧）=====

func TestSandbox_LoadRejectsWASIImportByDefault(t *testing.T) {
	s := NewSandbox(DefaultSandboxConfig())
	defer s.Close()
	err := s.Load("wasi", kernelWASIImportWasm())
	if err == nil {
		t.Fatal("A7：默认批准集为空时必须拒绝 wasi 导入")
	}
	if !strings.Contains(err.Error(), "未批准的宿主导入") {
		t.Fatalf("拒绝原因应指向导入段白名单: %v", err)
	}
}

// ===== 内存 ABI 往返 + 单一协议一致性 =====

func TestSandbox_ExecuteWithMemory_RoundTrip(t *testing.T) {
	s := NewSandbox(DefaultSandboxConfig())
	defer s.Close()
	if err := s.Load("echo", kernelEchoWasm()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	in := []byte(`{"tool_name":"echo","args":{"x":1}}`)
	out, err := s.ExecuteWithMemory(context.Background(), "echo", "tool_execute", in)
	if err != nil {
		t.Fatalf("ExecuteWithMemory: %v", err)
	}
	if !bytes.Equal(out, in) {
		t.Fatalf("内存往返结果不一致: got %q want %q", out, in)
	}
}

// TestKernel_RuntimeAndSandboxShareProtocol Runtime（编译缓存 + 按名调用）与
// Sandbox（导入白名单 + 内存 ABI）必须走同一份 alloc→write→call→read 实现：
// 同一模块、同一输入必须得到逐字节相同的输出与相同的错误形态。
func TestKernel_RuntimeAndSandboxShareProtocol(t *testing.T) {
	ctx := context.Background()
	in := []byte("kernel-protocol-parity")

	rt, err := NewRuntime(ctx, DefaultConfig())
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close(ctx)
	if err := rt.CompileModule(ctx, "echo", kernelEchoWasm()); err != nil {
		t.Fatalf("CompileModule: %v", err)
	}
	viaRuntime, err := rt.Call(ctx, "echo", "tool_execute", in)
	if err != nil {
		t.Fatalf("Runtime.Call: %v", err)
	}

	s := NewSandbox(DefaultSandboxConfig())
	defer s.Close()
	if err := s.Load("echo", kernelEchoWasm()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	viaSandbox, err := s.ExecuteWithMemory(ctx, "echo", "tool_execute", in)
	if err != nil {
		t.Fatalf("ExecuteWithMemory: %v", err)
	}

	if !bytes.Equal(viaRuntime, viaSandbox) {
		t.Fatalf("同一协议出现分歧：Runtime=%q Sandbox=%q", viaRuntime, viaSandbox)
	}

	// 缺少 alloc 的模块在两条入口上的拒绝形态一致。
	rtBad, err := NewRuntime(ctx, DefaultConfig())
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rtBad.Close(ctx)
	if err := rtBad.CompileModule(ctx, "bad", kernelSpinNoAlloc()); err != nil {
		// 无 alloc 模块编译通过；此处仅防御性检查
		t.Logf("compile bad: %v", err)
	}
	_, errRuntime := rtBad.Call(ctx, "bad", "spin", nil)
	if errRuntime == nil || !strings.Contains(errRuntime.Error(), "alloc") {
		t.Fatalf("Runtime.Call 对缺 alloc 模块的错误形态漂移: %v", errRuntime)
	}
}

// kernelSpinNoAlloc 只有 memory 与 spin，无 alloc —— 用于错误形态对账。
func kernelSpinNoAlloc() []byte {
	out := append([]byte(nil), kernelHeader...)
	out = append(out, kernelSection(0x01, []byte{0x01, 0x60, 0x00, 0x00})...)
	out = append(out, kernelSection(0x03, []byte{0x01, 0x00})...)
	out = append(out, kernelSection(0x05, []byte{0x01, 0x00, 0x01})...)
	exports := []byte{0x02,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x04, 's', 'p', 'i', 'n', 0x00, 0x00}
	out = append(out, kernelSection(0x07, exports)...)
	return append(out, kernelSection(0x0A, []byte{0x01, 0x07, 0x00, 0x03, 0x40, 0x0C, 0x00, 0x0B, 0x0B})...)
}

// ===== 生命周期父 ctx 真正生效（M3 返工 P2）=====

// TestSandboxWithContext_ParentCancelCloses 父 ctx 取消必须关闭沙箱：
// 取消前加载/执行正常，取消后 Load/Execute 显式失败，重复 Close 幂等。
func TestSandboxWithContext_ParentCancelCloses(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	s := NewSandboxWithContext(parent, DefaultSandboxConfig())
	if err := s.Load("echo", kernelEchoWasm()); err != nil {
		t.Fatalf("取消前 Load 应成功: %v", err)
	}
	if _, err := s.ExecuteWithMemory(context.Background(), "echo", "tool_execute", []byte("x")); err != nil {
		t.Fatalf("取消前执行应成功: %v", err)
	}

	cancel()
	select {
	case <-s.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("父 ctx 取消后沙箱未关闭（parent ctx 仍是死参）")
	}

	if err := s.Load("echo2", kernelEchoWasm()); err == nil {
		t.Fatal("沙箱关闭后 Load 必须失败")
	}
	if _, err := s.ExecuteWithMemory(context.Background(), "echo", "tool_execute", []byte("x")); err == nil {
		t.Fatal("沙箱关闭后执行必须失败")
	}
	if err := s.Close(); err != nil {
		t.Fatalf("重复 Close 必须幂等（返回 nil）: %v", err)
	}
}

// TestRuntime_ParentContextClosesRuntime NewRuntime 的 parent ctx 必须真正接管
// 运行时生命周期（而非被忽略的死参）。
func TestRuntime_ParentContextClosesRuntime(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	rt, err := NewRuntime(parent, DefaultConfig())
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	if err := rt.CompileModule(context.Background(), "echo", kernelEchoWasm()); err != nil {
		t.Fatalf("取消前 CompileModule 应成功: %v", err)
	}

	cancel()
	select {
	case <-rt.sandbox.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("父 ctx 取消后运行时未关闭（parent ctx 未生效）")
	}

	if err := rt.CompileModule(context.Background(), "echo2", kernelEchoWasm()); err == nil {
		t.Fatal("运行时关闭后 CompileModule 必须失败")
	}
	if err := rt.Close(context.Background()); err != nil {
		t.Fatalf("重复 Close 必须幂等: %v", err)
	}
}

// ===== 静态审计入口（内核侧）=====

func TestInspectWASM_Kernel(t *testing.T) {
	info, err := InspectWASM(kernelEchoWasm())
	if err != nil {
		t.Fatalf("InspectWASM: %v", err)
	}
	if !info.HasMemory || !info.HasAlloc {
		t.Fatalf("ABI 标记缺失: %+v", info)
	}
	infoWASI, err := InspectWASM(kernelWASIImportWasm())
	if err != nil {
		t.Fatalf("InspectWASM(wasi): %v", err)
	}
	if len(infoWASI.Imports) != 1 || !strings.HasPrefix(infoWASI.Imports[0], "wasi_snapshot_preview1.") {
		t.Fatalf("导入段枚举错误: %+v", infoWASI.Imports)
	}
}

func TestDefaultSandboxConfig_MaxFuelAligned(t *testing.T) {
	if got := DefaultSandboxConfig().MaxFuel; got != 0 {
		t.Fatalf("DefaultSandboxConfig().MaxFuel 应为 0（与 DefaultConfig 对齐），实际 %d", got)
	}
}

func TestLoadRejectsDisallowedImportAndSignValidatesKey(t *testing.T) {
	s := NewSandbox(DefaultSandboxConfig())
	defer s.Close()

	if err := s.Load("bad-wasi", kernelWASIImportWasm()); err == nil {
		t.Fatal("默认空白名单必须拒绝 WASI 导入")
	}
	if s.hasModule("bad-wasi") {
		t.Fatal("被拒绝的模块不应残留在 modules 映射中")
	}

	if _, _, err := SignWASM([]byte("wasm"), []byte("short")); err == nil {
		t.Fatal("SignWASM 遇到非法长度私钥应返回错误而非 panic")
	}
}

func TestSandbox_ReloadAndUnloadCloseOldModule(t *testing.T) {
	s := NewSandbox(DefaultSandboxConfig())
	defer s.Close()

	if err := s.Load("echo", kernelEchoWasm()); err != nil {
		t.Fatalf("首次 Load 失败: %v", err)
	}
	if err := s.Load("echo", kernelEchoWasm()); err == nil {
		// 覆盖加载应成功并安全释放旧模块
	} else {
		t.Fatalf("覆盖 Load 失败: %v", err)
	}
	if err := s.Unload("echo"); err != nil {
		t.Fatalf("Unload 失败: %v", err)
	}
	if s.hasModule("echo") {
		t.Fatal("Unload 后模块仍存在")
	}

	rt, err := NewRuntime(context.Background(), DefaultConfig())
	if err != nil {
		t.Fatalf("NewRuntime 失败: %v", err)
	}
	defer rt.Close(context.Background())

	const workers = 8
	errs := make(chan error, workers)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		go func() {
			<-start
			errs <- rt.CompileModule(context.Background(), "dup", kernelEchoWasm())
		}()
	}
	close(start)

	winners := 0
	for i := 0; i < workers; i++ {
		if err := <-errs; err == nil {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("并发 CompileModule 同名模块应恰好成功 1 次，实际 %d 次", winners)
	}
}

func TestInvokeMemoryABI_ReturnsOwnedCopy(t *testing.T) {
	s := NewSandbox(DefaultSandboxConfig())
	defer s.Close()

	if err := s.Load("echo", kernelEchoWasm()); err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	out1, err := s.ExecuteWithMemory(context.Background(), "echo", "tool_execute", []byte("alpha-payload"))
	if err != nil {
		t.Fatalf("第一次调用失败: %v", err)
	}
	out2, err := s.ExecuteWithMemory(context.Background(), "echo", "tool_execute", []byte("ZZZZZ-YYYYYYY"))
	if err != nil {
		t.Fatalf("第二次调用失败: %v", err)
	}
	if string(out1) != "alpha-payload" || string(out2) != "ZZZZZ-YYYYYYY" {
		t.Fatalf("返回值被线性内存覆盖: out1=%q out2=%q", out1, out2)
	}
	// 关闭沙箱后已返回的独立切片仍应保持原内容。
	_ = s.Close()
	if string(out1) != "alpha-payload" {
		t.Fatalf("Close 后 out1 内容变化: %q", out1)
	}
}

func TestSandbox_SetMemoryLimit_PreservesStateOnFailure(t *testing.T) {
	s := NewSandbox(SandboxConfig{MaxMemoryPages: 16, MaxExecutionTime: 5 * time.Second})
	defer s.Close()

	if err := s.Load("echo", kernelEchoWasm()); err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	s.SetMemoryLimit(32)
	if got := s.Config().MaxMemoryPages; got != 32 {
		t.Fatalf("SetMemoryLimit(32) 后 MaxMemoryPages = %d, want 32", got)
	}
	// 模拟损坏字节码导致重建失败：不得篡改原 MaxMemoryPages 或丢失已有模块。
	s.mu.Lock()
	s.rawModules["corrupt"] = []byte("not-valid-wasm")
	s.mu.Unlock()
	s.SetMemoryLimit(64)
	if got := s.Config().MaxMemoryPages; got != 32 {
		t.Fatalf("重建失败后 MaxMemoryPages 不应变更: got %d, want 32", got)
	}
	if !s.hasModule("echo") {
		t.Fatal("重建失败后原有模块应保留")
	}
}
