# internal/ 模块上下文路由

> 本文件为嵌套上下文路由，适用于 `synth/internal/` 下所有子模块。
> 根规则见仓库根目录 [`AGENTS.md`](../../AGENTS.md)，本文件仅补充 internal 特有的模块边界与依赖方向约束。

## 模块总览

本目录包含顶层 28 个子包；其中 `agent/` 下另有 34 个子包，本表仅列常被跨包引用的 a2a/planning/reflection/tool_learning 等（完整清单见 `internal/agent/` 目录）。

| 子包 | 职责 |
|------|------|
| `admin/` | Admin HTTP API（调试/管理接口） |
| `agent/` | ReActLoop 引擎 + 协议式微内核（顶层入口） |
| `agent/a2a/` | Agent2Agent 协议实现（JSON-RPC / SSE / gRPC） |
| `agent/transport/` | 跨进程传输核心接口与 HTTP 实现（轻量，零 gRPC 传递依赖） |
| `agent/transport/grpctransport/` | 跨进程 gRPC 传输子包（仅显式引入 gRPC 时拉入 protobuf/grpc） |
| `agent/planning/` | 任务规划器 |
| `agent/realtime/live/` | 常驻运行时（自唤醒 / 闲时自调度 / 崩溃自愈 / soak 压缩口径） |
| `agent/reflection/` | Agent 自反思能力 |
| `agent/tool_learning/` | 工具学习/自动发现 |
| `agent/worldmodel/` | 世界模型（状态图/预演/回溯/state-checkpoint；自 v6.1 起 opt-in，**默认仍关闭**："v7.0 翻默认"未执行） |
| `audit/` | 审计日志（事件模型唯一真相源，agent/observability 复用其 Event） |
| `chaos/` | 混沌工程故障注入 |
| `concurrency/` | 文件锁等并发原语 |
| `config/` | 配置热加载 |
| `debugger/` | 调试器 / Inspector / 可视化编辑器 |
| `eval/` | 评估框架（用例集 / 注册表 / 基准 / 统计） |
| `eval/agentkit/` | Agent 行为评估执行面（匹配 / 包含 / 工具使用 / 组合 / LLM 判定评估器与套件执行器） |
| `events/` | 内部事件总线 |
| `governance/` | 治理策略（配额/租户/策略引擎） |
| `guardrail/` | 输入/输出护栏（注入检测、PII、主题过滤） |
| `health/` | 健康检查 |
| `jsonutil/` | JSON 工具（对象池等） |
| `llm/` | LLM 抽象层与多家 Provider 实现 |
| `logger/` | 日志抽象 |
| `marketplace/` | Agent 模板市场（模板注册表 / 远程目录 / 部署 / 分布式部署）+ 插件远程协议与 cosign 验签 |
| `memory/` | 记忆存储（SQLite / InMemory / RAG / HNSW Vector，零 pgx 传递依赖） |
| `memory/pgvectorstore/` | PostgreSQL/pgvector 向量存储隔离扩展子包（包装根 `pgvector/` 模块） |
| `metrics/` | Prometheus 指标收集 |
| `multi_agent/` | 多 Agent Swarm 编排（经 pkg Experimental 导出） |
| `observability/` | trace → 指标 → 审计 全链路关联；OTel 桥接与 OTLP 导出在 `observability/export/otel` |
| `orchestration/` | 编排模式（Pipeline / Handoff / DAG / GroupChat / Debate） |
| `persist/` | 状态持久化与 Checkpoint |
| `pool/` | 多 Agent 调度与会话管理 |
| `resilience/` | 弹性（熔断/重试） |
| `security/` | ACL / Sandbox / 路径校验 |
| `self_bootstrap/` | Synth 用 Synth 自举 |
| `studio/` | Studio 面板后端 |
| `tools/` | 工具系统（注册表、执行器、`mcp.go` 生产 MCP 客户端/注册表、内置工具） |
| `tools/mcp/` | 独立 MCP Server / 低层协议子包（服务端工具暴露，与父包客户端职责分离） |
| `tools/builtin/` | filesystem / shell / web / api / database / code_execution |

> **已废弃兼容入口（Removed in v9.0）**：`agent/eval/`、`agent/marketplace/`、`agent/live/`
> 自 v8.0 Batch 6 起仅保留类型别名与构造器转发，实现单一事实源分别为
> `eval/agentkit/`（Agent 行为评估执行面）、`marketplace/`（模板市场与插件远程协议）、
> `agent/realtime/live/`（常驻运行时）。仓库内调用方一律直接引用 canonical 包，
> 仅 `agent/eval/adapters.go` 的 `core.Agent` 适配胶水随兼容包保留以便外部代码平滑迁移。

