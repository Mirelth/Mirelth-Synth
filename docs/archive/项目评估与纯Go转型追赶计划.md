# Synth 深度评估、主流框架对标与纯 Go 转型追赶计划

> **文档日期**：2026-12-12 · **基线版本**：v8.0.0（Go `1.26.0+`，`github.com/Mirelth/Mirelth-Synth/v8`）  
> **定位**：基于仓库代码级实测、主流 Go/跨语言 Agent 框架 12 维度功能对标、以及 L1/L2/L3 三层彻底纯 Go 化改造的完整行动指南。

---

## 一、项目深度现状评估（v8.0.0 代码级实况诊断）

### 1.1 已验证核心优势

Synth 在 `v8.0.0` 完成公共 API 瘦身与 SIV 模块升级（`/v7` → `/v8`），核心定位明确：**面向内网、嵌入式、高并发与强安全边界场景的纯 Go、零 CGO 单二进制 AI Agent 运行时**。代码库已验证的技术优势包括：

1. **零 CGO 单二进制与嵌入式混合记忆**：
   - 全栈 `CGO_ENABLED=0`，内置 `modernc.org/sqlite` + FTS5 + HNSW 向量索引 + RRF 混合 RAG（并独立提供可选 `pgvector/` 模块）。
   - 无需 Python 运行时、Docker 或外部 Redis/Postgres 即可跑通完整 Agent 闭环。
2. **INV-0 安全边界与签名 WASM 沙箱**：
   - `AGENTS.md` §2.3 确立 `INV-0`：宿主运行期零写入、零编译、零加载 agent 生成代码；确定性断言 `A1–A8` 全量进 CI。
   - 集成 `wazero` 纯 Go WASM 运行时，配合本地零依赖 Ed25519 签名验证与公钥钉扎（`synth wasm keygen/sign/verify/inspect/init`），以及 fail-closed 路径/符号链接禁锢。
3. **开放标准协议与现代 Go 流式能力**：
   - **A2A 跨进程互操作**：同时支持 gRPC 与 HTTP JSON-RPC/SSE 双协议面，具备 `A2AFileTaskStore` 原子落盘与 `ResumePendingTasks()` 进程重启恢复。
   - **MCP 与 AG-UI**：内置 MCP client/registry 与 server 协议；提供 Go 1.23+ 原生 `iter.Seq2` 全事件流（`EventsSeq`）及纯标准库 **AG-UI SSE** 处理器（`synth.NewAGUIHandler`）。
4. **模块化公共子包与标杆单二进制应用**：
   - 公共导出已拆分为轻重分明的子包：`synth/pkg/llm`（209 传递依赖，仅标准库）、`synth/pkg/core`（285 传递依赖，零 `grpc`/`wazero`/`pgx`/`yaml`）、`synth/pkg/wasm`（270 传递依赖）、`synth/pkg/a2a`（360 传递依赖），以及伞包 `synth/pkg`（484 传递依赖）。
   - 标杆应用 `synth/ecosystem/examples/secops-audit`（100% 仅依赖 `synth/pkg` 与标准库）完整跑通只读巡检 + 签名 WASM 插件 + `--serve-agui`。
5. **罕见的工程与实验纪律**：
   - 公开披露负面实验并主动裁切：世界模型 `WithWorldModel()` 因 A/B 实验（112 对，+5.4pp，McNemar `p=0.1796`）未达 `+15pp & p<0.05` 门禁而拒绝转正；`EnhancedPlanner` 因在短视界 ReAct 任务上实测 `-47.8pp (p=0.001)` 已在 `v8.0.0` 从 `pkg/` 切除并由 `pkg/v8_cut_scope_test.go` 锁定防复辟。

### 1.2 深水区结构性病灶（代码级实测）

如果仅把目光停留在 `sdk/typescript`，会严重低估当前仓库的"非 Go 渗透"与内部架构熵增。实测全仓 2,494 个受跟踪文件中，`.go` 占 1,439 个（57.7%），其余 1,055 个文件暴露出更深层的结构性问题：

1. **外部采用归零（头号生存风险）**：
   - `ADOPTERS.md` 当前为空（0 家外部采用者）。单人维护者精力长期被多语言、多前端、多脚本与周边工具链严重摊薄。
