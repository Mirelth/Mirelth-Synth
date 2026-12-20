<p align="center">
  <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&style=for-the-badge" alt="Go Version">
  <img src="https://img.shields.io/badge/License-Apache--2.0-blue?style=for-the-badge" alt="License">
  <img src="https://img.shields.io/badge/Zero_CGO-✓-brightgreen?style=for-the-badge" alt="Zero CGO">
  <a href="https://github.com/Mirelth/Mirelth-Synth/releases"><img src="https://img.shields.io/github/v/release/Mirelth/Mirelth-Synth?style=for-the-badge" alt="Latest release"></a>
  <a href="https://github.com/Mirelth/Mirelth-Synth/actions/workflows/ci.yml"><img src="https://github.com/Mirelth/Mirelth-Synth/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
</p>

<h1 align="center">⚡ Synth</h1>

<p align="center">
  <strong>Origin of all things, beginning of intelligence</strong><br>
  A production-grade, pure-Go AI agent framework — single binary, zero CGO, A2A / MCP / AG-UI interop
</p>

<p align="center">
  <a href="#-quick-start">Quick Start</a> ·
  <a href="#-why-synth">Why</a> ·
  <a href="#-core-features">Features</a> ·
  <a href="#-architecture">Architecture</a> ·
  <a href="#-documentation">Docs</a> ·
  <a href="./README.zh-CN.md">中文</a>
</p>

---

## 🚀 Quick Start

### 1. Install the CLI

```bash
go install github.com/Mirelth/Mirelth-Synth/v9/synth/cmd/synth@latest

synth version        # verify
```

The framework is a normal Go module — it resolves through `GOPROXY`, no clone required.
Requires Go 1.26 or newer (the `toolchain` directive pulls it automatically).

### 2. Run your first agent — no API key needed

```bash
synth init my-agent --template quickstart
cd my-agent
go mod tidy
go run .
```

With `SYNTH_LLM_API_KEY` unset the scaffolded project runs in **Demo mode**: a keyword-matching
provider (`synth.NewDemoProvider()`) so you can exercise the full ReAct loop — turns, tool
dispatch, stats — before you own a single token. To switch to a real model:

```bash
export SYNTH_LLM_API_KEY=sk-...
export SYNTH_LLM_BASE_URL=https://api.openai.com/v1   # any OpenAI-compatible endpoint
export SYNTH_LLM_MODEL=gpt-4o-mini
go run .                                          # or: synth run  (build + hot reload)
```

### 3. Or use it as a library

```bash
go get github.com/Mirelth/Mirelth-Synth/v9@latest
```

```go
package main

import (
    "context"
    "fmt"
    "os"

    synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg"
)

func main() {
    provider, _ := synth.NewOpenAIProvider(synth.Config{
        APIKey: os.Getenv("OPENAI_API_KEY"), Model: "gpt-4o-mini",
    })
    agent, _ := synth.NewAgent("my-agent", "You are a helpful assistant.",
        provider, synth.WithMaxTurns(10), synth.WithToolkit(synth.NewToolRegistry()))
    resp, _ := agent.Run(context.Background(), synth.UserMessage("Hello!"))
    fmt.Println(resp.Content)
}
```

> `synth init` ships 7 templates: `quickstart` (recommended) · `basic` · `with-tools` ·
> `agent-with-rag` · `agent-with-cache` · `agent-with-metrics` · `multi-agent`.
> Tool/memory/RAG/multi-agent walkthroughs: [docs/getting-started/](docs/getting-started/).

---

## 💡 Why Synth?

| Pain | Answer |
|------|--------|
| 🧩 LLM vendor lock-in — switching models means rewriting code | **One `Provider` interface**, 10+ built-in providers, one-line swap |
| 💥 Flaky APIs — timeouts, rate limits, partial outages | **Resilient provider**: exponential-backoff retry + fallback chain + circuit breaker |
| 🔧 Tool plumbing rebuilt from scratch for every project | **Tool registry + executor** with scope checks, MCP, plugins, 20+ built-ins |
| 🧠 Agents that forget everything between runs | **Three-tier memory**: SQLite (FTS5) + vector store (HNSW) + RAG hybrid fusion |
| 🔄 Hand-rolled goroutines for concurrency | **Pool scheduler**: bounded concurrency + session isolation + autoscaling + events |
| 🔒 No guardrail in front of dangerous actions | **ACL + sandbox + path-traversal/symlink escape protection + in-loop guardrails** |
| 📊 Production blind spots | **Prometheus metrics + OpenTelemetry traces + 35 structured error codes + 30+ hooks** |

