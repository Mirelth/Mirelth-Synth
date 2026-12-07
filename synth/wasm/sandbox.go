// Package wasm 提供基于 wazero 的 WASM 沙箱执行环境。
package wasm

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// SandboxConfig WASM 沙箱配置。
type SandboxConfig struct {
	MaxMemoryPages   int
	MaxExecutionTime time.Duration
	MaxFuel          uint64
	AllowedImports   []string
	EnableDebug      bool
}

// DefaultSandboxConfig 返回默认配置。
//
// AllowedImports 默认空集 = 拒绝一切宿主导入。checkImportWhitelist 以批准集建表
// 后逐条比对，空集下任何导入都命中「未批准的宿主导入」，天然 fail-closed。
//
// 历史矛盾（v7.5.2 整改）：此处曾默认放行 wasi_snapshot_preview1，与
// INV-0 断言 A4「WASI 默认关闭」（wasm/runtime_boundary_test.go，根 wasm 模块
// DefaultConfig().EnableWASI=false）以及根模块 EnhancedSandbox 的默认
// （sandbox_enhanced.go: AllowedImports=[]string{}，注释「默认不允许 WASI imports」）
// 构成两条确定性不变式相互矛盾。统一为 fail-closed：需要 WASI 的工件必须显式
// 设置 AllowedImports，不得由默认配置静默授予。
func DefaultSandboxConfig() SandboxConfig {
	return SandboxConfig{
		MaxMemoryPages:   256,
		MaxExecutionTime: 30 * time.Second,
		MaxFuel:          1_000_000_000,
		AllowedImports:   []string{},
	}
}

// Sandbox WASM 沙箱实例。
type Sandbox struct {
	config     SandboxConfig
	runtime    wazero.Runtime
	mu         sync.RWMutex
	modules    map[string]wazero.CompiledModule
	rawModules map[string][]byte
}

// WASMModuleInfo 描述静态审计得到的 WASM 模块导入/导出与 ABI 信息。
type WASMModuleInfo struct {
	Imports   []string `json:"imports"`
	Exports   []string `json:"exports"`
	HasMemory bool     `json:"has_memory"`
	HasAlloc  bool     `json:"has_alloc"`
}

// InspectWASM 静态审计 WASM 字节码的导入段、导出函数与内存 ABI，不执行任何代码。
// 供 CLI 与签名网关在注册前做白名单与 ABI 检查（避免调用方直接依赖 wazero）。
func InspectWASM(wasmBytes []byte) (*WASMModuleInfo, error) {
	if len(wasmBytes) == 0 {
		return nil, fmt.Errorf("empty wasm bytes")
	}
	ctx := context.Background()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithCloseOnContextDone(true))
	defer rt.Close(ctx)

	compiled, err := rt.CompileModule(ctx, wasmBytes)
	if err != nil {
		return nil, fmt.Errorf("compile wasm: %w", err)
	}
	defer compiled.Close(ctx)

	info := &WASMModuleInfo{}
	for _, imp := range compiled.ImportedFunctions() {
		modName, fnName, _ := imp.Import()
		info.Imports = append(info.Imports, modName+"."+fnName)
	}
	for name := range compiled.ExportedFunctions() {
		info.Exports = append(info.Exports, name)
		if name == "alloc" {
			info.HasAlloc = true
		}
	}
	for name := range compiled.ExportedMemories() {
		if name == "memory" {
			info.HasMemory = true
		}
	}
	return info, nil
}

// NewSandbox 创建 WASM 沙箱。
//
// INV-0 断言 A4/A5（提案-code层沙箱受控释放.md §2.2）：
//   - WithCloseOnContextDone(true)：解释器逐指令检查 ctx 取消——
//     MaxExecutionTime 才能真实终止无限循环（零值配置兜底默认开启）；
//   - WithMemoryLimitPages：零值配置兜底 256 页（16MB）。
func NewSandbox(config SandboxConfig) *Sandbox {
	ctx := context.Background()
	if config.MaxMemoryPages <= 0 {
		config.MaxMemoryPages = 256
	}
	if config.MaxExecutionTime <= 0 {
		config.MaxExecutionTime = 30 * time.Second
	}
	rc := wazero.NewRuntimeConfig().
		WithMemoryLimitPages(uint32(config.MaxMemoryPages)).
		WithCloseOnContextDone(true)
	r := wazero.NewRuntimeWithConfig(ctx, rc)
	return &Sandbox{
		config:     config,
		runtime:    r,
		modules:    make(map[string]wazero.CompiledModule),
		rawModules: make(map[string][]byte),
	}
}