2. **非 Go 工具链已渗透到构建、容器、CI 与内网运行路径**：
   - **多语言 SDK 与插件**：`sdk/typescript`（430 文件）、`sdk/python`（7 文件）、`sdk/rust`（8 文件）、`extensions/vscode`（20 文件）、`extensions/browser-extension`（25 文件）。
   - **容器与构建系统被 Node 绑定**：`synth/Dockerfile` 的 Stage 2 使用 `node:20-alpine`，且 **Stage 3 最终运行镜像竟仍是 `node:20-alpine`**，完全背离"单二进制零依赖 Go 运行时"核心卖点；`synth/docker-compose.yml` 包含 `ts-demo`；`synth/demo/` 含 `ts-basic.ts` 与 `run-ts.sh`。
   - **CI/CD 双平台维护成本高企**：`.github/workflows/ci.yml` 包含 `ts-test`、`python-sdk`、`rust-sdk`、`dual-line-recall`、`cross-language-check`、`docs-build` 等非 Go Job；`nightly.yml` 含 `ts-llm-benchmark`、`dual-bench`；`release.yml` 含 `npm-publish`；另有独立 `vscode-release.yml`；`.cnb.yml` 也包含 2 个 `node:24` 阶段并调用 `.mjs` 检查脚本。
   - **Studio 前端割裂与离线破坏**：`synth/studio/web/` 使用 Vite + React + TypeScript（41 个文件）；更隐蔽的是 `synth/internal/studio/handler.go` 第 266 行硬编码外链 `https://cdn.jsdelivr.net/npm/chart.js@4.4.0/dist/chart.umd.min.js`，直接破坏内网/离线环境可用性。
   - **脚本与文档工具链混杂**：`scripts/` 目录下 31 个文件中包含 11 个 `.mjs` 与 13 个 `.py`；`synth/scripts/` 遗留 `fix_bom.ps1`、`fix_dag_*.ps1` 等一次性修复脚本；`synth/docs/mkdocs.yml` 依赖 Python MkDocs。
   - **Go 测试耦合外部 TS 夹具**：`synth/pkg/cross_language_test.go` 与 `cross_language_suites_test.go` 直接向上读取 `sdk/typescript/tests/shared/cross-language-spec.json`。
3. **内部架构多套并存与模块形态债务**：
   - **编排引擎三套并存**：`synth/internal/orchestration/`、`synth/internal/agent/dag/`、`synth/internal/agent/workflow/` 功能高度重叠。
   - **WASM 双轨并存**：仓库根目录有独立模块 `wasm/`（14 文件），主模块内又有 `synth/wasm/`（10 文件），边界与演进路径需收口。
   - **重复内部包**：`internal/eval` vs `internal/agent/eval`、`internal/marketplace` vs `internal/agent/marketplace`、`internal/agent/realtime` vs `internal/agent/live`。
   - **模块路径与 Workspace 冗余**：`go.mod` 在仓库根而业务源码在 `synth/`，导致外部 import 必须写冗余的 `github.com/Mirelth/Mirelth-Synth/v8/synth/pkg`；`go.work` 挂载 5 个子模块（`.`、`./pgvector`、`./synth/operator`、`./gateway`、`./wasm`）。
   - **公共 API 面仍偏重**：`synth/pkg/api_surface.golden` 仍有 1,052 行导出项，umbrella `synth/pkg` 传递依赖达 484 包。
   - **文档体系过载**：`docs/`（108 文件）+ `synth/docs/`（147 文件）共 255+ 篇文档，且存在目录重名（`api/` vs `api-reference/`、`guide/` vs `guides/`）。

---

## 二、与主流框架的深度功能级对标（2026 全景）

### 2.1 Go 原生阵营 12 维度深度对标

将 Synth v8.0 与 Go 生态四大主要竞品（**CloudWeGo Eino [Graph + ADK + eino-ext]**、**Google ADK-Go**、**Firebase Genkit Go**、**LangChainGo**）进行 12 维度实况对标：

