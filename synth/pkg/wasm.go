// Stability: Experimental — v3.0.0 新增 WASM 沙箱tool能力，v8.0 正式保留为核心安全边界公共面。
package synth

import (
	"github.com/Mirelth/Mirelth-Synth/v8/synth/wasm"
)

// ===== WASM 沙箱 =====

// WASMSandbox WASM 沙箱实例，基于 wazero 运行时
type WASMSandbox = wasm.Sandbox

// WASMSandboxConfig WASM 沙箱配置
type WASMSandboxConfig = wasm.SandboxConfig

var (
	// NewWASMSandbox 创建 WASM 沙箱
	NewWASMSandbox = wasm.NewSandbox
	// DefaultWASMSandboxConfig 返回默认沙箱配置
	DefaultWASMSandboxConfig = wasm.DefaultSandboxConfig
)

// ===== WASM tool适配器 =====

// WASMToolAdapter 将 WASM 模块适配为tool接口
type WASMToolAdapter = wasm.WASMToolAdapter

// WASMToolMetadata WASM tool元数据
type WASMToolMetadata = wasm.ToolMetadata

// WASMToolResult WASM tool执行结果
type WASMToolResult = wasm.WASMToolResult

// WASMUploadRequest WASM tool上传请求
type WASMUploadRequest = wasm.UploadRequest

// WASMUploadResponse WASM tool上传响应
type WASMUploadResponse = wasm.UploadResponse

// WASMModuleInfo 描述 WASM 字节码静态解析得到的导出、导入、内存与特性信息。
type WASMModuleInfo = wasm.WASMModuleInfo

var (
	// NewWASMToolAdapter 创建 WASM tool适配器
	NewWASMToolAdapter = wasm.NewWASMToolAdapter
	// WASMInspect 静态解析 WASM 字节码的元信息（导出函数、导入函数、内存页数等）
	WASMInspect = wasm.InspectWASM
)

// ===== WASM 签名验证 =====

var (
	// WASMVerifySignature 验证 WASM 字节码的 Ed25519 签名
	WASMVerifySignature = wasm.VerifySignature
	// WASMSignWASM 使用 Ed25519 私钥对 WASM 字节码签名
	WASMSignWASM = wasm.SignWASM
	// WASMGenerateKeyPair 生成 Ed25519 密钥对
	WASMGenerateKeyPair = wasm.GenerateKeyPair
	// WASMKeyFingerprint 计算公钥的指纹
	WASMKeyFingerprint = wasm.KeyFingerprint
)
