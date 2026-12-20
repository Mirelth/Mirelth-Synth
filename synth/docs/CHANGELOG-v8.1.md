# Synth v8.1.0 Changelog

> **版本**：`v8.1.0` · **模块路径**：`github.com/Mirelth/Mirelth-Synth/v8`  
> 完整发布摘要另见 [`docs/发布说明-v8.1.0.md`](../../docs/archive/发布说明-v8.1.0.md)。

## 新增与增强
- **类型安全 Go DX & `synth/pkg/core`**：新增 `NewTypedTool`、`RunTyped[T]`、`RunContext`，以及轻量化核心子包 `synth/pkg/core`（零 `grpc`/`wazero`/`pgx`/`yaml`）。
- **`StateGraph[S]`、`GraphAgent` & `Runner`**：新增一等公民 `GraphAgent`、持久化状态图与 HITL 审批断点恢复；新增基于 `modernc.org/sqlite` 的 `SQLiteSessionHistoryStore` 并修复 `Runner.sessionLocks` 内存泄漏。
- **`synth/pkg/skills` & `synth/pkg/eval`**：新增纯标准库 `SKILL.md` 加载器、受控技能自进化流水线及零重依赖用户态评测子包。
- **MCP Streamable HTTP + OAuth 2.1**：新增纯标准库 `MCPHTTPTransport`（`NewMCPHTTPTransport`）、`Mcp-Session-Id` 会话追踪、大响应 SSE 解析与 `TokenProvider` OAuth 2.1 自动刷新重试。
- **纯标准库云原厂 LLM Provider**：新增 AWS Bedrock（SigV4 + 二进制 EventStream，`NewBedrockProvider`）与 Google Vertex AI（`NewVertexProvider`）。
- **零 Node 离线 `synth studio` DevUI**：纯 Go `embed.FS` + Vanilla JS + SVG，提供 Playground、StateGraph & HITL、WASM Security & Ed25519、Eval Regression 四大面板。
- **纯 Go CI 与性能优化**：`eval-manifest` 校验与生成迁移至 `synth/cmd/synth-check` 并移除仓库内 Python CI 依赖；优化 `Pool` 锁竞争与分配，进程内冷启动降至 `543 µs`、吞吐达 `12,650.22 sessions/s`。