| # | 对比维度 | Synth v8.0 | CloudWeGo Eino (Graph + ADK) | Google ADK-Go | Firebase Genkit Go | LangChainGo |
|---|---|---|---|---|---|---|
| 1 | **核心抽象模型** | ReAct 微内核 + 多模式编排 + `Pool` 调度器 | 底层 `Graph/Chain` + 上层 `ADK`（`ChatModelAgent` / Supervisor / Deep Agent） | `Agent` + `Runner` + `Session` + Graph Workflow | `Flows`（强类型函数）+ `Tools` + `Prompts` | `Chains` + `AgentExecutors`（Python 移植） |
| 2 | **Go 泛型与 Struct DX** | **偏弱**：Functional Options + `SchemaFromStruct`，缺端到端泛型 Tool/Output API | **极强**：编译期泛型节点/边类型校验、`Graph[I, O]` | **中**：Struct 配置 + Code-first Runner | **极强**：Go Struct 自动反射生成 Tool Schema 与强类型 Flow | **弱**：interface/map 为主，少用 Go 泛型 |
| 3 | **流式处理范式** | **现代**：Go 1.23+ `iter.Seq2` (`EventsSeq`) + 统一 `ToolStreamProvider` | **极强**：四态流抽象（Invoke / Stream / Collect / Transform）+ 流拼接/分叉 | 原生事件流 + Runner 异步事件循环 | 流式 Flow + 回调流 | Callback 流式接口 |
| 4 | **有环状态图与编排** | **碎片化**：`orchestration/`、`dag/`、`workflow/` 三套并存，缺统一泛型有环图 | **极强**：支持环、条件分支、并发扇出与 Mermaid 可视化 | **强**：图式工作流引擎 + Sub-agent 路由 | **弱**：无底层图引擎，靠 Flow 代码组合 | **弱**：仅线性/简单 Chain |
| 5 | **Checkpoint 与 HITL** | **有底座缺闭环**：SQLite/etcd/Redis Checkpoint + `WithHITL`，缺节点级 Interrupt→AG-UI→Resume 闭环 | **强**：原生节点/Tool/ADK 级 `Interrupt & Resume` + Checkpoint | **强**：内置 Tool Confirmation 抢占与人工审批恢复 | **弱**：需业务侧自建状态存储 | **弱**：需自行实现 |
| 6 | **多 Agent 协作模式** | **丰富**：`Pool` 并发调度、Pipeline、Handoff、DAG、GroupChat、Debate、MapReduce | `AgentAsTool`、Sequential/Parallel/Loop、Supervisor | 层级 Sub-agent 移交与共享 Session 上下文 | 通过多 Flow 互调实现 | 基础 Router/Sequential |
| 7 | **记忆与上下文压缩** | **强**：纯 Go SQLite + FTS5 + HNSW + RRF 混合 RAG + 上下文裁剪 | 靠 `eino-ext` Retriever/Indexer 组件扩展 | Session 状态管理与共享上下文 | 靠插件对接向量库 | 传统 Memory 接口（活跃度低） |
| 8 | **多模态与实时交互** | 提供多模态 Provider 与 `live/` 包，但非主推卖点 | 支持多模态消息结构 | **极强**：原生针对 Gemini 音视频实时流优化 | 支持多模态 Generate | 基础图文支持 |
| 9 | **安全边界与代码沙箱** | **绝对领先**：INV-0、A1–A8、Ed25519 签名 + `wazero` WASM、fail-closed 路径禁锢 | 无内置 WASM 沙箱，依赖外部执行环境 | 依赖云/宿主权限模型 | 无内置代码沙箱 | 无内置沙箱 |
| 10 | **开放协议生态** | **极强**：MCP + 双面 A2A（gRPC/HTTP）+ 标准 AG-UI SSE | MCP 扩展（`eino-ext`）+ 自研内部生态 | 原生 A2A + Google 生态 | MCP 插件化支持 | 社区零散扩展 |
| 11 | **本地 Dev UI 与评测** | **割裂**：`studio/web` 需 Node/Vite 且有外链 CDN；内部 `eval/` 体系完备但未产品化 | 提供图可视化（Mermaid）与组件观测中间件 | 内置开发者 Web UI + Tracing/Eval | **极强**：一键本地 Developer UI（Trace/Prompt/Flow 交互调试） | 无内置 Dev UI |
| 12 | **部署形态与生态热度** | **单二进制 `CGO=0` 极强**；社区采用度为 0 | Go 微服务标准选型，字节系背书，社区热度最高 | Google 官方力推，多语言协同 | Google/Firebase 官方维护，DX 口碑极佳 | 社区基本停滞，新项目普遍避开 |

### 2.2 跨语言行业标杆拆解（吸收范式，不盲目复制）

除了 Go 阵营，2026 年跨语言头部框架定义了新的工程范式，Synth 应精准吸收其中适合 Go 运行时的部分：

