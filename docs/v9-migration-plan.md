# Synth v9.0 迁移与瘦身路线图

> **完整执行手册与最新再评估（2026-12-19）**：请优先阅读 [`v9-大瘦身执行方案与再评估.md`](v9-大瘦身执行方案与再评估.md)（含精确 LOC 总账、Phase 0–5 逐阶段指令与 30/60/90 天破冰计划）。
>
> 本文档在 v8.0.0 API 冻结期内（受 `synth/pkg/api_surface.golden`、`synth/scripts/api-extract/testdata/api-contract.json` 与 `synth/pkg/deprecation_residual_test.go` 约束）规划 v9.0.0 的破坏性瘦身与架构收敛步骤。

## 1. 独立子模块与零 `replace` 安装

- **`wasm/` 独立发布已完成**：`wasm/v0.1.0` 已打标并推送至远端，根 [go.mod](../go.mod) 已移除 `replace github.com/Mirelth/Mirelth-Synth/wasm => ./wasm`，本地工作区解析由 [go.work](../go.work) 接管。
- **验收命令**（发布 `v8.x` / `v9.0.0` tag 后）：
  ```bash
  GOPROXY=https://proxy.golang.org go install github.com/Mirelth/Mirelth-Synth/v8/synth/cmd/synth@latest
  ```

## 2. 伞包 `synth/pkg/`（1,080 符号）→ 轻量子包迁移对照

v9.0.0 计划将总入口 `synth/pkg` 收敛为轻量子包组合，消除不必要传递依赖（`grpc`、`protobuf`、`wazero`、`pgx`、`yaml.v3`）：

| 能力域 | v8 伞包入口 | v9 推荐轻量子包 | 依赖边界 |
| :--- | :--- | :--- | :--- |
| 核心 Agent / ReAct / Tools / Memory / AG-UI | `synth/pkg` | `synth/pkg/core` | 零 `grpc`/`wazero`/`pgx`/`etcd`/`redis`/`yaml` |
| LLM Provider 与弹性重试/熔断 | `synth/pkg` | `synth/pkg/llm` | 仅 Go 标准库 |
| WASM 沙箱与 Ed25519 验签 | `synth/pkg` | `synth/pkg/wasm` | 仅拉入 `wazero` 与 `wasm/` |
| A2A HTTP JSON-RPC / gRPC 传输 | `synth/pkg` | `synth/pkg/a2a` | 显式按需引入 `grpc`/`protobuf` |
| 实验性能力（`worldmodel`、`cluster`、`debate` 等） | `synth/pkg` | 从核心公共包移除或迁至独立实验包 | 不污染主公共契约 |

## 3. 编排栈与废弃入口收敛清单

1. **已完成的 StateGraph 真状态升级（v8 兼容落地）**：
   - `synth/internal/orchestration/pipeline.go` 已从 `StateGraph[struct{}]` 升级为可 JSON 往返的 `pipelineState`（承载 `Input`、`Aborted`、`ErrMsg`、`Results`）。
   - `synth/internal/agent/dag/dag_graph.go` 已从 `StateGraph[struct{}]` 升级为可 JSON 往返的 `dagState`（承载 `Nodes` 与 `Order` 并由 `merge` 真实合并并发分支）。
2. **v9.0 待合并/移除清单**：
   - 将 `synth/internal/agent/orchestration.go`（`Pipeline` / `Handoff` / `ParallelRun`）与 `synth/internal/agent/collaboration/` 统一收敛到 `synth/internal/orchestration/` + `StateGraph` 内核，消除 4 套并存编排栈。
   - 移除 `synth/internal/agent/a2a/server.go` 中已超期的 legacy `A2AServer`（统一由 `OpenInteropServer` + gRPC 提供）。
   - 移除 `synth/internal/agent/eval/`、`synth/internal/agent/marketplace/`、`synth/internal/agent/live/` 兼容转发包，统一指向 canonical 包。