**In one line**: you write the agent's business logic; the infrastructure is already there.

---

## 🧭 v9.0 & release status (what actually shipped)

Version reality is maintained in [`docs/版本规范.md`](docs/版本规范.md) and
[`docs/能力清单.md`](../docs/能力清单.md); the table below is the short version.

| Release | What shipped |
|---------|--------------|
| **v9.0.0** | SIV `/v9` module cutover; extracted 9 heavy peripheral packages (incl. `worldmodel/`) to standalone `contrib/`; flattened `internal/agent/` to **12** subdirs; slimmed `synth/pkg` to **143** compat symbols (269 deps) + focused `pkg/{core,llm,a2a,wasm,skills,eval,studio,logger}`; test purification (-2,567 lines); archived 38 historical docs; tightened 4 `synth-check` architecture budgets |
| **v8.1.0** | 100% pure-Go CI (`synth-check` replaces Python `eval-manifest.py`); `NewTypedTool` / `RunTyped` / `RunContext` in `pkg/core`; `StateGraph[S]`, `GraphAgent` & `Runner` (`SQLiteSessionHistoryStore` + leak-free session locks); `synth/pkg/skills` & `synth/pkg/eval`; pure-stdlib MCP Streamable HTTP + OAuth 2.1, AWS Bedrock (SigV4) & Google Vertex AI; zero-Node offline `synth studio` DevUI (Playground, StateGraph/HITL, WASM Security, Eval Regression); `Pool` cold-start optimization (`14,078 µs` → `543 µs`) |
|---------|--------------|
| **v8.0.0** | SIV `/v8` upgrade & `pkg/` API slimming (removed 13 zero-adoption peripheral re-export files & falsified `EnhancedPlanner`, formally retained `pkg/wasm.go` & `pkg/otel.go`); A2A persistent task store & restart resume; Go `iter.Seq2` `EventsSeq` + standard **AG-UI** SSE adapter; single-binary `secops-audit` reference app; Go minimum toolchain relaxed to `1.26.0` |
| **v7.9.1** | Rebrand release: module path `github.com/Mirelth/Mirelth-Synth/v7`, `package synth`, CLI `synth`, `.synth.yaml` / `SYNTH_*` env prefix, CRD group `synth.dev`, distribution names `mirelth-synth` / `@mirelth/synth`; migration guide + `scripts/migrate-to-synth.py`, residual-name CI gate, regenerated brand assets |
| **v7.8.0** | Cumulative release of 7.6–7.8: English front door, clean-room CI, API surface freeze, A2A cross-process interop, signed WASM supply-chain demo, v8.0 deprecation markers + `synth migrate`, default-deny hardening |
| **v7.5.1** | Release pipeline fixed: 6-platform binaries + SHA256 checksums + cosign signatures + SBOM, Docker build context, `go install …@latest` works end to end |
| **v7.5** | Security & quality campaign: shell-tool allowlist hardened against 7 verified attack chains, `jsonutil` concurrent-marshal corruption fixed, Anthropic structured-output panic fixed, 167 disabled tests restored; coverage 78.8% → 81.1%; module path moved to `github.com/Mirelth/Mirelth-Synth/v7` so the framework is distributable via `GOPROXY` |
| **v7.4** | Wiring batch: OTel end-to-end export, Studio bound to real engines, template registry persistence + signed remote protocol, tool-learner auto-assembly, correlation store, skill-library persistence + in-loop injection, autonomy CLI real execution |
| **v7.3** | Zero-barrier entry (`synth start` / `synth init` templates), visible learning loop, A2A ecosystem interop |
| **v7.0–v7.2** | Five-component GA line (distillation, gap tools, resident runtime, federation, …) plus the evaluation campaign that produced the evidence below |

### What we deliberately do **not** claim

Honesty is part of the API surface. Three capabilities are intentionally kept off the
marketing table:

- **World model moved to `contrib/worldmodel/`.** The pre-registered
  experiment ran 112 pairs, A 89/112 vs B 95/112 (+5.4pp, McNemar p=0.1796), gate
  (+15pp and p<0.05) not met — flipping the default was formally rejected, and v9.0.0
  extracted it out of core ([docs/降级豁免登记-V7弧线.md](../docs/降级豁免登记-V7弧线.md), E-1).