// Load 加载并编译 WASM 模块（强制导入段白名单——INV-0 断言 A7）。
func (s *Sandbox) Load(name string, wasmBytes []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	ctx := context.Background()
	compiled, err := s.runtime.CompileModule(ctx, wasmBytes)
	if err != nil {
		return fmt.Errorf("compile module %s: %w", name, err)
	}
	// INV-0 断言 A7：导入段白名单——编译后枚举 ImportedFunctions 逐条比对；
	// 未显式批准的宿主函数（含未启用 WASI 时的 wasi_snapshot_preview1）即拒绝。
	if err := s.checkImportWhitelist(compiled); err != nil {
		return fmt.Errorf("module %s import whitelist: %w", name, err)
	}
	s.modules[name] = compiled
	s.rawModules[name] = append([]byte(nil), wasmBytes...)
	return nil
}

// checkImportWhitelist 导入段白名单校验（须持锁；A7 确定性可穷尽——
// 导入段是二进制静态可枚举结构，逐条比对）。
func (s *Sandbox) checkImportWhitelist(compiled wazero.CompiledModule) error {
	approved := make(map[string]bool, len(s.config.AllowedImports))
	for _, mod := range s.config.AllowedImports {
		approved[mod] = true
	}
	for _, imp := range compiled.ImportedFunctions() {
		modName, fnName, _ := imp.Import()
		if !approved[modName] {
			return fmt.Errorf("未批准的宿主导入 %s.%s（批准集 %v）", modName, fnName, s.config.AllowedImports)
		}
	}
	return nil
}

// ImportedFunctions 枚举已加载模块的导入段（审计面）。
func (s *Sandbox) ImportedFunctions(name string) ([]string, error) {
	s.mu.RLock()
	compiled, ok := s.modules[name]
	s.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("module %s not found", name)
	}
	var out []string
	for _, imp := range compiled.ImportedFunctions() {
		modName, fnName, _ := imp.Import()
		out = append(out, modName+"."+fnName)
	}
	return out, nil
}

// Execute 执行 WASM 模块的导出函数。
// 每次调用使用匿名实例化（WithName("")），确保并发调用同一模块不会撞名失败。
func (s *Sandbox) Execute(ctx context.Context, moduleName, funcName string, args ...uint64) (uint64, error) {
	s.mu.RLock()
	rt := s.runtime
	compiled, ok := s.modules[moduleName]
	maxExecTime := s.config.MaxExecutionTime
	s.mu.RUnlock()
	if !ok || rt == nil {
		return 0, fmt.Errorf("module %s not found", moduleName)
	}

	// INV-0 断言 A4/A5：执行面强制 MaxExecutionTime（零值配置已在
	// NewSandbox 兜底 30s）——调用方透传的 ctx 不得绕过 CPU 配额。
	if maxExecTime > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, maxExecTime)
		defer cancel()
	}
	mod, err := rt.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		return 0, fmt.Errorf("instantiate %s: %w", moduleName, err)
	}
	defer mod.Close(ctx)

	fn := mod.ExportedFunction(funcName)
	if fn == nil {
		return 0, fmt.Errorf("function %s not found in %s", funcName, moduleName)
	}

	results, err := fn.Call(ctx, args...)
	if err != nil {
		return 0, fmt.Errorf("execute %s.%s: %w", moduleName, funcName, err)
	}
	if len(results) > 0 {
		return results[0], nil
	}
	return 0, nil
}

