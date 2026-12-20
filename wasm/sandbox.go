package wasm

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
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
// INV-0 断言 A4「WASI 默认关闭」（wasm/runtime_boundary_test.go，
// DefaultConfig().EnableWASI=false）以及 EnhancedSandbox 的默认（已随 M3 收口
// 删除，原为 AllowedImports=[]string{}，注释「默认不允许 WASI imports」）
// 构成两条确定性不变式相互矛盾。统一为 fail-closed：需要 WASI 的工件必须显式
// 设置 AllowedImports，不得由默认配置静默授予。
func DefaultSandboxConfig() SandboxConfig {
	return SandboxConfig{
		MaxMemoryPages:   256,
		MaxExecutionTime: 30 * time.Second,
		// MaxFuel 为前向兼容预留字段（与 wasm/runtime.go DefaultConfig 保持一致），
		// 当前 CPU 配额由 MaxExecutionTime + WithCloseOnContextDone(true) 强制执行。
		MaxFuel:        0,
		AllowedImports: []string{},
	}
}

// Sandbox WASM 沙箱实例（运行时内核：导入段白名单 + 匿名实例化）。
type Sandbox struct {
	config     SandboxConfig
	runtime    wazero.Runtime
	mu         sync.RWMutex
	modules    map[string]wazero.CompiledModule
	rawModules map[string][]byte
	// closed 在 Close 时关闭，用于终止父 ctx 监听协程。
	closed chan struct{}
	// closeOnce 保证 Close 幂等（重复调用返回 nil，不重复关闭 wazero 运行时）。
	closeOnce sync.Once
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
		if name == FuncAlloc {
			info.HasAlloc = true
		}
	}
	for name := range compiled.ExportedMemories() {
		if name == ExportMemory {
			info.HasMemory = true
		}
	}
	return info, nil
}

// NewSandbox 创建 WASM 沙箱（生命周期父 ctx 为 context.Background()）。
//
// INV-0 断言 A4/A5（提案-code层沙箱受控释放.md §2.2）：
//   - WithCloseOnContextDone(true)：解释器逐指令检查 ctx 取消——
//     MaxExecutionTime 才能真实终止无限循环（零值配置兜底默认开启）；
//   - WithMemoryLimitPages：零值配置兜底 256 页（16MB）。
func NewSandbox(config SandboxConfig) *Sandbox {
	return NewSandboxWithContext(context.Background(), config)
}

// NewSandboxWithContext 用生命周期父 ctx 创建沙箱。
//
// ctx 的作用（避免"死参"）：
//   - 传给 wazero.NewRuntimeWithConfig——wazero 只在引擎构造期消费它；
//   - 若 ctx 可取消（Done() != nil），取消即关闭沙箱：宿主退出/请求结束时
//     运行时不会残留（在途调用随实例关闭而失败，错误形态为沙箱已关闭）。
//
// 注意：这不是"执行超时"机制——单次执行的 CPU 配额由 MaxExecutionTime
// 与每次调用传入的 ctx 叠加落地（见 Execute/ExecuteWithMemory）。
func NewSandboxWithContext(parent context.Context, config SandboxConfig) *Sandbox {
	if config.MaxMemoryPages <= 0 {
		config.MaxMemoryPages = 256
	}
	if config.MaxExecutionTime <= 0 {
		config.MaxExecutionTime = 30 * time.Second
	}
	if parent == nil {
		parent = context.Background()
	}
	rc := wazero.NewRuntimeConfig().
		WithMemoryLimitPages(uint32(config.MaxMemoryPages)).
		WithCloseOnContextDone(true)
	r := wazero.NewRuntimeWithConfig(parent, rc)
	s := &Sandbox{
		config:     config,
		runtime:    r,
		modules:    make(map[string]wazero.CompiledModule),
		rawModules: make(map[string][]byte),
		closed:     make(chan struct{}),
	}
	if parent.Done() != nil {
		go func() {
			select {
			case <-parent.Done():
				_ = s.Close()
			case <-s.closed:
			}
		}()
	}
	return s
}

// Load 加载并编译 WASM 模块（强制导入段白名单——INV-0 断言 A7）。
func (s *Sandbox) Load(name string, wasmBytes []byte) error {
	return s.load(context.Background(), name, wasmBytes)
}

// load 是 Load 的上下文感知版本（允许覆盖同名模块并释放旧编译对象）。
func (s *Sandbox) load(ctx context.Context, name string, wasmBytes []byte) error {
	return s.loadModule(ctx, name, wasmBytes, true)
}