- **`EnhancedPlanner` is not a selling point.** Its recursive decomposition measured
  **−47.8pp (p=0.001)** on short-horizon ReAct tasks in the v7.2 acceptance campaign
  ([docs/v7.2-验收实验报告.md](../docs/archive/v7.2-验收实验报告.md)). It ships as `Experimental`
  behind planning-budget guardrails, not as a headline feature.
- **Agent-authored tools are research-blocked.** The sandbox half is real — agent-generated
  artifacts execute only inside the signed wazero WASM sandbox, and the host never compiles
  or loads agent code — but the *generator* has no production implementation. Do not expect
  an agent to write you a working tool today.

What we do claim: a single provider interface with resilient calling, a ReAct loop with
per-turn checkpoints and resume, three-tier memory, pool scheduling, sandbox/ACL,
A2A protocol interop (`synth a2a interop-check`), and a reproducible evaluation culture
(pre-registered gates, quarterly bootstrap comparisons, published reports).

---

## ✨ Core features

| Capability | Notes |
|------------|-------|
| 🧠 **ReAct loop engine** | Reason→Act→Observe, streaming output, context trimming, per-turn checkpoint + crash resume |
| 🛡️ **Resilient calling** | Exponential-backoff retry + fallback chain + circuit breaker on one `Provider` |
| 🧩 **10+ LLM providers** | OpenAI / Anthropic / Gemini / Ollama (local) / Azure / Qwen / GLM / Mistral / Cohere / DeepSeek |
| 🔧 **Tool system** | 20+ built-ins (filesystem / shell / web / api / database / code execution / knowledge + document loaders) + MCP + plugins, `Registry.Register` |
| 🧠 **Three-tier memory** | SQLite FTS5 + HNSW vector store + RAG hybrid retrieval (RRF fusion) |
| 🔄 **Multi-agent scheduling** | Pool: bounded concurrency + session isolation + AutoScaler + event backpressure |
| 🔒 **Security** | ACL + sandbox + path-traversal/symlink escape protection + guardrails (injection / PII / topic) wired into the loop |
| 🪝 **30+ lifecycle hooks** | Audit, alerting, cost tracking at every stage of a run |
| 📊 **Observability** | Prometheus metrics + OpenTelemetry OTLP export + 35 structured error codes |
| 🧭 **Orchestration** | Pipeline / Handoff / Parallel / DAG / GroupChat / Debate / MapReduce |
| 💾 **Checkpoints** | SQLite by default; etcd / Redis backends behind build tags |
| 🤝 **A2A interop** | Agent2Agent protocol (gRPC transport) + `synth a2a interop-check` self-test |
| 🧪 **Reproducible evals** | Pre-registered gates, quarterly bootstrap comparison, published reports |

> Per-capability examples: [docs/index.md](docs/index.md), [docs/concepts/](docs/concepts/),
> [docs/cookbook/](docs/cookbook/).

---

## 🏗️ Architecture

```
┌─────────────────────────────────────────────────┐
│                  pkg/ (public API)               │
├─────────────────────────────────────────────────┤
│  pool/   │  agent/   │  security/  │ concurrency│
│ (调度)   │ (ReAct)   │  (安全)     │  (并发)    │
├──────────┼───────────┼──────────────────────────┤
│  tools/  │  memory/  │  events/   │  metrics/   │
│ (工具)   │ (记忆)    │  (事件)    │  (指标)     │
├──────────┴───────────┴────────────┴─────────────┤
│              llm/ (provider abstraction)         │
├─────────────────────────────────────────────────┤
│            persist/ (checkpoint store)           │
└─────────────────────────────────────────────────┘
```

**Design principles**: interface-driven · composition over inheritance · resilience first ·
zero CGO · protocol-style microkernel (capabilities are discovered via `*Capable` interfaces).

> Layering detail and the ReAct data flow: [docs/架构图.md](../docs/架构图.md) and
> [docs/concepts/ReAct循环.md](docs/concepts/ReAct循环.md).
> Complete English walkthrough: [docs/Synth-开发手册-EN.md](docs/Synth-开发手册-EN.md).

---

## 🌐 Interop instead of polyglot bindings

Cross-language consumers integrate over network protocols, not generated SDKs:

- **A2A** — cross-process agent delegation over HTTP JSON-RPC/SSE and gRPC.
- **MCP** — tool servers and registries over the Model Context Protocol.
- **AG-UI** — SSE event streaming for web frontends (`synth.NewAGUIHandler`).

