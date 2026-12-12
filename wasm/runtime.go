package wasm

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Config WASM 沙箱配置
type Config struct {
	MemoryLimitPages uint32
	ExecutionTimeout time.Duration
	EnableWASI       bool
	// MaxFuel 预留的 Fuel 计量配额（前向兼容字段）。
	// 核查（2026-08）：wazero v1.12.0 为当前最新版，公共 API 仍无
	// WithFuel；CPU 配额以 ExecutionTimeout 落地（有无限循环终止回归测试），
	// 待 wazero 提供 Fuel API 后此处生效。
	MaxFuel uint64
}

// DefaultConfig 默认沙箱配置（640KB 内存、30s 超时、WASI 关闭）
func DefaultConfig() Config {
	return Config{
		MemoryLimitPages: 10,
		ExecutionTimeout: 30 * time.Second,
		EnableWASI:       false,
		MaxFuel:          0,
	}
}

// Runtime WASM 运行时（面向嵌入方的按名调用入口）。
//
// M3 收口后 Runtime 是 Sandbox 的薄封装：编译、导入段白名单（A7）、匿名实例化
// 与内存 ABI 全部走 Sandbox/invokeMemoryABI，本类型不再持有 wazero 运行时，
// 也不再有第二份 alloc→write→call→read 实现。
type Runtime struct {
	sandbox *Sandbox
	config  Config
}

// NewRuntime 创建 WASM 运行时
func NewRuntime(parent context.Context, cfg Config) (*Runtime, error) {
	if cfg.MemoryLimitPages == 0 {
		cfg.MemoryLimitPages = 10
	}
	if cfg.ExecutionTimeout == 0 {
		cfg.ExecutionTimeout = 30 * time.Second
	}

	// EnableWASI 是显式 opt-in：默认空批准集 = 拒绝一切宿主导入（fail-closed）。
	// 注意：内核不注册任何 WASI 宿主模块（无文件系统/时钟/环境变量能力），
	// 放开白名单只解除 A7 的静态拒绝；实例化仍会因宿主函数未注册而失败。
	var allowedImports []string
	if cfg.EnableWASI {
		allowedImports = []string{"wasi_snapshot_preview1"}
	}

	// WithCloseOnContextDone(true)：使解释器在每条指令检查 ctx 取消，
	// ExecutionTimeout 才能真实终止无限循环（CPU 配额核心机制，默认开启）。
	// parent 是生命周期父 ctx：传入 wazero 引擎构造，且取消即关闭沙箱
	// （详见 NewSandboxWithContext）。
	sandbox := NewSandboxWithContext(parent, SandboxConfig{
		MaxMemoryPages:   int(cfg.MemoryLimitPages),
		MaxExecutionTime: cfg.ExecutionTimeout,
		MaxFuel:          cfg.MaxFuel,
		AllowedImports:   allowedImports,
	})

	return &Runtime{sandbox: sandbox, config: cfg}, nil
}

// Config 返回运行时生效配置（INV-0 断言 A4 审计面：零值兜底后的实际值）。
func (r *Runtime) Config() Config {
	return r.config
}

// Close 关闭运行时
func (r *Runtime) Close(ctx context.Context) error {
	return r.sandbox.Close()
}

// CompileModule 编译并缓存 WASM 模块
func (r *Runtime) CompileModule(ctx context.Context, name string, wasmBytes []byte) error {
	if len(wasmBytes) == 0 {
		return errors.New("wasm: empty WASM bytes")
	}
	if r.sandbox.hasModule(name) {
		return fmt.Errorf("wasm: module %q already compiled", name)
	}
	if err := r.sandbox.load(ctx, name, wasmBytes); err != nil {
		return fmt.Errorf("wasm: compile %q: %w", name, err)
	}
	return nil
}

// Call 调用 WASM 模块的导出函数
// 调用协议：模块需导出 alloc(uint64) -> ptr 和 memory
// 参数以字节切片写入 WASM 内存，函数签名 fn(ptr, len) -> (ptr, len)
func (r *Runtime) Call(parent context.Context, moduleName, function string, args []byte) ([]byte, error) {
	if !r.sandbox.hasModule(moduleName) {
		return nil, fmt.Errorf("wasm: module %q not compiled", moduleName)
	}
	return r.sandbox.ExecuteWithMemory(parent, moduleName, function, args)
}

// IsCompiled 返回模块是否已编译
func (r *Runtime) IsCompiled(name string) bool {
	return r.sandbox.hasModule(name)
}

// ExecuteTool 调用 WASM 模块导出的工具函数（G3-3 公开入口）。
// 协议与 Call 一致：模块需导出 alloc(uint64)->ptr、memory、(ptr,len)->(ptr,len)。
// CPU 配额由 Config.ExecutionTimeout 经 WithCloseOnContextDone 落地
// （wazero v1.12.0 公共 API 无 Fuel 计量）。
func (r *Runtime) ExecuteTool(ctx context.Context, moduleName, functionName string, input []byte) ([]byte, error) {
	return r.Call(ctx, moduleName, functionName, input)
}

// GetConfig 返回运行时配置
func (r *Runtime) GetConfig() Config {
	return r.config
}

// WASMTool 将一个 WASM 模块函数包装为可调用的工具。
// 自包含实现（不依赖 internal/tools，避免跨模块 internal 限制），
// 由 agent 包在装配时桥接到具体 Tool 接口。
type WASMTool struct {
	name        string
	description string
	runtime     *Runtime
	moduleName  string
	funcName    string
}

// NewWASMTool 创建 WASM 工具包装。
func NewWASMTool(name, description string, rt *Runtime, moduleName, funcName string) *WASMTool {
	return &WASMTool{
		name:        name,
		description: description,
		runtime:     rt,
		moduleName:  moduleName,
		funcName:    funcName,
	}
}

// Name 工具名。
func (t *WASMTool) Name() string { return t.name }

// Description 工具描述。
func (t *WASMTool) Description() string { return t.description }

// ModuleName 底层 WASM 模块名。
func (t *WASMTool) ModuleName() string { return t.moduleName }

// FuncName 底层导出函数名。
func (t *WASMTool) FuncName() string { return t.funcName }

// Execute 执行该 WASM 工具（输入为 JSON/字节，输出为字节）。
func (t *WASMTool) Execute(ctx context.Context, args []byte) ([]byte, error) {
	if !t.runtime.IsCompiled(t.moduleName) {
		return nil, fmt.Errorf("wasm tool %q: module %q not compiled", t.name, t.moduleName)
	}
	return t.runtime.ExecuteTool(ctx, t.moduleName, t.funcName, args)
}
