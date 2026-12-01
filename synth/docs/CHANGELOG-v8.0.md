# Synth v8.0.0 变更日志

> **发布主题**：公共 API 承诺面瘦身（聚焦纯 Go 零 CGO 嵌入式运行时 + 本地签名 WASM 沙箱 + A2A）、SIV 主版本升级（`/v7` → `/v8`），以及 A2A 持久化恢复、现代 Go `iter.Seq2` 流、标准 AG-UI SSE 协议与单二进制安全巡检标杆应用。

## 破坏性变更（Breaking Changes）

1. **SIV 模块路径升级**：
   - Go 主模块路径由 `github.com/Mirelth/Mirelth-Synth/v7` 升级为 `github.com/Mirelth/Mirelth-Synth/v8`。
   - 已有项目可使用 `synth migrate` 一键改写 import 路径与 `go.mod`。
2. **`pkg/` 公共承诺面瘦身（共移除 360 个导出符号）**：
   - 移出 13 个零外部采用的周边 re-export 文件（底层 `internal/*` 实现与 CLI 功能完整保留）：
     `autonomy.go`、`chaos.go`、`debugger.go`、`governance.go`、`intelligence.go`、`marketplace.go`、`realtime.go`、`reflection.go`、`skills.go`、`soak.go`、`strategy.go`、`supervisor.go`、`tool_learning.go`。
   - 删除经 v7.2 A/B 实证反向显著（-47.8pp, p=0.001）的 `EnhancedPlanner` 族 3 个符号（`EnhancedPlanner`、`NewEnhancedPlanner`、`NewEnhancedPlannerWithBudget`）。
   - 升级 `pkg/v8_cut_scope_test.go` 为后 v8.0 防复辟回归守卫；归档 6 个仅演示已移出周边公共面的示例目录。
3. **保留并转正的核心公共面**：
   - 正式保留 `pkg/wasm.go`（本地零依赖 Ed25519 签名 + `wazero` WASM 沙箱，Synth 核心安全护城河），移除 `[v8.0-cut]` 标记。
   - 正式保留 `pkg/otel.go`（零配置 `TelemetryFromEnv` / `WithTelemetry` / `Tracer`），保障脚手架项目开箱遥测不回归。
   - 保留 `ErrOutputTooLong`（迁入 `pkg/errors.go`，维持错误码 `GOV_003` 完整）与 `WithWorldModel`（维持显式 opt-in）。

## 新特性（New Features）

1. **A2A 双协议面任务级持久化与进程重启断点恢复**：
   - 新增纯 Go 标准库原子文件存储 `A2AFileTaskStore`（SHA-256 安全文件名 + tmp/rename 原子落盘），实现 `A2ATaskStore` / `A2AOpenTaskStore` 双协议面持久化接口。
   - `TaskManagerImpl`（`NewA2ATaskManagerWithStore`）与 `OpenInteropServer`（`WithTaskStore`）全面支持写穿透落盘、写入失败回滚与进程重启后 `ResumePendingTasks()` 自动恢复未终结任务。
2. **现代 Go 1.23+ 流式 DX（`iter.Seq2`）与标准 AG-UI SSE 协议适配层**：
   - 新增全事件流迭代器 `EventsSeq(ctx, msg) iter.Seq2[StreamEvent, error]`，并在 `ReActAgent` 与 `CapabilityAgent` 上完整暴露；提前 `break` 自动取消下游上下文防止 goroutine 泄漏。
   - 新增纯标准库 AG-UI SSE 处理器 `synth.NewAGUIHandler(agent)`（兼容任意 `synth.Agent`），支持 1MB 请求体上限保护与标准事件帧（`RUN_STARTED`、`TOOL_CALL_START/ARGS/END/RESULT`、`TEXT_MESSAGE_START/CONTENT/END`、`RUN_FINISHED`、`RUN_ERROR`），可直接对接 AG-UI 兼容前端生态。
3. **单二进制内网安全巡检标杆应用 `secops-audit`**：
   - 新增 `synth/ecosystem/examples/secops-audit`（100% 仅依赖 `synth/pkg` 与 Go 标准库，零 `internal/*` 导入、零 CGO），完整演示目录禁锢只读审计（资产盘点 + 脱敏密钥扫描 + Dockerfile/YAML/Go 安全基线检查）、fail-closed Ed25519 公钥钉扎 + `wazero` WASM 沙箱插件门控、CI 高危门禁（`--fail-on-high`）、以及 `--serve-agui` 标准 SSE 服务模式。

## 安全、跨平台与工程改进

- Go 工具链最低版本由补丁级 `1.26.10` 放宽至 `1.26.0`（降低下游接入摩擦；官方发布流水线与生产镜像仍固定使用已修补标准库 CVE 的 `go1.26.10`）。
- 修复 Windows 路径禁锢绕过、反斜杠分词漏洞与 eval 沙箱绝对路径漏判。
- 修复 Windows 下 MCP Stdio 写超时永久死锁与子进程环境变量大小写过滤失效。
- 修复 A2A SSE 先 Flush 后订阅引发的状态事件竞态丢失。
- 修复 Windows 下 `synth run` 缺少 `.exe` 后缀与跨盘符 `go.mod replace` 失效问题。
- 重签跨语言信任链测试夹具、同步跨语言 API 契约基线，并将主机边界断言 A2/A3 静态扫描改造为纯 Go 跨平台 fail-closed 实现。