| 标杆框架 | 核心杀手锏 | Synth 应吸收的工程范式 | Synth 应拒绝的路线 |
|---|---|---|---|
| **LangGraph** (Python/TS) | Durable Execution、节点级 Time-Travel（时间旅行分叉/回放）、跨线程 Long-term Store | 补齐有环 `StateGraph[S]` + Checkpoint 分叉回放（Time-Travel）+ Interrupt/Resume 标准化 | 不复制其沉重的 Python DSL 与外置 Postgres 强绑定 |
| **Claude Agent SDK** (Python/TS) | 受控 OS 工具（Read/Edit/Grep/Bash）、**隔离 Subagent 上下文窗口**、**自动 Context Compaction**、Skills/Hooks | 强化内置文件系统/检索工具精准度；补齐 **Context Compaction（超长上下文自动摘要压缩）** 与 **Subagent 独立上下文窗口** | 不绑定单一模型厂商（保持厂商中立） |
| **OpenAI Agents SDK** (Python/TS) | 极简 Handoffs 原语、**与主循环并行执行的 Guardrails**、Voice/Realtime | 参考其极简 Handoff DX 与异步并行 Guardrail 降延迟思路 | 不绑定 OpenAI Responses/生态 |
| **PydanticAI** (Python) | 强类型 `RunContext[Deps]` 依赖注入、Struct 输出校验失败自动带错重试、原生 Logfire Trace | 在 Go 中落地 `RunContext[Deps]` 依赖注入与 `RunTyped[T]` 泛型结构化输出自动纠错重试 | 不依赖动态运行时魔法，保持 Go 编译期类型清晰 |
| **Mastra** (TypeScript) | 全栈一体化工作流与本地 Playground | 参考其本地 Playground 的单命令体验 | 不维护 TS 全栈分支 |

### 2.3 差距优先级决策矩阵

基于单人维护现实与 Synth 护城河，明确划分追赶优先级：

- **P0（必须追平，直接决定 Go 开发者第一眼留存）**：
  1. **现代 Go 泛型 DX**：补齐 `NewTypedTool[In, Out]`、`RunTyped[T]`、`RunContext[Deps]`，消除手写 JSON Schema 与 `map[string]any` 样板代码。
  2. **有环状态图 + 持久化 HITL Interrupt/Resume 闭环**：收敛 `orchestration/dag/workflow` 碎片，打造统一 `StateGraph[S]`，打通"节点中断 → SQLite Checkpoint 落盘 → AG-UI 审批事件 → Resume 续跑"。
  3. **长程任务原语**：落地自动 Context Compaction（上下文压缩）与隔离上下文窗口的 Subagent 调用原语。
- **P1（放大护城河，建立不可替代心智）**：
  1. **零 Node 零 CDN 单二进制 `synth studio`**：用 Go `embed.FS` 提供开箱即用本地 Trace/Checkpoint/WASM 验签可视化调试台。
  2. **垂直场景单二进制标杆**：围绕内网 DevSecOps/安全巡检/基础设施运维补齐 2 个可一键运行的参考应用。
  3. **公开可复现横向 Benchmark**：对比 Eino / ADK-Go / Genkit Go 的冷启动、内存、并发吞吐与二进制体积。
- **P2（战略放弃，坚决不内卷）**：
  - 不做 Python 科研/Notebook 抽象；不做大厂云生态绑定；不维护百个泛化 SaaS 连接器；**不再维护任何非 Go SDK 或 IDE 插件**。

---

## 三、彻底的"纯 Go 语言转型"全栈改造方案

### 3.1 三层纯 Go 化定义（L1 → L2 → L3）

真正的"纯 Go 化"不能只删 `sdk/typescript`，必须按 **L1（去多语言外壳）→ L2（去非 Go 构建/运行/运维工具链）→ L3（Go 架构与依赖纯化）** 三层彻底推进，最终达成：**开发者与 CI 环境只需安装 Go 工具链（`go 1.26+`），即可完成全部开发、测试、静态检查、文档校验、容器打包与本地 UI 调试。**

### 3.2 全仓非 Go 与架构债务清查总表

