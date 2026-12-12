package wasm

// sandbox.go — 运行时内核的薄封装（M3 收口）
//
// Sandbox / SandboxConfig / InspectWASM 的唯一实现在根 wasm 模块
// github.com/Mirelth/Mirelth-Synth/wasm（sandbox.go）。本文件只做类型别名与
// 转发，保证主模块对外 API 不变；不得在此重新实现 wazero 执行面。

import (
	rootwasm "github.com/Mirelth/Mirelth-Synth/wasm"
)

// Sandbox WASM 沙箱实例（运行时内核，类型别名）。
type Sandbox = rootwasm.Sandbox

// SandboxConfig WASM 沙箱配置（运行时内核，类型别名）。
type SandboxConfig = rootwasm.SandboxConfig

// WASMModuleInfo 描述静态审计得到的 WASM 模块导入/导出与 ABI 信息。
type WASMModuleInfo = rootwasm.WASMModuleInfo

// NewSandbox 创建 WASM 沙箱（转发到运行时内核）。
func NewSandbox(config SandboxConfig) *Sandbox {
	return rootwasm.NewSandbox(config)
}

// DefaultSandboxConfig 返回默认沙箱配置（转发到运行时内核）。
func DefaultSandboxConfig() SandboxConfig {
	return rootwasm.DefaultSandboxConfig()
}

// InspectWASM 静态审计 WASM 字节码的导入段、导出函数与内存 ABI，不执行任何代码。
func InspectWASM(wasmBytes []byte) (*WASMModuleInfo, error) {
	return rootwasm.InspectWASM(wasmBytes)
}
