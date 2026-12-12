// Package wasm 是 Synth 的 WASM 纯运行时内核（工作区根 wasm/ 独立模块）。
//
// # 职责边界（M3 收口，见 docs/项目评估与纯Go转型追赶计划.md §3.2 L3）
//
// 本包是 WASM 执行面的**唯一事实源**，只依赖 Go 标准库与 wazero，不依赖主模块
// （github.com/Mirelth/Mirelth-Synth/v8）的任何包，因此可被外部嵌入方单独引入：
//
//   - 运行时：Runtime（编译缓存 + 按模块名调用）、Sandbox（导入段白名单 +
//     匿名实例化 + 内存 ABI 执行）——wazero 的唯一使用点；
//   - 内存 ABI：alloc → write → call → read → free 只有一份实现（invoke.go），
//     Runtime.Call 与 Sandbox.ExecuteWithMemory 共用；
//   - 签名：Ed25519 over SHA-256(工件) 的唯一实现（signing.go）——A6 签名前置
//     依赖的判定算法在全仓只此一份；
//   - 静态审计：InspectWASM 枚举导入段/导出函数/内存 ABI（A7 判定输入）。
//
// # 与主模块 synth/wasm 的分工
//
// 主模块的 github.com/Mirelth/Mirelth-Synth/v8/synth/wasm 是**宿主集成层**：
// 它在本包之上实现签名门控的注册表（WASMToolAdapter，A6）、工具元数据与
// tools.Tool 桥接，并把本包的 Sandbox/Signing/InspectWASM 以薄封装形式对外
// 保持原 API。注册策略（哪些模块可进注册表、公钥如何钉扎）不在本包实现——
// 本包只回答「如何安全执行」，不回答「谁被允许执行」。
//
// 任何新的运行时/签名/ABI 逻辑必须落在本包；synth/wasm 出现第二份实现
// （例如 Ed25519 原语、直接调用 wazero 内存 API）即违反收口约束，由
// synth/internal/security/wasm_single_source_test.go 以确定性断言拦截。
package wasm