| 层级 | 路径 / 组件（实测） | 当前问题 | 纯 Go 化改造动作 | 替代 / 收敛方案 |
|---|---|---|---|---|
| **L1** | `sdk/typescript/` (430)、`sdk/python/` (7)、`sdk/rust/` (8) | 占用大量维护精力与 CI 配额 | **打归档 tag 后移除** | 跨语言消费统一走标准 **A2A / MCP / AG-UI** 网络协议 |
| **L1** | `extensions/vscode/` (20)、`extensions/browser-extension/` (25) | 与框架主线割裂，单独发版流水线 | **移除** | 聚焦核心运行时与 `synth` CLI |
| **L1** | `synth/demo/ts-basic.ts`、`run-ts.sh`、`synth/docker-compose.yml` (`ts-demo`) | 残留 TS 演示入口 | **移除** | 仅保留纯 Go Demo 与 `secops-audit` |
| **L1** | `synth/pkg/cross_language_test.go` & `cross_language_suites_test.go` | Go 测试硬编码读取 `../sdk/typescript/tests/shared/cross-language-spec.json` | **解耦并重命名** | 将黄金契约内化为 `synth/pkg/testdata/contract-spec.json`，改名 `contract_spec_test.go` |
| **L2** | `synth/Dockerfile` | Stage 2 用 `node:20-alpine`，**最终运行镜像竟也是 `node:20-alpine`** | **重写为纯 Go 静态镜像** | `golang:1.26-alpine` 编译 `CGO_ENABLED=0` → `gcr.io/distroless/static-debian12:nonroot` 或 `scratch`（镜像体积 <20MB，零 Node） |
| **L2** | `synth/studio/web/` (41 文件) + `synth/internal/studio/handler.go:266` | 依赖 Vite/Node 构建，且 `handler.go` 外链 `cdn.jsdelivr.net` 破坏离线运行 | **删除 `studio/web/`，纯 Go 重写** | Go `embed.FS` + `html/template` + 零构建原生 HTML/CSS/轻量 Vanilla JS（SVG 图表内联，零 CDN） |
| **L2** | `.github/workflows/*.yml` + `.cnb.yml` | 含 `ts-test`、`python-sdk`、`rust-sdk`、`dual-line-recall`、`cross-language-check`、`npm-publish`、`vscode-release.yml` 及 `node:24` 阶段 | **全面瘦身** | 全部 CI / CNB 仅保留 Go 矩阵（Linux/macOS/Windows）、`-race`、覆盖率门、安全扫描与纯 Go 发布 |
| **L2** | `synth/Makefile` + `scripts/*.mjs` (11) + `scripts/*.py` (13) + `synth/scripts/fix_*.ps1` | 门禁依赖 Node.js 与 Python，存在大量一次性修复脚本 | **清理 + Go 工具替代** | 删除 `dual-line-*` / `cross-language-*` / 一次性脚本；死链与版本检查重写为 `synth/cmd/synth-check` 纯 Go 工具 |
| **L2** | `synth/docs/mkdocs.yml` + `docs/` (108) + `synth/docs/` (147) | MkDocs 依赖 Python；255+ 文档且目录重名（`api/` vs `api-reference/`、`guide/` vs `guides/`） | **移除 MkDocs 并收敛文档** | 归档双 SDK 文档，合并重名目录，用纯 Go 工具校验所有 Markdown 链接与版本锚点 |
| **L3** | `synth/internal/tools/builtin/code_execution.go` | 默认禁用（`SYNTH_ALLOW_CODE_EXECUTION=true`），但仍内置宿主执行 Python/JS/Go 代码路径 | **明确边界或下线** | 生产/推荐路径统一收敛到 **WASM 沙箱**；若保留仅作受限调试工具，文档明确禁止用于不可信输入 |
| **L3** | `wasm/` (14 文件) vs `synth/wasm/` (10 文件) | 根模块与主模块存在两套 WASM 包装 | **收口统一** | 评估将纯运行时下沉至单处，减少双份维护与签名逻辑同步成本；WASM 插件脚手架默认推荐 TinyGo 纯 Go |
| **L3** | `internal/orchestration/` vs `internal/agent/dag/` vs `internal/agent/workflow/` + 重复包 | 三套编排引擎并存；`eval`/`marketplace`/`realtime vs live` 重复 | **架构收敛** | 将核心抽象统一至声明式 `StateGraph[S]` + `Pool`，逐步标记冗余内部包为废弃并合并 |
| **L3** | `go.work` (5 模块) + `synth/pkg/` (484 传递依赖) | 根 `go.mod` 与 `synth/` 分离导致导入路径冗余；umbrella 包过重 | **渐进瘦身** | `/v8` 内保持路径兼容；Quickstart/模板全面切换至 `synth/pkg/core`（285 依赖）与 `synth/pkg/llm`（209 依赖） |

### 3.3 六个原子改造批次（Batch 1–6）

