# Synth v9.0.0 变更记录

> 发布日期：2026-12-20
> 主版本切版：SIV 模块路径 `/v8` → `/v9`，完成核心运行时大瘦身与架构防膨胀门禁固化。

## 破坏性变更（Breaking）

- **SIV 模块路径升级**：主模块路径由 `github.com/Mirelth/Mirelth-Synth/v8` 升级为 `github.com/Mirelth/Mirelth-Synth/v9`（`synth/operator` 同步升级为 `/v9/synth/operator`），可通过 `synth migrate`（默认 `/v8` → `/v9`）一键 AST 改写下游 `import` 与 `go.mod`。
- **重型外围包剥离至 `contrib/`（不加入默认 `go.work`/`go test`）**：迁出 `cluster`、`chaos`、`debugger`、`learning`、`autonomy`、`realtime`、`marketplace`、`admin` 与 `worldmodel`（共 9 个目录，含 2026-12-20 维护者批准 Option C 修订 `AGENTS.md` §4.1/§5 后迁出的 `worldmodel/`）。
- **伞包 `synth/pkg` 极简收敛**：由 ~1,069 个导出符号收敛至 **143** 个核心兼容符号（`synth/pkg/api_surface.golden`）；推荐新项目直接按需引入模块化轻量子包 `synth/pkg/{core,llm,a2a,wasm,skills,eval,studio,logger}`。
- **编排栈收敛 & `internal/agent/` 拍平**：移除 `dag`/`workflow`/`strategy`/`collaboration`/`self_bootstrap` 与 legacy A2A/MCP 重复实现，将 12 个小包拍平进 `package agent`，`synth/internal/agent/` 直接子目录由 36 降至 **12**。

## 新增与增强

- **离线 DevUI `synth studio` + `synth/pkg/studio`**：接入 Playground、StateGraph & HITL、WASM Security & Ed25519、Eval Regression 四大真实后端适配器。
- **Middleware 解耦层**：新增 `RunMiddleware` / `TurnMiddleware` / `ToolMiddleware`，移除 `worldmodel` 主循环挂钩，默认 ReAct 路径零额外分支开销。
- **架构防膨胀预算门禁**：`synth/cmd/synth-check` 固化 4 项硬上限：`synth/internal/agent/` 子目录 `<= 12`、`go.work` `use` `<= 4`、`synth/pkg/api_surface.golden` 符号 `<= 180`、`docs/` 一级文档 `<= 20`。

## 质量、文档与测试提纯

- **测试提纯**：清理 8 个低价值 `coverage_boost*` / `*_api_full_test.go` 文件（删除 2,567 行），保留全部安全不变式（INV-0 A1–A8）、契约与并发测试；核心覆盖率保持 `internal/agent` 86.6%、`internal/llm` 76.4%、`pkg` 82.8%。
- **文档归档**：38 篇历史过程文档移入 `docs/archive/`，`docs/` 一级仅保留 18 篇权威文档，全仓 Markdown 相对死链清零。
- **缺陷修复**：包含跨会话克隆隔离、`StateGraph` `WithStepObserver` 实时流式推送与多取消句柄、`WithCacheThreshold` 告警日志、`wasm` 导入白名单拒绝时资源释放与私钥长度校验、以及 `edge-gateway` 线程安全与半开熔断修复。
