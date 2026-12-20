# Synth

**生产级纯 Go AI Agent 运行时 — 单二进制、零 CGO、签名 WASM 沙箱、原生 A2A 与 AG-UI**

[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.26+-00ADD8.svg)](https://golang.org)
[![Zero CGO](https://img.shields.io/badge/CGO-0%20(%E7%BA%AF%20Go)-2ea44f.svg)](AGENTS.md)
[![Version](https://img.shields.io/badge/version-9.0.1-2ea44f.svg)](synth/docs/CHANGELOG-v9.0.md)
<a href="https://github.com/Mirelth/Mirelth-Synth/releases"><img src="https://img.shields.io/github/v/release/Mirelth/Mirelth-Synth?style=flat-square" alt="最新发布"></a>
<a href="https://github.com/Mirelth/Mirelth-Synth/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/Mirelth/Mirelth-Synth/ci.yml?branch=main&label=CI" alt="CI"></a>

[English (README.md)](README.md) · [在线文档](https://mirelth.github.io/Mirelth-Synth/) · [v9.0 发布说明](synth/docs/CHANGELOG-v9.0.md) · [变更日志 (v9.0.1)](docs/CHANGELOG.md) · [基准实测报告](docs/benchmark-report-v8.md) · [五分钟快速入门](synth/docs/getting-started/五分钟入门.md) · [架构设计](docs/架构图.md)

<p align="center">
  <img src="synth/docs/synth-architecture.svg" alt="Synth Architecture" width="90%">
  <br>
  <sub>交互式架构图（缩放 / 主题切换 / 引导视图）：
  <a href="synth/docs/synth-architecture-v7.3.html">synth-architecture-v7.3.html</a></sub>
</p>

---

## 一分钟跑通第一个 Agent（无需 API Key）

```bash
# 从 GOPROXY 直接安装 CLI — 无需克隆仓库、无需本地 replace
go install github.com/Mirelth/Mirelth-Synth/v9/synth/cmd/synth@latest

# 创建并运行第一个 Agent（未设 API Key 时自动进入 Demo 模式，零 Token 跑通真实 ReAct 循环）
synth init my-agent --template quickstart
cd my-agent && go mod tidy && go run .
```

也可以在源码检出中一行体验 **v8.1 单二进制内网安全巡检标杆应用**（只读目录禁锢 + Ed25519 签名 `wazero` WASM 沙箱 + AG-UI SSE，无需任何密钥）：

```bash
cd synth
CGO_ENABLED=0 go run ./ecosystem/examples/secops-audit --dir ./ecosystem/examples/secops-audit
```

---

## 什么时候该选 Synth（以及什么时候不必选）

Synth 面向**嵌入式、企业内网、高并发与强安全边界**的 Go 生产落地，而不是去追逐 Python 笔记本生态里的每一种概念封装。

| 对比维度 | Synth v9.0 | 常见 Python 框架 |
|---|---|---|
| **交付与部署** | 单个 `CGO_ENABLED=0` 静态二进制 + 嵌入式 SQLite（无需 Python / Docker / 外部数据库） | Python 运行时、依赖冲突、Docker + Redis + Postgres |
| **安全边界（INV-0）** | 宿主零编译、零加载不可信代码；插件须过 Ed25519 公钥钉扎验签并在 `wazero` WASM 沙箱隔离执行；跨平台目录/符号链接禁锢 | 默认依赖 `exec()` / 子进程，隔离需自行补齐 |
| **流式与前端对接** | Go 1.23+ 原生 `iter.Seq2` 全事件流（`EventsSeq`）+ 内置标准 **AG-UI** SSE 处理器（`synth.NewAGUIHandler`） | 手写 SSE 胶水层或绑定特定前端框架 |
| **跨进程 A2A 互联** | 双协议面 A2A（gRPC + HTTP JSON-RPC/SSE），支持原子文件持久化与进程重启断点恢复 | 仅内存态或需自建任务持久化 |
| **工程纪律** | 预注册 A/B 验收门；未过门或负向显著能力公开披露，并在 v8.0 直接从 `pkg/` 切除 | 营销式功能勾选表 |

- **推荐选 Synth**：需要离线/内网单文件交付（如 DevSecOps 巡检、运维排障）、高并发后端 Agent 服务、严格沙箱/护栏合规、或需要以 A2A / MCP / AG-UI 协议与其它语言生态互通的场景。
- **推荐选 Python（LangGraph / CrewAI / ADK）**：团队本身深度绑定 Python 数据科学/机器学习栈，且强依赖 Python 专属工具生态的场景。

---

## v9.0 核心能力

- **类型安全 Go DX 与 `synth/pkg/core`**：按需引入轻量核心子包 `synth/pkg/core`（零 `grpc`/`wazero`/`pgx`/`yaml`），提供泛型 `NewTypedTool`、`RunTyped[T]` 结构化输出、`RunContext` 上下文注入，以及 Go 1.23+ 原生 `iter.Seq2` 全事件流（`EventsSeq`）。
- **持久化 `StateGraph[S]`、`GraphAgent` 与 `Runner`**：类型安全的状态图编排 `StateGraph[S]`（支持环路与 HITL 人工审批断点）、一等公民 `GraphAgent`，以及基于 `SQLiteSessionHistoryStore`（`modernc.org/sqlite`）与每轮检查点的会话级 `Runner`。
- **模块化 `skills` 与 `eval` 子包**：纯标准库 `SKILL.md` 加载器与受控技能自进化流水线（`synth/pkg/skills`），以及零重依赖用户态评测与回归门子包（`synth/pkg/eval`）。
- **原生开放协议（MCP HTTP + A2A + AG-UI）**：纯标准库 **MCP** 2025/2026 Streamable HTTP 传输（含 SSE 与 OAuth 2.1 `TokenProvider` 自动刷新重试，`NewMCPHTTPTransport`）、支持 `ResumePendingTasks()` 的 **A2A** 双协议面，以及并发多轮 **AG-UI** SSE 适配器（`NewAGUIHandler`）。
- **纯标准库云原厂与 10+ LLM Provider**：内置纯标准库 **AWS Bedrock**（SigV4 签名 + 二进制 EventStream）与 **Google Vertex AI**（`NewBedrockProvider` / `NewVertexProvider`），并覆盖 OpenAI（Chat + Responses API）、Anthropic（Prompt Caching + Extended Thinking）、Gemini、Ollama、Azure、DeepSeek、通义千问、智谱 GLM、Mistral、Cohere。
- **纵深安全、签名 WASM 与零 Node `synth studio` DevUI**：跨平台路径/符号链接禁锢、循环内护栏、Ed25519 验签门控的 `wazero` WASM 沙箱（`INV-0`），以及纯 Go `embed.FS` 零 Node 离线 `synth studio` DevUI（Playground、StateGraph & HITL、WASM Security & Ed25519、Eval Regression 四大面板）。
- **同机实测低开销性能**：进程内 `Pool` 冷启动 **543 µs**、每轮 ReAct 调度开销 **21 µs**、并发吞吐 **12,650.22 sessions/s**（100 并发 × 4 轮）、WASM 沙箱实例化+调用 **21 µs**（详见 [基准实测报告](docs/benchmark-report-v8.md)）。

---

## 代码示例（v9.0 公共 API）

推荐直接按需导入轻量核心子包 `synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core"`（273 个传递依赖，零 `grpc` / `wazero` / `pgx` / `yaml`），或按场景选用聚焦公共子包：
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/llm` — 零第三方重依赖（纯标准库 + 多厂商 LLM 能力）
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core` — 273 个传递依赖，不含 `grpc` / `wazero` / `pgx` / `yaml`（含 `StateGraph[S]`、`GraphAgent[S]`、`Runner`、`EventsSeq`、`AG-UI`）
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/wasm` — `wazero` 沙箱与 Ed25519 验签
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/a2a` — A2A HTTP JSON-RPC 与持久化任务存储
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/studio` — 可嵌入零 Node 离线 DevUI
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg` — 极简兼容核心门面（143 个导出符号，269 个传递依赖）

### 1. 最简 Agent

```go
provider, err := synth.NewOpenAIProvider(synth.Config{
    APIKey: os.Getenv("SYNTH_LLM_API_KEY"),
    Model:  "gpt-4o-mini",
})
if err != nil {
    log.Fatal(err)
}

agent, err := synth.NewAgent("HelloAgent", "你是一个简洁可靠的工程助手。", provider, synth.WithMaxTurns(10))
if err != nil {
    log.Fatal(err)
}

resp, err := agent.Run(ctx, synth.UserMessage("你好！"))
if err != nil {
    log.Fatal(err)
}
fmt.Println(resp.Content)
```

### 2. Go 1.23+ `iter.Seq2` 全事件流与标准 AG-UI SSE 接口

```go
// 用原生 range-over-func 消费 token、工具调用与工具结果（提前 break 自动取消下游上下文）
for ev, err := range agent.EventsSeq(ctx, synth.UserMessage("检查当前目录的安全基线风险")) {
    if err != nil {
        log.Fatal(err)
    }
    if ev.Type == synth.StreamEventToolCall {
        fmt.Printf("[tool] %s\n", ev.Content)
    }
    if ev.Type == synth.StreamEventToken {
        fmt.Print(ev.Content)
    }
}

// 一行暴露支持并发多轮、CORS 与状态快照的标准 AG-UI SSE HTTP 端点（直接对接 CopilotKit 等前端）
http.Handle("/agui", synth.NewAGUIHandler(agent, synth.WithAGUICORS("https://app.example.com")))
log.Fatal(http.ListenAndServe(":8090", nil))
```

### 3. 内置工具 + 内存存储（`synth/pkg/core`）

```go
registry, err := synth.DefaultToolkit(synth.ToolkitConfig{RootDir: ".", EnableFS: true, EnableShell: true})
if err != nil {
    log.Fatal(err)
}
mem := synth.NewInMemoryStore()

agent, err := synth.NewAgent("CodingAssistant", "", provider,
    synth.WithMaxTurns(20),
    synth.WithToolkit(registry),
    synth.WithMemory(mem),
)
if err != nil {
    log.Fatal(err)
}
_ = agent
```

### 4. A2A 跨进程互联与持久化断点恢复（`synth/pkg/a2a`）

```go
import a2a "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/a2a"

// 服务端：原子落盘 + 进程重启后自动恢复未终结任务
store, err := a2a.NewFileTaskStore("./a2a-tasks")
if err != nil {
    log.Fatal(err)
}
srv := a2a.NewOpenInteropServer(card, cfg).WithExecutor(myExecutor).WithTaskStore(store)
resumed := srv.ResumePendingTasks()
fmt.Printf("进程重启已恢复 %d 个未完成 A2A 任务\n", resumed)

// 客户端：向对端 Agent 委托任务
client := a2a.NewOpenInteropClient("https://peer.example.com")
task, err := client.SendTask(ctx, a2a.OpenMessage{
    Role:  "user",
    Parts: []a2a.OpenPart{{Type: "text", Text: "总结这个仓库的架构与风险"}},
})
```

### 5. Ed25519 签名 + `wazero` WASM 沙箱（INV-0，`synth/pkg/wasm`）

```bash
# CLI 一键初始化 WASM 插件骨架（TinyGo 或 Rust）、密钥生成、签名与静态检视
synth wasm init ./my-tool --lang tinygo
synth wasm keygen --out-priv ./wasm_ed25519.key --out-pub ./wasm_ed25519.pub
synth wasm sign --wasm my-tool.wasm --key ./wasm_ed25519.key --out my-tool.wasm.sig
synth wasm verify --wasm my-tool.wasm --sig @my-tool.wasm.sig --pub @./wasm_ed25519.pub
synth wasm inspect --wasm my-tool.wasm
```

```go
import synthwasm "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/wasm"

// fail-closed：注册前必须通过受信钉扎公钥的 Ed25519 签名校验
if err := synthwasm.VerifySignature(wasmBytes, sig, pinnedPubKey); err != nil {
    log.Fatalf("拒绝加载未受信 WASM 工件: %v", err)
}
sandbox := synthwasm.NewSandbox(synthwasm.DefaultSandboxConfig())
defer sandbox.Close()

adapter := synthwasm.NewWASMToolAdapter(sandbox)
if err := adapter.RegisterTool(ctx, meta, wasmBytes); err != nil {
    log.Fatal(err)
}
wasmTool, err := adapter.AsTool(meta.Name) // 直接注册进 synth.ToolRegistry 供 Agent 调用
```

---

## 我们刻意不宣传的能力

诚实是 API 表面的一部分，以下三项明确不上卖点表：

- **世界模型已迁出主仓至 `contrib/worldmodel/`**：预注册 A/B 实验跑完 112 对（A 89/112 vs B 95/112，+5.4pp，McNemar p=0.1796），未达到 +15pp 且 p<0.05 的预设门槛，翻默认已正式否决，并于 v9.0.0 迁入独立归档 `contrib/worldmodel/`（[docs/降级豁免登记-V7弧线.md](docs/降级豁免登记-V7弧线.md) E-1）。
- **`EnhancedPlanner` 已于 v8.0.0 从公共 `pkg/` 移除**：其递归分解策略在短程 ReAct 任务上实测**反向显著 −47.8pp（p=0.001）**（[docs/archive/v7.2-验收实验报告.md](docs/archive/v7.2-验收实验报告.md)）。v8.0.0 已正式切除其公共导出，并通过 `pkg/v8_cut_scope_test.go` 锁死防复辟回归门。
- **Agent 自写工具仍属研究阻塞**：安全沙箱这一半是真实可运行的——WASM 工具必须在 Ed25519 验签通过后于 `wazero` 沙箱内隔离执行、宿主零编译零加载；但“让 Agent 自主产出生产级 WASM 工具”的生成器尚未生产化。

---

## 精选标杆示例

在仓库根目录执行（均可零凭据本地运行）：

| 示例 | 展示重点 | 运行命令 |
|---|---|---|
| **[secops-audit](synth/ecosystem/examples/secops-audit/README.md)** | **v8.0 标杆单二进制内网安全巡检 CLI**（只读禁锢 + 签名 WASM 沙箱 + `EventsSeq` + `--serve-agui`） | `go run ./synth/ecosystem/examples/secops-audit --dir ./synth/ecosystem/examples/secops-audit` |
| **[wasm-tool-supply-chain](synth/ecosystem/examples/wasm-tool-supply-chain/README.md)** | Ed25519 签名、公钥钉扎、4 类攻击拒绝分支与 `wazero` 沙箱执行全链路 | `go run ./synth/ecosystem/examples/wasm-tool-supply-chain` |
| **a2a-handoff** | 跨进程 A2A 交接：服务端 + 客户端，零凭据端到端演示 | `./synth/ecosystem/examples/a2a-handoff/run.sh` |
| **code-review-agent** | 带可观测学习闭环的代码审查 Agent | `go run ./synth/ecosystem/examples/code-review-agent/` |
| **multi-agent** | `Pool` 多 Agent 有界并发调度 | `go run ./synth/ecosystem/examples/multi-agent/` |
| **chain-api** | 最简链式能力组合 API | `go run ./synth/ecosystem/examples/chain-api/` |

---

## 仓库结构与纯 Go 工具链

```text
Mirelth-Synth/
├── synth/                  # 核心 Go 框架主模块（github.com/Mirelth/Mirelth-Synth/v9）
│   ├── pkg/                # v9.0 极简兼容核心门面（143 符号 + 模块化轻量子包）
│   ├── internal/           # ReAct 微内核、A2A、记忆、工具、Pool、安全、OTel
│   ├── cmd/synth/          # CLI（init / run / migrate / a2a / doctor / profile / mcp / ...）
│   ├── cmd/studio/         # 可选可视化学习与追踪面板（:8090）
│   ├── operator/           # Kubernetes Operator（AgentDeployment CRD + HPA）
│   └── ecosystem/          # 示例（仅依赖 pkg/）、插件与模板
├── wasm/                   # 独立零 CGO wazero 沙箱模块
├── pgvector/               # 可选 PostgreSQL/pgvector 向量存储扩展模块
├── gateway/                # 独立网关模块
├── docs/                   # 文档体系（当前事实、归档与权威索引）
└── scripts/                # POSIX 与 Go 运维脚本；Python 仅保留评测清单/语料生成
```

---

## 文档导航

- **[v8.0.0 变更日志](synth/docs/CHANGELOG-v8.0.md)** · **[完整变更记录](docs/CHANGELOG.md)** · **[文档权威索引](docs/文档权威索引.md)**
- **快速上手**：[五分钟入门](synth/docs/getting-started/五分钟入门.md) · [安装指南](synth/docs/getting-started/安装指南.md) · [第一个 Agent](synth/docs/getting-started/第一个Agent.md) · [English Quickstart](synth/docs/getting-started/five-minutes.md)
- **核心概念与参考**：[框架定位](synth/docs/concepts/framework-positioning.md) · [A2A 跨生态互联](synth/docs/concepts/multi-agent-interop.md) · [安全模型](synth/docs/concepts/security-model.md) · [架构设计](docs/架构图.md) · [API 参考](docs/API参考.md) · [版本规范](synth/docs/版本规范.md)
- **迁移与透明度**：[实验性能力清单](docs/实验性能力清单.md) · [迁移到 Synth](docs/迁移到-Synth.md) · [已归档 SDK 文档](docs/archive/) · [内部模块清单](synth/internal/AGENTS.md)

---

## 版本演进

| 版本 | 主题 | 核心亮点 |
|---|---|---|
| **v8.1.0** | 类型安全 DX、GraphAgent、云原厂与纯 Go DevUI | `synth/pkg/core`（`NewTypedTool`、`RunTyped`、`RunContext`）；`StateGraph[S]`、`GraphAgent` 与 `Runner`（`SQLiteSessionHistoryStore`）；`synth/pkg/skills` 与 `synth/pkg/eval`；MCP Streamable HTTP + OAuth 2.1；纯标准库 AWS Bedrock 与 Google Vertex AI；零 Node `synth studio` DevUI；`Pool` 冷启动优化至 **543 µs**、吞吐 **12,650.22 sessions/s** |
| **v8.0.0** | 公共面瘦身与 `/v8` 大版 | SIV 升级 `/v8`；`pkg/` 瘦身（移除 13 个零采用外围导出与 `EnhancedPlanner`，转正保留 `pkg/wasm.go` 与 `pkg/otel.go`）；A2A 任务持久化与重启恢复；Go `iter.Seq2` `EventsSeq` + 标准 **AG-UI** SSE 适配器；单二进制 `secops-audit` 标杆应用；Go 最低版本放宽至 `1.26.0` |
| **v7.9.1** | 品牌更名发布 | `package synth`、CLI `synth`、`.synth.yaml` / `SYNTH_*`、CRD `synth.dev`、`@mirelth/synth`、迁移脚本与残留名门禁 |
| **v7.8.0** | 7.6–7.8 累计发布 | 英文前门、clean-room CI、API 表面冻结、A2A 跨进程演示、签名 WASM 供应链演示、`synth migrate` |

<details>
<summary>更早历史版本（v1.0 – v7.5.1）</summary>

| 版本 | 主题 | 核心亮点 |
|---|---|---|
| **v7.5.1** | 发布链路修正 | 6 平台二进制 + SHA256 校验和 + cosign 签名 + SBOM，`go install …@latest` 端到端可用 |
| v7.5 | 安全与质量战役 | Shell 白名单加固（阻断 7 条实证攻击链）、`jsonutil` 并发修复、167 个测试恢复 |
| v7.4 | 真实接线批次 | OTel OTLP 导出、Studio 接真实引擎、签名模板注册表、技能与自治真实接线 |
| v7.0–v7.3 | 评测与互操作 | 预注册 A/B 验收实验、零门槛 CLI、A2A 协议互操作 |
| v1.0–v6.0 | 核心架构奠基 | ReAct 微内核、三层记忆、Pool 调度器、多模式编排、多语言 SDK（v8.0 起归档） |

</details>

## 开源协议

Apache-2.0 © Synth Contributors