> **执行纪律**：每个批次独立验证、独立提交（符合 `AGENTS.md` §6），禁止跨批次混改。

#### Batch 1：解耦 Go 测试对 `sdk/typescript` 的文件依赖
- **动作**：
  1. 提取 `sdk/typescript/tests/shared/cross-language-spec.json` 中的错误码、事件帧与 Schema 契约夹具至 `synth/pkg/testdata/contract-spec.json`。
  2. 改造 `synth/pkg/cross_language_test.go` 与 `cross_language_suites_test.go` 读取本地 `testdata/contract-spec.json`，重命名为 `contract_spec_test.go` 与 `contract_spec_suites_test.go`。
  3. 排查 `synth/pkg/deprecation_residual_test.go`、`version_gate_test.go` 对 `../sdk/` 的引用并解除。
- **验证门**：
  ```powershell
  cd synth; $env:CGO_ENABLED="0"; go test -v -run "TestContract|TestVersion|TestDeprecation" ./pkg/...
  ```

#### Batch 2：下线非 Go SDK、IDE/浏览器扩展与 TS Demo
- **动作**：
  1. 打归档 tag（`archive/polyglot-v8.0.0`）保留历史追溯，随后删除 `sdk/typescript/`、`sdk/python/`、`sdk/rust/`、`extensions/vscode/`、`extensions/browser-extension/`、`synth/demo/ts-basic.ts`、`synth/demo/run-ts.sh`。
  2. 更新 `synth/docker-compose.yml`，移除 `ts-demo` 服务。
- **验证门**：
  ```powershell
  cd synth; $env:CGO_ENABLED="0"; go build ./...; go vet ./...; go test -count=1 ./...
  ```

#### Batch 3：容器、CI/CD 与 Makefile 全面去 Node / Python / Rust 化
- **动作**：
  1. 重写 `synth/Dockerfile`：移除 `node:20-alpine` Stage 2 与运行时，改为 `golang:1.26.10-alpine` 编译 `CGO_ENABLED=0` 静态二进制 → `gcr.io/distroless/static-debian12:nonroot`（或 `scratch`）。
  2. 清理 `.github/workflows/ci.yml`（移除 `ts-test`、`python-sdk`、`rust-sdk`、`dual-line-recall`、`cross-language-check`、`docs-build` 等 Job 及非 Go 路径过滤器）、`nightly.yml`（移除 `ts-llm-benchmark`、`dual-bench`）、`release.yml`（移除 `npm-publish`）、删除 `vscode-release.yml`。
  3. 重写 `.cnb.yml`（移除 2 个 `node:24` 阶段）与 `synth/Makefile`（移除 `dual-line-recall` 与 TS 检查目标）。
- **验证门**：
  ```powershell
  cd synth; $env:CGO_ENABLED="0"; go build ./...; go test -count=1 ./...
  # 若本机有 Docker：docker build -f synth/Dockerfile -t synth:pure-go .
  ```

#### Batch 4：将 `synth studio` 改造为零 Node、零 CDN 的纯 Go 内嵌 UI
- **动作**：
  1. 移除 `synth/studio/web/`（41 个 Vite/React/TS 文件）。
  2. 清理 `synth/internal/studio/handler.go` 第 266 行外链 `cdn.jsdelivr.net`，改用 Go `embed.FS` + `html/template` + 原生语义化 HTML/CSS/轻量 Vanilla JS（内联 SVG 图表）实现完全离线可用的单二进制调试面板。
- **验证门**：
  ```powershell
  cd synth; $env:CGO_ENABLED="0"; go build ./cmd/studio/...; go test ./internal/studio/... ./cmd/studio/...
  ```

#### Batch 5：运维脚本 Go 工具化与文档体系收敛
- **动作**：
  1. 删除 `scripts/*.mjs`（11 个）、不必要的 `scripts/*.py`（13 个）、`synth/scripts/fix_*.ps1` 以及 `synth/docs/mkdocs.yml`。
  2. 新增纯 Go 校验工具 `synth/cmd/synth-check`（或 `scripts/` 下纯 Go 工具），承接 Markdown 相对死链校验与 `const Version` / `VERSION` / 文档锚点一致性检查，接入 `ci.yml` 与 `.cnb.yml`。
  3. 同步更新 `README.md`、`README.zh-CN.md`、`AGENTS.md`、`docs/文档权威索引.md`，归档双 SDK 文档，合并 `synth/docs/` 重名目录（`api/` vs `api-reference/`、`guide/` vs `guides/`）。
