# Zero-CGO Single-Binary AI Agent Runtime with Signed WASM Sandbox

> 为什么我们在 2026 年把一个多语言 Agent 框架彻底收敛为 **100% 纯 Go、零 CGO、零 Node、单二进制内网安全运行时**，以及同机横向实测数据揭晓。

---

## 一、内网与 DevSecOps 场景的真实痛点

把 AI Agent 放进企业内网、空气隔离（air-gapped）集群或 CI/CD 安全门禁时，常见框架往往会撞上三堵墙：

1. **运行时与依赖爆炸**：需要 Python venv / Node.js 运行时、外置向量库或 CGO 动态库，单容器动辄数百 MB，无法塞进 `scratch` 或 `distroless`。
2. **外网与隐私风险**：前端控制台外链 CDN、默认把代码或凭据送出内网、缺乏 fail-closed 的目录禁锢。
3. **动态工具执行的安全隐患**：让 Agent 动态生成或加载脚本在宿主直接执行，一旦遇到 prompt injection 就是远程代码执行（RCE）。

**Synth v8** 的答案很直接：**一个静态 Go 二进制（`CGO_ENABLED=0`）搞定运行时、嵌入式混合 RAG 记忆（SQLite FTS5 + HNSW）、签名 WASM 沙箱与离线调试台。**

---

## 二、核心护城河：INV-0 安全边界 + Ed25519 签名 WASM 沙箱

Synth 在 [`AGENTS.md`](../../AGENTS.md) §2.3 确立了不可退化的确定性安全不变式 **INV-0**：

- **宿主零写入、零编译、零加载**：宿主进程运行期绝不把 Agent 生成的代码写入磁盘编译或动态加载。
- **纯 Go `wazero` 隔离 + Ed25519 公钥钉扎**：所有外部插件或动态能力只能在 `wazero` 沙箱线性内存中运行；未签名、空钉扎集、未钉扎公钥或字节码被篡改的模块，在注册阶段直接 fail-closed 拒绝。
- **A1–A8 确定性断言进 CI**：沙箱导入边界与路径/符号链接禁锢由确定性单元测试锁死，100%/0 容忍。

---

## 三、同机横向实测：Synth v8 vs Eino vs ADK-Go vs Genkit Go

我们在同一台 Windows amd64（Ryzen 5 5600 / Go 1.27.4 / `CGO_ENABLED=0`）机器上，使用零延迟、零网络本地 Mock 模型跑通了完全等价的 **100 并发会话 × 4 轮（400 次模型调用、300 次工具调用）** 场景，并分别编译了最小独立静态二进制（完整数据与复现命令见 [`benchmark-report-v8.md`](../benchmark-report-v8.md)）：

| 指标 | Synth v8 | Eino (`v0.9.23`) | ADK-Go (`v1.11.0`) | Genkit Go (`v1.14.0`) |
|---|---:|---:|---:|---:|
| **独立静态二进制体积** | **9.21 MiB** | 10.40 MiB | 14.60 MiB | 13.40 MiB |
| **每轮 ReAct 调度开销** | **21 µs** | 25 µs | 58 µs | 1,992 µs |
| **100 并发吞吐** | 13,598 sessions/s | **23,480 sessions/s** | 9,745 sessions/s | 714 sessions/s |
| **峰值内存近似 (`MemStats.Sys`)** | **23.06 MiB** | 23.06 MiB | 23.10 MiB | 43.61 MiB |
| **内置签名 WASM 沙箱** | **21 µs / 次调用** | 无 | 无 | 无 |

可以看到：
- 在只引入轻量 `synth/pkg/core` 时，Synth 的最小静态单二进制体积仅 **9.21 MiB**，在四者中最小；
- 每轮 ReAct 调度开销 **21 µs**，并发吞吐 **13,598 sessions/s**；
- 同时也是四者中唯一内置 **21 µs 级纯 Go WASM 安全沙箱** 的运行时。

---

## 四、三分钟现场演示：开箱即用的单二进制安全巡检

仓库内置了三个可直接编译为单二进制的内网参考应用（零 `internal/*` 依赖）：

### 1. `secops-audit`：企业内网只读安全巡检 + WASM 验签 + AG-UI SSE

```bash
cd synth

# 零凭据离线巡检当前目录（内置 WASM 摘要插件 + 密钥/配置风险扫描）
CGO_ENABLED=0 go run ./ecosystem/examples/secops-audit --dir ./ecosystem/examples/secops-audit

# 编译为静态单二进制并接入 CI 门禁（发现高危风险返回退出码 2）
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o secops-audit ./ecosystem/examples/secops-audit
./secops-audit --dir /path/to/repo --fail-on-high --json

# 启动并发多轮 AG-UI SSE 服务端
./secops-audit --dir /path/to/repo --serve-agui :8090
```

### 2. `k8s-triage` 与 `pr-gate`

- [`k8s-triage`](../../synth/ecosystem/examples/k8s-triage/README.md)：只读 Kubernetes 故障巡检 Agent（严格拦截写操作与 flag 注入）。
- [`pr-gate`](../../synth/ecosystem/examples/pr-gate/README.md)：离线/本地 PR 合规与安全门禁 Agent。

### 3. 零 Node、零 CDN 的本地 `synth studio`

```bash
cd synth
CGO_ENABLED=0 go run ./cmd/studio
```

内置 Go `embed.FS` 原生页面与 SVG 图表，可在完全断网的内网环境实时观测 ReAct Turn 时间线、工具耗时、WASM 公钥验签状态与 Checkpoint 回放。

---

## 五、5 分钟上手与参与反馈

```bash
go install github.com/Mirelth/Mirelth-Synth/v8/synth/cmd/synth@latest
synth init my-agent --template quickstart
```

如果你正在构建内网安全巡检、嵌入式边缘 Agent 或 Go CLI 自动化工具，欢迎试用并在 [`ADOPTERS.md`](../../ADOPTERS.md) 留下你的使用场景（哪怕匿名一行也非常有价值）。