// ExecuteWithMemory 通过内存 API 执行 WASM 工具（V3.1 真实实现）。
//
// 调用协议：
//   - 模块必须导出 alloc(uint64) -> ptr、memory、以及目标函数 (ptr, len) -> (ptr, len)
//   - 宿主通过 alloc 分配内存，写入 JSON 参数，调用函数，读取 JSON 结果
//   - 每次调用采用匿名实例化（WithName("")），支持并发安全调用同一工具。
func (s *Sandbox) ExecuteWithMemory(ctx context.Context, moduleName, funcName string, input []byte) ([]byte, error) {
	s.mu.RLock()
	rt := s.runtime
	compiled, ok := s.modules[moduleName]
	maxExecTime := s.config.MaxExecutionTime
	maxPages := s.config.MaxMemoryPages
	s.mu.RUnlock()
	if !ok || rt == nil {
		return nil, fmt.Errorf("module %s not found", moduleName)
	}

	// 施加执行超时
	execCtx := ctx
	if maxExecTime > 0 {
		var cancel context.CancelFunc
		execCtx, cancel = context.WithTimeout(ctx, maxExecTime)
		defer cancel()
	}

	mod, err := rt.InstantiateModule(execCtx, compiled,
		wazero.NewModuleConfig().WithName("").
			WithStdout(nil).WithStderr(nil).WithStdin(nil))
	if err != nil {
		return nil, fmt.Errorf("instantiate %s: %w", moduleName, err)
	}
	defer mod.Close(execCtx)

	// 获取导出函数
	fn := mod.ExportedFunction(funcName)
	if fn == nil {
		return nil, fmt.Errorf("function %s not found in %s", funcName, moduleName)
	}
	alloc := mod.ExportedFunction("alloc")
	if alloc == nil {
		return nil, fmt.Errorf("module %s does not export alloc", moduleName)
	}
	mem := mod.ExportedMemory("memory")
	if mem == nil {
		return nil, fmt.Errorf("module %s does not export memory", moduleName)
	}

	// 分配并写入参数
	argLen := uint64(len(input))
	offset, err := alloc.Call(execCtx, argLen)
	if err != nil {
		return nil, fmt.Errorf("alloc in %s: %w", moduleName, err)
	}
	if len(offset) == 0 {
		return nil, fmt.Errorf("alloc in %s returned no offset", moduleName)
	}

	if !mem.Write(uint32(offset[0]), input) {
		return nil, fmt.Errorf("memory write failed in %s", moduleName)
	}

	// 调用工具函数：(ptr, len) -> (ret_ptr, ret_len)
	results, err := fn.Call(execCtx, offset[0], argLen)
	if err != nil {
		return nil, fmt.Errorf("execute %s.%s: %w", moduleName, funcName, err)
	}

	if len(results) < 2 {
		return nil, fmt.Errorf("%s.%s must return (ptr, len), got %d results", moduleName, funcName, len(results))
	}

	retPtr := uint32(results[0])
	retLen := uint32(results[1])
	if maxPages <= 0 {
		maxPages = 256
	}
	if uint64(retLen) > uint64(maxPages)*65536 {
		return nil, fmt.Errorf("memory read length %d exceeds sandbox limit in %s", retLen, moduleName)
	}

	// 从内存读取结果
	result, ok := mem.Read(retPtr, retLen)
	if !ok {
		return nil, fmt.Errorf("memory read failed in %s (ptr=%d, len=%d)", moduleName, retPtr, retLen)
	}

	// 尝试释放返回的内存（可选）
	if free := mod.ExportedFunction("free"); free != nil {
		_, _ = free.Call(execCtx, uint64(retPtr), uint64(retLen))
	}

	return result, nil
}

// Unload 卸载模块。
func (s *Sandbox) Unload(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.modules, name)
	delete(s.rawModules, name)
	return nil
}

// Memory 已废弃：匿名并发实例化会在 Execute 返回后立即释放模块内存，不可跨调用持有内存引用。
//
// Deprecated: 请使用 ExecuteWithMemory 在单次实例化生命周期内完成参数写入与结果读取。
func (s *Sandbox) Memory(moduleName string) api.Memory {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return nil
}

// SetMemoryLimit 设置最大内存页数并重建底层 wazero 运行时，确保新上限即时生效。
func (s *Sandbox) SetMemoryLimit(pages int) {
	if pages <= 0 {
		pages = 256
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.config.MaxMemoryPages = pages
	ctx := context.Background()
	rc := wazero.NewRuntimeConfig().
		WithMemoryLimitPages(uint32(pages)).
		WithCloseOnContextDone(true)
	newRT := wazero.NewRuntimeWithConfig(ctx, rc)
	newMods := make(map[string]wazero.CompiledModule, len(s.rawModules))
	for name, raw := range s.rawModules {
		compiled, err := newRT.CompileModule(ctx, raw)
		if err != nil {
			_ = newRT.Close(ctx)
			return
		}
		if err := s.checkImportWhitelist(compiled); err != nil {
			_ = newRT.Close(ctx)
			return
		}
		newMods[name] = compiled
	}
	oldRT := s.runtime
	s.runtime = newRT
	s.modules = newMods
	if oldRT != nil {
		_ = oldRT.Close(ctx)
	}
}

// SetTimeLimit 设置执行超时。
func (s *Sandbox) SetTimeLimit(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d > 0 {
		s.config.MaxExecutionTime = d
	}
}

// ListModules 列出已加载模块。
func (s *Sandbox) ListModules() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.modules))
	for name := range s.modules {
		names = append(names, name)
	}
	return names
}

// Close 关闭沙箱。
func (s *Sandbox) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modules = nil
	s.rawModules = nil
	if s.runtime == nil {
		return nil
	}
	return s.runtime.Close(context.Background())
}

// WithFuelTimeout 为执行上下文附加基于 MaxExecutionTime（与 MaxFuel 配置一致的 CPU 限额）的截止期限。
// wazero v1.x 通过 WithCloseOnContextDone(true) 逐指令检查 ctx 取消实现 CPU 执行限额。
func (s *Sandbox) WithFuelTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	s.mu.RLock()
	timeout := s.config.MaxExecutionTime
	s.mu.RUnlock()
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return context.WithTimeout(ctx, timeout)
}

// WithFuel 兼容旧签名：基于 MaxExecutionTime 为 ctx 附加超时截止期限。
// 若需手动释放定时器，请优先使用 WithFuelTimeout。
func (s *Sandbox) WithFuel(ctx context.Context) context.Context {
	timeoutCtx, _ := s.WithFuelTimeout(ctx)
	return timeoutCtx
}