> **公共 API 模块化分层（`synth/pkg` vs `synth/pkg/*`）**：
> - `synth/pkg/` 为完整汇总公共入口（含全部可选能力，与 `api_surface.golden` 对齐）；
> - `synth/pkg/core/`（纯标准库核心 + SQLite/Tools/Memory，零 `grpc`/`wazero`/`pgx`/`yaml`）、`synth/pkg/llm/`（纯标准库 LLM 抽象与 10+ Provider，零重三方依赖）、`synth/pkg/wasm/`（`wazero` 沙箱公共封装）、`synth/pkg/a2a/`（A2A HTTP/gRPC 公共封装）提供按需裁剪入口，并由 `deps_boundary_test.go` 强制回归门禁。

## 依赖方向约束（与根 AGENTS.md §4.2 一致）

```
        ┌────────────────────────────────────────┐
        │           agent/  (顶层)               │
        │   引用 llm, memory, persist, tools    │
        └────┬───────┬───────┬───────────┬──────┘
             │       │       │           │
        ┌────▼─┐ ┌───▼──┐ ┌──▼───┐ ┌────▼────┐
        │ llm  │ │memory│ │persist│ │  tools  │
        └──────┘ └──────┘ └───────┘ └────┬────┘
                                          │
                                     ┌────▼────┐
                                     │  pool   │
                                     └─────────┘
```

### 分层规则

1. **顶层 — `agent/`**：可引用 `llm/memory/persist/tools/pool/orchestration/security/metrics/observability/events/config/prompt/concurrency/guardrail/health/logger/jsonutil/resilience` 等下层/横向模块。
2. **核心下层 — `llm/`、`memory/`、`persist/`、`tools/`**：
   - 禁止 import `agent/`、`pool/`、`orchestration/`、`debugger/`、`admin/`。
   - 可引用同层或更基础的横向模块（如 `logger/`、`jsonutil/`、`events/`）。
3. **横向支撑层 — `orchestration/`、`debugger/`、`metrics/`、`guardrail/`、`security/`、`events/`、`config/`、`admin/`、`chaos/`、`eval/`、`governance/`、`health/`、`audit/`、`resilience/`、`concurrency/`、`logger/`、`jsonutil/`、`observability/`、`studio/`、`self_bootstrap/`、`marketplace/`、`multi_agent/`**：
   - 可消费 `agent/` 及以下模块能力。
   - 不得被 `llm/memory/persist/tools` 反向引用。
4. **`pool/`**：处于 `tools/` 下层，可引用 `tools/`、`agent/` 及横向模块。

### 禁止的 import 方向

| 禁止方 | 不得 import |
|--------|-------------|
| `llm/` | `agent/`、`pool/`、`orchestration/`、`debugger/`、`admin/` |
| `memory/` | `agent/`、`pool/`、`orchestration/`、`debugger/`、`admin/` |
| `persist/` | `agent/`、`pool/`、`orchestration/`、`debugger/`、`admin/` |
| `tools/` | `agent/`、`pool/`、`orchestration/`、`debugger/`、`admin/` |

## 第三方依赖边界

在 internal/ 内使用白名单外依赖的限制（详见根 AGENTS.md §2.1）：

- `modernc.org/sqlite` → `memory/`、`llm/`（cache_sqlite）、`persist/`（sqlite_checkpoint）、`tools/`（builtin database / data_tools）
- `google.golang.org/grpc` + `protobuf` → 仅 `agent/a2a/` 及其子包、`agent/cluster/`（grpc_bus）、`agent/transport/grpctransport/`（及 `pkg/a2a/` 导出）
- `go.etcd.io/etcd/client/v3` → 仅 `persist/` 与 `agent/cluster/`（均带 `etcd` build tag）
- `github.com/redis/go-redis/v9` → 仅 `persist/`（`redis` build tag）
- `github.com/jackc/pgx/v5` → **禁止在 internal/ 直接 import**；仅由 `pgvector/` 独立模块 require，internal 仅在隔离扩展子包 `memory/pgvectorstore/` 中通过 `github.com/Mirelth/Mirelth-Synth/pgvector` 间接使用
- `gopkg.in/yaml.v3` → 仅 `config/`、`governance/`（策略/配置 YAML 解析）

## 编码约定

- 中文注释，与根 AGENTS.md §3 一致
- TDD 强制：先写 `_test.go`，再写实现
- 接口优先：跨模块交互通过接口解耦
- 并发安全：共享状态必须加锁
- 错误处理：使用 `pkg/errors.go` 中的错误变量
- 测试中使用 `WithInMemory()` / `MockLLM` / `httptest.Server` 隔离外部依赖
