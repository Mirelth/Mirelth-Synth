# Synth v8.0.0 变更日志

> **发布主题**：公共 API 承诺面瘦身（聚焦纯 Go 嵌入式运行时 + 本地签名 WASM 沙箱 + A2A）与 SIV 主版本升级（`/v7` → `/v8`）。

## 破坏性变更（Breaking Changes）

1. **SIV 模块路径升级**：
   - Go 主模块路径由 `github.com/Mirelth/Mirelth-Synth/v7` 升级为 `github.com/Mirelth/Mirelth-Synth/v8`。
   - 已有项目可使用 `synth migrate` 一键改写 import 路径与 `go.mod`。
2. **`pkg/` 公共承诺面瘦身（共移除 360 个导出符号）**：
   - 移出 13 个零外部采用的周边 re-export 文件（底层 `internal/*` 实现与 CLI 功能完整保留）：
     `autonomy.go`、`chaos.go`、`debugger.go`、`governance.go`、`intelligence.go`、`marketplace.go`、`realtime.go`、`reflection.go`、`skills.go`、`soak.go`、`strategy.go`、`supervisor.go`、`tool_learning.go`。
   - 删除经 v7.2 A/B 实证反向显著（-47.8pp, p=0.001）的 `EnhancedPlanner` 族 3 个符号（`EnhancedPlanner`、`NewEnhancedPlanner`、`NewEnhancedPlannerWithBudget`）。
   - 随能力归档 6 个仅演示已移出周边公共面的示例目录。
3. **保留并转正的核心公共面**：
   - 保留 `pkg/wasm.go`（本地零依赖签名 WASM 沙箱，Synth 核心安全护城河），移除 `[v8.0-cut]` 标记。
   - 保留 `pkg/otel.go`（零配置 `TelemetryFromEnv` / `WithTelemetry` / `Tracer`），保障脚手架项目开箱遥测不回归。
   - 保留 `ErrOutputTooLong`（迁入 `pkg/errors.go`，维持错误码 `GOV_003` 完整）与 `WithWorldModel`（维持显式 opt-in）。

## 工程与体验改进

- Go 工具链最低版本由补丁级 `1.26.10` 放宽至 `1.26.0`。
- 修复 Windows 路径禁锢绕过、反斜杠分词漏洞、MCP Stdio 写超时死锁、MCP 子进程环境变量大小写过滤失效、A2A SSE 订阅竞态及 `synth run` / `synth start` Windows 跨盘符与 `.exe` 启动问题。