The former TypeScript/Python/Rust SDKs are archived under `docs/archive/`; the Go module is the
single implementation surface.

---

## 📦 Project structure

```
synth/
├── cmd/synth/              # CLI (start/init/run/studio/loop/test/config/mcp/plugin/skill/profile/a2a/wasm/migrate/doctor/...)
├── internal/
│   ├── agent/           # ReAct engine + protocol microkernel (12 high-cohesion subdirs)
│   │   ├── a2a/         # Agent2Agent protocol
│   │   └── planning/ stategraph/ skills/ multimodal/ transport/ ...
│   ├── llm/ memory/ tools/ pool/ persist/ orchestration/ studio/
│   └── guardrail/ security/ metrics/ observability/ events/ config/ health/ logger/ governance/ ...
├── pkg/                 # Slimmed compat facade (143 symbols) + focused subpackages
├── ecosystem/           # plugins / examples / templates
├── operator/            # Kubernetes Operator (CRD + HPA)
├── bench/               # benchmarks, eval suites, soak tests
├── docs/                # concepts / guides / API reference / changelogs
├── ../contrib/          # archived peripheral packages (cluster/chaos/debugger/learning/autonomy/realtime/marketplace/admin/worldmodel)
└── ../docs/             # repo-wide authority index, roadmap and archive
```

---

## 🧪 Run examples

```bash
# from the synth/ directory of a source checkout
make run-hello          # minimal agent
make run-multi          # concurrent agents
make run-production     # RAG + resilient calling + events

go run ./ecosystem/examples/a2a-interop/       # cross-ecosystem delegation over A2A
./ecosystem/examples/a2a-handoff/run.sh        # cross-process handoff: server + client, zero credentials
go run ./ecosystem/examples/secops-audit --dir . # single-binary security audit (read-only jail + signed WASM + AG-UI)
go run ./ecosystem/examples/resilient-provider/# retry / fallback / circuit breaker
```

> All examples: [ecosystem/examples/](ecosystem/examples/).

---

## 📚 Documentation

- **Getting started (English)** — [five-minutes.md](docs/getting-started/five-minutes.md) ·
  [installation.md](docs/getting-started/installation.md) ·
  [first-agent.md](docs/getting-started/first-agent.md)
- **Complete handbook (English)** — [Synth-开发手册-EN.md](docs/Synth-开发手册-EN.md)
- **入门（中文）** — [docs/getting-started/](docs/getting-started/) ·
  [docs/Synth-开发手册.md](docs/Synth-开发手册.md)
- **Concepts** — [concepts/](docs/concepts/) (ReAct loop / memory / orchestration / tools / A2A / autonomy / skills / realtime)
- **Guides & cookbook** — [guides/](docs/guides/) · [cookbook/](docs/cookbook/) (RAG / multi-agent / code-review bot / K8s / WASM sandbox)
- **API reference** — [api-reference/](docs/api-reference/)
- **Compatibility & stability tiers** — [版本规范.md](docs/版本规范.md)
- **Roadmaps & changelogs** — [V7路线图.md](../docs/archive/V7路线图.md) · [CHANGELOG.md](../docs/CHANGELOG.md) · [CHANGELOG-v7.8.md](docs/CHANGELOG-v7.8.md)
- **Performance & deployment** — [benchmarks/](docs/benchmarks/) · [部署指南.md](../docs/部署指南.md) · [DEVELOPMENT.md](DEVELOPMENT.md)

---

## ⚖️ Honest comparison

| | Synth | LangChain | AutoGen |
|---|---|---|---|
| **Language** | Go | Python | Python |
| **CGO** | ❌ none | — | — |
| **Resilient calling** | ✅ built in (retry + fallback + breaker) | DIY | DIY |
| **Memory** | ✅ SQLite + FTS5 + vector + RAG | external | basic |
| **Security** | ✅ ACL + sandbox + escape protection | ❌ | ❌ |
| **Autonomy / skills CLI** | ✅ real, wired since v7.4 | ❌ | ❌ |
| **Prometheus** | ✅ built in | integrate yourself | integrate yourself |
| **Structured error codes** | ✅ 35 codes | ❌ | — |
| **Single-binary deploy** | ✅ | ❌ | ❌ |

---

<p align="center">
  <strong>Origin of all things, beginning of intelligence</strong><br>
  Build your own AI agent with Synth · <a href="./README.zh-CN.md">中文说明</a>
</p>
