# Synth

**Production-grade Go AI Agent runtime — single binary, zero CGO, signed WASM sandbox, native A2A & AG-UI**

[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.26+-00ADD8.svg)](https://golang.org)
[![Zero CGO](https://img.shields.io/badge/CGO-0%20(pure%20Go)-2ea44f.svg)](AGENTS.md)
[![Version](https://img.shields.io/badge/version-9.0.0-2ea44f.svg)](synth/docs/CHANGELOG-v9.0.md)
<a href="https://github.com/Mirelth/Mirelth-Synth/releases"><img src="https://img.shields.io/github/v/release/Mirelth/Mirelth-Synth?style=flat-square" alt="Latest release"></a>
<a href="https://github.com/Mirelth/Mirelth-Synth/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/Mirelth/Mirelth-Synth/ci.yml?branch=main&label=CI" alt="CI"></a>

[中文说明 (README.zh-CN.md)](README.zh-CN.md) · [v8.1.0 Release Notes](docs/archive/发布说明-v8.1.0.md) · [Benchmark Report](docs/benchmark-report-v8.md) · [5-Minute Quickstart](synth/docs/getting-started/five-minutes.md) · [Architecture](docs/架构图.md)

<p align="center">
  <img src="synth/docs/synth-architecture.svg" alt="Synth Architecture" width="90%">
  <br>
  <sub>Interactive architecture diagram (zoom / theme switch / guided views):
  <a href="synth/docs/synth-architecture-v7.3.html">synth-architecture-v7.3.html</a></sub>
</p>

---

## Run your first agent in 60 seconds (no API key)

```bash
# Install the CLI straight from GOPROXY — no clone, no replace directive
go install github.com/Mirelth/Mirelth-Synth/v9/synth/cmd/synth@latest

# Scaffold and run your first agent (Demo mode runs the real ReAct loop with zero tokens)
synth init my-agent --template quickstart
cd my-agent && go mod tidy && go run .
```

Or try the flagship **single-binary security audit reference app** from a source checkout (read-only jail + Ed25519-signed `wazero` WASM sandbox + AG-UI SSE, zero credentials):

```bash
cd synth
CGO_ENABLED=0 go run ./ecosystem/examples/secops-audit --dir ./ecosystem/examples/secops-audit
```

---

## When to choose Synth (and when not to)

Synth is built for teams shipping **embedded, intranet, high-concurrency, or security-sensitive AI agents** in Go — not for chasing every new Python notebook abstraction.

| Dimension | Synth v8.1 | Typical Python Frameworks |
|---|---|---|
| **Deployment** | One static `CGO_ENABLED=0` binary + embedded SQLite (zero Python/Docker/DB required) | Python runtime, virtualenv, Docker, external Redis/Postgres |
| **Security boundary (INV-0)** | Host never compiles or loads agent code; plugins require Ed25519 signature + pinned key inside `wazero` WASM sandbox; fail-closed path/symlink jail | Arbitrary `exec()` / subprocess unless you build your own sandbox |
| **Streaming & Frontend** | Go 1.23+ `iter.Seq2` (`EventsSeq`) + built-in **AG-UI** SSE HTTP handler (`synth.NewAGUIHandler`) | Custom SSE glue or vendor-locked UI SDK |
| **Agent-to-Agent (A2A)** | Dual-surface A2A (gRPC + HTTP JSON-RPC/SSE) with atomic persistent task store & restart checkpoint resume | In-memory or DIY persistence |
| **Engineering discipline** | Pre-registered A/B gates; capabilities that fail gates are documented as failures or cut from `pkg/` | Marketing feature matrices |

- **Choose Synth** when you need a single portable binary for air-gapped/intranet DevSecOps, high-concurrency backend services, strict sandboxing/guardrails, or native Go with protocol-level interop through **A2A**, **MCP**, and **AG-UI**.
- **Choose Python (LangGraph / CrewAI / ADK)** when your workflow lives inside a Python ML/data-science stack and relies on rich Python-only model/tool ecosystems.

---

## Core v8.1 capabilities

- **Typed Go DX & `synth/pkg/core`** — Import `synth/pkg/core` (zero `grpc`/`wazero`/`pgx`/`yaml`), build schema-validated tools with `NewTypedTool`, run structured outputs with `RunTyped[T]` + `RunContext`, and stream native Go 1.23+ `iter.Seq2` events (`EventsSeq`).
- **Durable `StateGraph[S]`, `GraphAgent` & `Runner`** — Type-safe cyclic/HITL workflows via `StateGraph[S]`, first-class `GraphAgent`, and session-scoped `Runner` backed by `SQLiteSessionHistoryStore` (`modernc.org/sqlite`) alongside per-turn SQLite/etcd/Redis checkpoints.
- **Modular `skills` & `eval` subpackages** — Pure-stdlib `SKILL.md` loader & controlled skill evolution (`synth/pkg/skills`) plus zero-heavy-dependency user-space evaluation & regression gates (`synth/pkg/eval`).
- **Standard protocols (MCP HTTP + A2A + AG-UI)** — Pure-stdlib **MCP** Streamable HTTP transport with SSE & OAuth 2.1 `TokenProvider` (`NewMCPHTTPTransport`), **A2A** dual-surface (gRPC + HTTP JSON-RPC/SSE) with `ResumePendingTasks()`, and concurrent **AG-UI** SSE HTTP streaming (`NewAGUIHandler`).
- **Pure-stdlib Cloud & 10+ LLM Providers** — Native pure-stdlib **AWS Bedrock** (SigV4 + binary EventStream) and **Google Vertex AI** (`NewBedrockProvider` / `NewVertexProvider`), plus OpenAI (Chat + Responses API), Anthropic (Prompt Caching + Extended Thinking), Gemini, Ollama, Azure, DeepSeek, Qwen, GLM, Mistral, Cohere.
- **Hardened security, `wazero` WASM & Zero-Node `synth studio` DevUI** — Fail-closed path/symlink jail, guardrails, Ed25519-pinned `wazero` WASM sandbox (`INV-0`), and zero-Node offline `synth studio` DevUI (Playground, StateGraph & HITL, WASM Security & Ed25519, Eval Regression).
- **Verified low-overhead performance** — In-process `Pool` cold start **543 µs**, ReAct scheduling overhead **21 µs/turn**, **12,650.22 sessions/s** (100 concurrent × 4 turns), and **21 µs** WASM sandbox instantiate+call ([Benchmark Report](docs/benchmark-report-v8.md)).

---

## Code examples (v8.1 public API)

Import the recommended lightweight core package `synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core"` (zero `grpc` / `wazero` / `pgx` / `yaml`), or pick focused subpackages as needed:
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/llm` — 209 transitive packages, zero third-party heavy deps (stdlib only)
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core` — 291 transitive packages, zero `grpc` / `wazero` / `pgx` / `yaml` (includes `StateGraph[S]`, `GraphAgent[S]`, `Runner`, `EventsSeq`, `AG-UI`)
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/wasm` — 270 transitive packages (`wazero` sandbox + Ed25519 signature verification)
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/a2a` — 360 transitive packages (A2A HTTP JSON-RPC + gRPC transport)
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/studio` — embeddable zero-Node offline DevUI
- `github.com/Mirelth/Mirelth-Synth/v9/synth/pkg` — full compatibility umbrella package (490 transitive packages)

### 1. Minimal agent (`synth/pkg/core`)

```go
provider, err := synth.NewOpenAIProvider(synth.Config{
    APIKey: os.Getenv("SYNTH_LLM_API_KEY"),
    Model:  "gpt-4o-mini",
})
if err != nil {
    log.Fatal(err)
}

agent, err := synth.NewAgent("HelloAgent", "You are a helpful assistant.", provider, synth.WithMaxTurns(10))
if err != nil {
    log.Fatal(err)
}

resp, err := agent.Run(ctx, synth.UserMessage("Hello!"))
if err != nil {
    log.Fatal(err)
}
fmt.Println(resp.Content)
```

### 2. Go 1.23+ `iter.Seq2` full-event stream & standard AG-UI SSE server (`synth/pkg/core`)

```go
// Consume tokens, tool calls, and tool results with native range-over-func (early break cancels cleanly)
for ev, err := range agent.EventsSeq(ctx, synth.UserMessage("Audit ./service for security risks")) {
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

// Or expose any synth.Agent as a concurrent multi-turn AG-UI SSE endpoint (with CORS & state store)
http.Handle("/agui", synth.NewAGUIHandler(agent, synth.WithAGUICORS("https://app.example.com")))
log.Fatal(http.ListenAndServe(":8090", nil))
```

### 3. Tools + embedded memory + concurrent Pool / DAG

```go
registry, err := synth.DefaultToolkit(synth.ToolkitConfig{RootDir: ".", EnableFS: true, EnableShell: true})
if err != nil {
    log.Fatal(err)
}
mem, err := synth.WithInMemory() // or synth.NewSQLiteMemory("./agent.db")
if err != nil {
    log.Fatal(err)
}
defer mem.Close()

agent, err := synth.NewAgent("CodingAssistant", "", provider,
    synth.WithMaxTurns(20),
    synth.WithToolkit(registry),
    synth.WithMemory(mem),
)

// Concurrent multi-agent Pool scheduling
pool := synth.NewPool(synth.PoolConfig{MaxConcurrency: 5})
defer pool.Close()
pool.SetModel(provider)
results, err := pool.Dispatch(ctx, []synth.TaskConfig{
    {ID: "t1", Title: "Review", Prompt: "Review main.go"},
    {ID: "t2", Title: "Tests", Prompt: "Summarize test coverage"},
})
```

### 4. A2A interop with persistent task store & crash recovery

```go
// Server side: atomic disk persistence + automatic resume after process restart
store, err := synth.NewA2AFileTaskStore("./a2a-tasks")
if err != nil {
    log.Fatal(err)
}
srv, err := synth.NewOpenInteropServer(card, cfg).WithExecutor(myExecutor).WithTaskStore(store)
if err != nil {
    log.Fatal(err)
}
resumed := srv.ResumePendingTasks()
fmt.Printf("resumed %d in-flight A2A tasks\n", resumed)

// Client side: delegate a task to a peer agent
client := synth.NewOpenInteropClient("https://peer.example.com")
task, err := client.SendTask(ctx, synth.OpenMessage{
    Role:  "user",
    Parts: []synth.OpenPart{{Type: "text", Text: "Summarize this repository"}},
})
```

### 5. Signed `wazero` WASM tool sandbox (INV-0)

```bash
# CLI signing / inspection / scaffolding workflow (TinyGo or Rust)
synth wasm init ./my-tool --lang tinygo
synth wasm keygen --out-priv ./wasm_ed25519.key --out-pub ./wasm_ed25519.pub
synth wasm sign --wasm my-tool.wasm --key ./wasm_ed25519.key --out my-tool.wasm.sig
synth wasm verify --wasm my-tool.wasm --sig @my-tool.wasm.sig --pub @./wasm_ed25519.pub
synth wasm inspect --wasm my-tool.wasm
```

```go
// Fail-closed: verify Ed25519 signature against a pinned public key before registering
if err := synth.WASMVerifySignature(wasmBytes, sig, pinnedPubKey); err != nil {
    log.Fatalf("untrusted WASM artifact rejected: %v", err)
}
sandbox := synth.NewWASMSandbox(synth.DefaultWASMSandboxConfig())
defer sandbox.Close()

adapter := synth.NewWASMToolAdapter(sandbox)
if err := adapter.RegisterTool(ctx, meta, wasmBytes); err != nil {
    log.Fatal(err)
}
wasmTool, err := adapter.AsTool(meta.Name) // register directly into synth.ToolRegistry
```

---

## What we deliberately do not claim

Honesty is part of the API surface. Three capabilities are intentionally kept off the selling points:

- **The world model stays opt-in.** `synth.WithWorldModel()` remains disabled by default: the pre-registered A/B experiment ran 112 pairs (A 89/112 vs B 95/112, +5.4pp, McNemar p=0.1796) and missed the +15pp & p<0.05 gate, so flipping the default was formally rejected ([docs/降级豁免登记-V7弧线.md](docs/降级豁免登记-V7弧线.md), E-1).
- **`EnhancedPlanner` was removed from `pkg/` in v8.0.0.** Its recursive decomposition measured **−47.8pp (p=0.001)** on short-horizon ReAct tasks ([docs/archive/v7.2-验收实验报告.md](docs/archive/v7.2-验收实验报告.md)). Rather than keeping a proven-negative feature on the public surface, v8.0.0 removed its public exports and locked an anti-resurrection guard in `pkg/v8_cut_scope_test.go`.
- **Agent-authored tools are research-blocked.** The isolation half is production-real — untrusted WASM tools only run inside the Ed25519-verified `wazero` sandbox and the host never compiles or loads agent code — while autonomous code generation of production-grade WASM tools remains research-stage.

---

## Flagship examples

Run from the repository root (`cd synth` or direct path as shown):

| Example | What it demonstrates | Command |
|---|---|---|
| **[secops-audit](synth/ecosystem/examples/secops-audit/README.md)** | **Flagship v8.0 single-binary intranet security audit CLI** (read-only jail + signed WASM sandbox + `EventsSeq` + `--serve-agui`) | `go run ./synth/ecosystem/examples/secops-audit --dir ./synth/ecosystem/examples/secops-audit` |
| **[wasm-tool-supply-chain](synth/ecosystem/examples/wasm-tool-supply-chain/README.md)** | End-to-end Ed25519 signing, key pinning, 4 rejection branches, and `wazero` execution | `go run ./synth/ecosystem/examples/wasm-tool-supply-chain` |
| **a2a-handoff** | Cross-process A2A handoff: server + client, zero credentials | `./synth/ecosystem/examples/a2a-handoff/run.sh` |
| **code-review-agent** | Code review agent with an inspectable learning loop | `go run ./synth/ecosystem/examples/code-review-agent/` |
| **multi-agent** | `Pool` concurrent multi-agent scheduling | `go run ./synth/ecosystem/examples/multi-agent/` |
| **chain-api** | Minimal fluent capability composition | `go run ./synth/ecosystem/examples/chain-api/` |

---

## Repository layout & ecosystem

```text
Mirelth-Synth/
├── synth/                  # Core Go framework module (github.com/Mirelth/Mirelth-Synth/v9)
│   ├── pkg/                # Slimmed v8.0 public API surface (single import point)
│   ├── internal/           # ReAct microkernel, A2A, memory, tools, pool, security, OTel
│   ├── cmd/synth/          # CLI (init / run / migrate / a2a / doctor / profile / mcp / ...)
│   ├── cmd/studio/         # Optional visual learning & trace dashboard (:8090)
│   ├── operator/           # Kubernetes Operator (AgentDeployment CRD + HPA)
│   └── ecosystem/          # Examples (pkg/-only), plugins, templates, edge-gateway
├── wasm/                   # Standalone zero-CGO wazero sandbox module
├── pgvector/               # Optional PostgreSQL/pgvector vector store module
├── docs/                   # Documentation (current facts, archive, authority index)
└── scripts/                # POSIX + Go ops scripts; Python only for eval/corpus generation
```

---

## Documentation

- **[v8.0.0 Changelog](synth/docs/CHANGELOG-v8.0.md)** · **[Full Changelog](docs/CHANGELOG.md)** · **[Doc Authority Index](docs/文档权威索引.md)**
- **Getting Started**: [5-Minute Quickstart (EN)](synth/docs/getting-started/five-minutes.md) · [Installation (EN)](synth/docs/getting-started/installation.md) · [First Agent (EN)](synth/docs/getting-started/first-agent.md) · [中文快速入门](synth/docs/getting-started/五分钟入门.md)
- **Concepts & Guides**: [Framework Positioning](synth/docs/concepts/framework-positioning.md) · [A2A Interop](synth/docs/concepts/multi-agent-interop.md) · [Security Model](synth/docs/concepts/security-model.md) · [Architecture](docs/架构图.md) · [API Reference](docs/API参考.md) · [Version Policy](synth/docs/版本规范.md)
- **Migration & Transparency**: [Experimental Capability Registry](docs/实验性能力清单.md) · [Migration to Synth](docs/迁移到-Synth.md) · [Archived SDK docs](docs/archive/) · [Internal Module Map](synth/internal/AGENTS.md)

---

## Version highlights

| Version | Theme | Highlights |
|---|---|---|
| **v8.1.0** | Typed DX, GraphAgent, Cloud & Pure-Go DevUI | `synth/pkg/core` (`NewTypedTool`, `RunTyped`, `RunContext`); `StateGraph[S]`, `GraphAgent` & `Runner` (`SQLiteSessionHistoryStore`); `synth/pkg/skills` & `synth/pkg/eval`; MCP Streamable HTTP + OAuth 2.1; pure-stdlib AWS Bedrock & Google Vertex AI; zero-Node `synth studio` DevUI; `Pool` cold start optimized to **543 µs** & **12,650.22 sessions/s** |
| **v8.0.0** | API slimming & `/v8` GA | Module path `/v8`; slimmed `pkg/` (removed 13 zero-adoption peripheral re-export files & `EnhancedPlanner`, retained `pkg/wasm.go` & `pkg/otel.go`); A2A persistent task store & restart resume; Go `iter.Seq2` `EventsSeq` + standard **AG-UI** SSE adapter; single-binary `secops-audit` reference app; Go minimum toolchain relaxed to `1.26.0` |
| **v7.9.1** | Rebrand release | `package synth`, CLI `synth`, `.synth.yaml` / `SYNTH_*`, CRD `synth.dev`, `@mirelth/synth`, automated migration script & residual-name CI gate |
| **v7.8.0** | 7.6–7.8 cumulative | English front door, clean-room CI, API surface freeze, A2A cross-process demo, signed WASM supply-chain demo, `synth migrate` |

<details>
<summary>Earlier releases (v1.0 – v7.5.1)</summary>

| Version | Theme | Highlights |
|---|---|---|
| **v7.5.1** | Release pipeline | 6-platform binaries + SHA256 checksums + cosign signatures + SBOM; `go install …@latest` end to end |
| v7.5 | Security & quality | Shell allowlist hardened against 7 verified attack chains, `jsonutil` concurrency fix, 167 tests restored |
| v7.4 | Wiring batch | OTel OTLP export, Studio on real engines, signed template registry, skill & autonomy wiring |
| v7.0–v7.3 | Evaluation & interop | Pre-registered A/B acceptance campaigns, zero-barrier CLI, A2A protocol interop |
| v1.0–v6.0 | Core architecture | ReAct microkernel, three-tier memory, Pool scheduler, multi-mode orchestration, polyglot SDKs (archived in v8.0) |

</details>

## License

Apache-2.0 © Synth Contributors

---