- **验证门**：
  ```powershell
  cd synth; $env:CGO_ENABLED="0"; go run ./cmd/synth-check; go test ./...
  ```

#### Batch 6：L3 内部架构收口（编排统一、重复包清理、WASM 收敛）
- **动作**：
  1. 明确 `wasm/` 与 `synth/wasm/` 分工并消除重复逻辑；WASM 插件脚手架（`synth wasm init`）确立 TinyGo 纯 Go 为默认首选。
  2. 将 `internal/eval` 与 `internal/agent/eval`、`internal/marketplace` 与 `internal/agent/marketplace`、`internal/agent/realtime` 与 `internal/agent/live` 收敛合并。
  3. 在不破坏 `synth/pkg` v8 兼容性的前提下，内部编排统一向 `StateGraph[S]` 收敛，逐步清理 `orchestration/dag/workflow` 重复实现。
- **验证门**：
  ```powershell
  cd synth; $env:CGO_ENABLED="0"; go test -race -count=1 ./... # (Linux/macOS); Windows 下 go test -count=1 ./...
  ```

---

## 四、下一步 16 周追赶与采用破零路线图

### Phase 1（第 1–4 周）：L1+L2 纯 Go 化落地 + 现代 Go 泛型 DX 追平
- **核心任务**：
  1. 完成纯 Go 化 **Batch 1–5**，全仓实现 100% Go 工具链自洽。
  2. 在 `synth/pkg/core` 与 `synth/pkg` 新增 Go 泛型一等公民 API（向后兼容 `/v8`）：
     - `NewTypedTool[In, Out any](name, desc string, fn func(context.Context, In) (Out, error)) Tool`：基于 struct tag 自动生成 JSON Schema、反序列化校验入参并输出强类型结果。
     - `RunTyped[T any](ctx context.Context, agent Agent, input Message) (T, error)`：基于 `SchemaFromStruct` 实现结构化输出自动解码与校验失败重试。
     - `RunContext[Deps any]`：强类型依赖注入上下文，提升单元测试与业务解耦体验。
  3. 重构 `synth init --template quickstart` 与 `README.md` 首屏示例，默认导入轻量 `synth/pkg/core`（285 传递依赖），而非全量 `synth/pkg`（484 传递依赖）。
- **验收标准（DoD）**：
  - 仓库零 `package.json` / `pyproject.toml` / `Cargo.toml` / `.mjs`；`synth/Dockerfile` 产出纯静态零 Node 镜像。
  - `NewTypedTool`、`RunTyped`、`RunContext` 具备完整单元测试与可运行示例。

### Phase 2（第 5–10 周）：核心能力补齐 + L3 架构纯化
- **核心任务**：
  1. **有环状态图 `StateGraph[S]` + 持久化 HITL Interrupt/Resume + Time-Travel**：
     - 统一编排引擎（执行 **Batch 6**），支持条件边、循环边与并发节点。
     - 打通"节点/高危工具触发 `Interrupt` → SQLite Checkpoint 持久化 → `NewAGUIHandler` 下发审批事件帧 → `Resume(ctx, checkpointID, decision)` 恢复 → 支持从历史 Checkpoint 分叉回放（Time-Travel）"的完整闭环。
  2. **长程 Agent 原语**：补齐自动 **Context Compaction**（上下文超阈压缩）与 **Subagent 隔离上下文窗口**（子代理独立消费/摘要回传，避免污染主 Agent 上下文）。
  3. **升级纯 Go `synth studio` / `synth dev`**：利用 Batch 4 的离线单二进制 UI，聚焦展示 ReAct Turn 时间线、Tool 入参/耗时、WASM Ed25519 验签状态、Token/成本与 Checkpoint 回放。
  4. **沉淀垂直标杆单二进制应用（2 个）**：在 `secops-audit` 之外，新增面向内网/DevSecOps 的零依赖参考应用（如 `k8s-triage` 只读集群故障巡检、`pr-gate` 代码安全与合规门禁）。
- **验收标准（DoD）**：
  - 端到端集成测试验证：Agent 运行至高危工具中断 → 进程强杀重启 → 从 SQLite Checkpoint 恢复审批并完成任务。
  - `synth studio` 在无 Node、无外网环境下单命令启动并可实时观测 `secops-audit` Trace。