// loadIfAbsent 在持锁状态下原子完成重名检查、编译、白名单审计与写入，消除 TOCTOU 竞争。
func (s *Sandbox) loadIfAbsent(ctx context.Context, name string, wasmBytes []byte) error {
	return s.loadModule(ctx, name, wasmBytes, false)
}

func (s *Sandbox) loadModule(ctx context.Context, name string, wasmBytes []byte, allowOverwrite bool) error {
	s.mu.Lock()
	if s.runtime == nil {
		s.mu.Unlock()
		return fmt.Errorf("sandbox closed")
	}
	if !allowOverwrite {
		if _, exists := s.modules[name]; exists {
			s.mu.Unlock()
			return fmt.Errorf("module %q already compiled", name)
		}
	}
	compiled, err := s.runtime.CompileModule(ctx, wasmBytes)
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("compile module %s: %w", name, err)
	}
	// INV-0 断言 A7：导入段白名单——编译后枚举 ImportedFunctions 逐条比对；
	// 未显式批准的宿主函数（含未启用 WASI 时的 wasi_snapshot_preview1）即拒绝。
	if err := s.checkImportWhitelist(compiled); err != nil {
		s.mu.Unlock()
		_ = compiled.Close(ctx)
		return fmt.Errorf("module %s import whitelist: %w", name, err)
	}
	old := s.modules[name]
	s.modules[name] = compiled
	s.rawModules[name] = append([]byte(nil), wasmBytes...)
	s.mu.Unlock()

	if old != nil {
		_ = old.Close(ctx)
	}
	return nil
}

// Config 返回当前沙箱配置（兜底后的生效值，审计面）。
func (s *Sandbox) Config() SandboxConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config
}

// hasModule 返回模块是否已加载（Runtime 的薄封装依赖此查询）。
func (s *Sandbox) hasModule(name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.modules[name]
	return ok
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

// ExecuteWithMemory 通过内存 ABI 执行 WASM 工具（唯一实现见 invoke.go）。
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

	fn := mod.ExportedFunction(funcName)
	if fn == nil {
		return nil, fmt.Errorf("function %s not found in %s", funcName, moduleName)
	}

	return invokeMemoryABI(execCtx, fmt.Sprintf("module %q", moduleName), mod, fn, input, maxPages)
}

// Unload 卸载模块并释放底层 CompiledModule。
func (s *Sandbox) Unload(name string) error {
	s.mu.Lock()
	old := s.modules[name]
	delete(s.modules, name)
	delete(s.rawModules, name)
	s.mu.Unlock()
	if old != nil {
		_ = old.Close(context.Background())
	}
	return nil
}

// SetMemoryLimit 设置最大内存页数并重建底层 wazero 运行时，确保新上限即时生效。
// 若任意模块在新运行时中编译或白名单校验失败，则保持原有配置与运行时状态不变。
func (s *Sandbox) SetMemoryLimit(pages int) {
	if pages <= 0 {
		pages = 256
	}
	s.mu.Lock()
	if s.runtime == nil {
		s.mu.Unlock()
		return
	}
	ctx := context.Background()
	rc := wazero.NewRuntimeConfig().
		WithMemoryLimitPages(uint32(pages)).
		WithCloseOnContextDone(true)
	newRT := wazero.NewRuntimeWithConfig(ctx, rc)
	newMods := make(map[string]wazero.CompiledModule, len(s.rawModules))
	for name, raw := range s.rawModules {
		compiled, err := newRT.CompileModule(ctx, raw)
		if err != nil {
			s.mu.Unlock()
			_ = newRT.Close(ctx)
			return
		}
		if err := s.checkImportWhitelist(compiled); err != nil {
			s.mu.Unlock()
			_ = newRT.Close(ctx)
			return
		}
		newMods[name] = compiled
	}
	oldRT := s.runtime
	s.config.MaxMemoryPages = pages
	s.runtime = newRT
	s.modules = newMods
	s.mu.Unlock()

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

// Close 关闭沙箱（幂等：重复调用返回 nil）。
func (s *Sandbox) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.modules = nil
		s.rawModules = nil
		rt := s.runtime
		s.runtime = nil
		close(s.closed)
		s.mu.Unlock()
		if rt != nil {
			err = rt.Close(context.Background())
		}
	})
	return err
}

// WithFuelTimeout 为执行上下文附加基于 MaxExecutionTime 的截止期限。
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
