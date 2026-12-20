# Synth

> **纯 Go AI Agent 运行时** — 单二进制、零 CGO、Ed25519 签名 WASM 沙箱、原生 A2A / MCP / AG-UI 协议互通

![Synth Architecture](synth-architecture.svg)

Synth 是一个面向生产的通用 Go Agent 开发框架，交付单二进制、零 CGO 运行时（`CGO_ENABLED=0`）。核心能力覆盖单 Agent ReAct 循环、`StateGraph[S]` 有环状态图与 HITL 审批、`Runner` SQLite 持久化会话、三层记忆检索、签名 WASM 工具沙箱与跨进程 A2A / MCP / AG-UI 协议互操作。

## v9.0 / v9.0.1 核心特性

- **ReAct 循环与有环状态图**：`ReActLoop` 引擎 + 一等公民 `StateGraph[S]` / `GraphAgent[S]` / `Runner`（支持 HITL 审批中断与 Checkpoint 时间旅行分叉回放），提供 `RunMiddleware` / `TurnMiddleware` / `ToolMiddleware` 中间件扩展层。
- **现代 Go 泛型 DX 与模块化子包**：主模块切换至 `github.com/Mirelth/Mirelth-Synth/v9`，伞包 `synth/pkg` 瘦身至 **143** 兼容符号（零 `grpc`/`wazero`/`pgx`/`etcd`/`redis`/`yaml` 传递依赖）；新项目推荐按需引入 `synth/pkg/{core,llm,a2a,wasm,skills,eval,studio,logger}`。
- **纯标准库云原厂与 10+ Provider**：内置 OpenAI、Anthropic、Gemini、AWS Bedrock（SigV4 + EventStream）、Google Vertex AI、Ollama、Qwen、GLM、DeepSeek、Mistral、Cohere 及 `ResilientProvider` 弹性包装器。
- **三层记忆与隔离 pgvector**：内置 SQLite FTS5 + HNSW 向量索引 + RAG（支持 RRF 混合检索）；PostgreSQL/pgvector 经独立子模块 `pgvector/v0.1.1` 按需引入。
- **签名 WASM 沙箱与安全边界**：遵循 INV-0 宿主零写入零加载不变式与 A1–A8 确定性断言；独立沙箱子模块 `wasm/v0.1.1` 支持 Ed25519 验签门禁与内存/Fuel 隔离。
- **原生协议与离线 DevUI**：支持 A2A（gRPC + 开放互操作）、MCP 2025/2026 Streamable HTTP（含 OAuth 2.1）、AG-UI SSE 事件流，以及零 Node 单进程 `synth studio` 离线面板（Playground / StateGraph & HITL / WASM 安全 / Eval 回归）。
- **并发与稳定性**：`v9.0.1` 修复 `internal/concurrency` 中 `GoroutinePool.Wait()` 丢失唤醒死锁与 worker 扩缩容计数缺陷，全仓 CI 覆盖 Linux/Windows、`-race`、`etcd`/`Redis`、K8s `envtest` 与 `govulncheck`。
- **外围归档与扩展边界**：9 个重型外围包（`cluster`/`chaos`/`debugger`/`learning`/`autonomy`/`realtime`/`marketplace`/`admin`/`worldmodel`）已于 v9.0 迁至仓库根独立 [`contrib/`](../../contrib/README.md) 目录，不再进入主仓默认构建。

## 5 分钟快速开始

### 安装 CLI

```bash
go install github.com/Mirelth/Mirelth-Synth/v9/synth/cmd/synth@latest
synth init my-agent --template quickstart
cd my-agent
go mod tidy
go run .
```

未设置 `SYNTH_LLM_API_KEY` 时自动进入 Demo 模式，无需 API Key 即可跑通完整链路。

### 最小 Go 示例

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg"
)

func main() {
	provider, err := synth.NewOpenAIProvider(synth.Config{
		APIKey: os.Getenv("OPENAI_API_KEY"),
		Model:  "gpt-4o-mini",
	})
	if err != nil {
		log.Fatal(err)
	}

	agent, err := synth.NewAgent("HelloAgent", "你是一个简洁可靠的助手",
		provider,
		synth.WithMaxTurns(10),
	)
	if err != nil {
		log.Fatal(err)
	}

	resp, err := agent.Run(context.Background(), synth.UserMessage("你好"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(resp.Content)
}
```

## 常用 CLI 命令

```bash
synth start demo-agent    # 快速创建并运行示例项目（无 Key 走 Demo 模式）
synth init my-agent       # 按模板初始化项目（quickstart/basic/with-tools/multi-agent/...）
synth studio              # 启动零 Node 离线 DevUI（默认 :8090）
synth doctor              # 环境与配置健康检查
synth wasm verify         # 校验 WASM 工具工件与 Ed25519 签名
synth migrate             # 一键升级模块路径前缀（/v8 -> /v9）
```

## 文档导览

| 类别 | 推荐入口 |
| :--- | :--- |
| **快速上手** | [五分钟入门](getting-started/五分钟入门.md) · [安装指南](getting-started/安装指南.md) · [第一个 Agent](getting-started/第一个Agent.md) · [5-Minute Quickstart](getting-started/five-minutes.md) |
| **核心概念** | [架构图](../../docs/架构图.md) · [Agent 架构](concepts/Agent架构.md) · [ReAct 循环](concepts/ReAct循环.md) · [安全模型](concepts/security-model.md) · [框架定位](concepts/framework-positioning.md) · [A2A 互操作](concepts/multi-agent-interop.md) · [Studio 指南](../../docs/Studio指南.md) |
| **API 参考** | [总览与 v9 收敛说明](../../docs/API参考.md) · [Agent API](api-reference/Agent-API.md) · [LLM API](api-reference/LLM-API.md) · [Tools API](api-reference/Tools-API.md) · [Memory API](api-reference/Memory-API.md) · [StateGraph API](api-reference/StateGraph-API.md) · [A2A API](api-reference/A2A-API.md) |
| **使用指南** | [创建 Agent](guides/创建Agent.md) · [添加工具](guides/添加工具.md) · [并发调度](guides/并发调度.md) · [流式输出](guides/流式输出.md) · [多模态](guides/多模态.md) · [部署到生产](guides/部署到生产.md) |
| **Cookbook** | [RAG Agent](cookbook/RAG-Agent.md) · [WASM 沙箱](cookbook/WASM沙箱.md) · [代码审查 Bot](cookbook/代码审查Bot.md) · [多 Agent 协作](cookbook/多Agent协作.md) |
| **进阶与运维** | [性能优化](advanced/性能优化.md) · [PGO 调优](advanced/PGO调优.md) · [安全最佳实践](advanced/安全最佳实践.md) · [供应链安全](advanced/供应链安全.md) · [OpenTelemetry](advanced/OpenTelemetry.md) · [部署指南](../../docs/部署指南.md) |
| **版本与治理** | [变更日志](../../docs/CHANGELOG.md) · [v9.0 发布说明](CHANGELOG-v9.0.md) · [版本规范](版本规范.md) · [路线图](../../docs/路线图.md) · [contrib 扩展](../../contrib/README.md) |

## 社区与许可

- [GitHub 仓库](https://github.com/Mirelth/Mirelth-Synth) · [Releases](https://github.com/Mirelth/Mirelth-Synth/releases) · [Discussions](https://github.com/Mirelth/Mirelth-Synth/discussions)
- License: Apache-2.0