### Phase 3（第 11–16 周）：公开横向基准与外部采用破零
- **核心任务**：
  1. **发布可复现横向 Benchmark 套件（`synth/bench/competitors/`）**：
     - 同一 MockLLM/本地 Ollama 条件下，与 **Eino**、**ADK-Go**、**Genkit Go** 公开对比：静态二进制体积、冷启动耗时、100 并发会话 RSS 内存、ReAct 调度开销、WASM 沙箱实例化延迟。
  2. **精准心智占领与技术传播**：
     - 围绕 **"Zero-CGO Single-Binary AI Agent Runtime with Signed WASM Sandbox"** 在 Go 社区与安全/云原生圈层发布实测文章与 `secops-audit` 演示。
  3. **推动 `ADOPTERS.md` 破零**：
     - 针对内网安全巡检、嵌入式网关、CLI 自动化等精准用户提供开箱模板与快速 issue 响应，积累首批外部真实案例。
- **验收标准（DoD）**：
  - 第三方可通过一条 `go test -bench=.` 命令复现全部横向性能数据。
  - `ADOPTERS.md` 从 0 突破至 **3–5 个**真实外部使用案例登记。

---

## 五、执行纪律与版本护栏

1. **冻结 `/v8` 主版本**：v8.0.0 已完成公共面瘦身，后续纯 Go 化、泛型 DX、有环状态图与单二进制 Studio 均以 `v8.1` / `v8.2` 向后兼容交付，**在获得真实外部采用者反馈前不发起 `/v9` 破坏性重写**。
2. **安全不变式零退化**：任何改造不得削弱 `AGENTS.md` §2.3 的 `INV-0` 约束与 `A1–A8` 确定性断言；`wazero` 依赖仍严格限制在指定沙箱包内。
3. **TDD 与原子提交**：严格遵守 `AGENTS.md` §3 与 §6（Red → Green → Refactor；每个 Batch/Task 独立验证、独立提交）。
4. **保持诚实披露传统**：继续坚持"未过预设实验门禁的能力不强行包装进 `pkg/` 卖点"的工程文化。

---

## 六、实施进度追踪（2026-12-14 更新）

| 阶段 / 批次 | 状态 | 关键交付与实证 |
|---|---|---|
| **Batch 1–5（L1+L2 纯 Go 化）** | ✅ 已完成 | 归档 tag `archive/polyglot-v8.0.0`；移除非 Go SDK/扩展/TS Demo/MkDocs/Node 容器；`synth/internal/studio` 零 CDN 离线化；`synth/cmd/synth-check` 纯 Go 校验器接入 CI |
| **Batch 6（L3 架构收口）** | ✅ 已完成 | 重复包收敛至 canonical 包；`wasm/` 与 `synth/wasm/` 边界统一；Workflow / DAG / Pipeline 全部收敛到 `StateGraph` 单一内核并刷新 API 契约基线 |
| **Phase 1（现代 Go 泛型 DX）** | ✅ 已完成 | `NewTypedTool`、`RunTyped`、`RunContext` 导出至 `synth/pkg/core` 与 `synth/pkg`；Quickstart 切换至轻量 `synth/pkg/core` |
| **Phase 2（核心能力与标杆应用）** | ✅ 已完成 | `StateGraph[S]` + SQLite Checkpoint + HITL Interrupt/Resume + `Fork` Time-Travel；自动 `ContextCompaction` + 隔离 Subagent；`synth studio` 运行时面板；`k8s-triage` 与 `pr-gate` 标杆应用 |
| **Phase 3.1（可复现横向 Benchmark）** | ✅ 已完成 | 独立子模块 `synth/bench/competitors/runners/` 接入 Eino (`v0.9.23`)、ADK-Go (`v1.11.0`)、Genkit Go (`v1.14.0`) 并完成同机 4 臂实测与静态二进制体积对比（见 [`benchmark-report-v8.md`](../benchmark-report-v8.md)） |
| **Phase 3.2（技术传播材料）** | ✅ 已完成 | 发布 [`zero-cgo-single-binary-agent-runtime.md`](../articles/zero-cgo-single-binary-agent-runtime.md) 与 [`ADOPTERS.md`](../../ADOPTERS.md) 参考应用引导 |
| **Phase 3.3（外部采用破零）** | 🟡 待社区推进 | 工程侧材料已齐备；`ADOPTERS.md` 当前仍为 0 家外部采用者，后续随社区发布与 issue 响应持续推进 |
