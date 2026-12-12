// Package wasm 是 Synth 主模块的 WASM 宿主集成层。
//
// # 职责边界（M3 收口，见 docs/项目评估与纯Go转型追赶计划.md §3.2 L3）
//
// 运行时内核（wazero 生命周期、内存 ABI、Ed25519 签名、静态审计）全部在
// 根 wasm 模块 github.com/Mirelth/Mirelth-Synth/wasm（纯运行时，仅依赖
// 标准库 + wazero）。本包只负责宿主侧策略与桥接：
//
//   - 注册策略：WASMToolAdapter.RegisterTool 强制 A6 签名前置（缺签/验签失败
//     一律拒绝），并把模块装载进内核 Sandbox；
//   - 工具桥接：ToolMetadata / WASMToolResult 。AsTool 把已注册工具适配为
//     internal/tools.Tool，供 ReActAgent 运行时直接调用；
//   - 对外 API 保持：Sandbox / SandboxConfig / InspectWASM / 签名函数以
//     类型别名与薄转发暴露，行为与收口前一致。
//
// 本包**不得**出现第二份实现：不 import wazero、不写 alloc→write→call→read、
// 不自带 Ed25519 原语。synth/internal/security/wasm_single_source_test.go
// 以确定性断言拦截漂移。
package wasm
