// Package wasm 提供独立的签名 WASM 工具沙箱与 Ed25519 验签/静态审计公共入口。
// 按需引入本包时不会拉入 gRPC、pgvector 或 YAML 依赖。
package wasm

import (
	internalwasm "github.com/Mirelth/Mirelth-Synth/v8/synth/wasm"
)

type (
	Sandbox         = internalwasm.Sandbox
	SandboxConfig   = internalwasm.SandboxConfig
	WASMToolAdapter = internalwasm.WASMToolAdapter
	ToolMetadata    = internalwasm.ToolMetadata
	WASMToolResult  = internalwasm.WASMToolResult
	UploadRequest   = internalwasm.UploadRequest
	UploadResponse  = internalwasm.UploadResponse
	ModuleInfo      = internalwasm.WASMModuleInfo
)

var (
	NewSandbox           = internalwasm.NewSandbox
	DefaultSandboxConfig = internalwasm.DefaultSandboxConfig
	NewWASMToolAdapter   = internalwasm.NewWASMToolAdapter
	VerifySignature      = internalwasm.VerifySignature
	SignWASM             = internalwasm.SignWASM
	GenerateKeyPair      = internalwasm.GenerateKeyPair
	KeyFingerprint       = internalwasm.KeyFingerprint
	InspectWASM          = internalwasm.InspectWASM
)
