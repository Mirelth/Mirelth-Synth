# Synth v8 横向基准实测报告（Synth vs Eino vs ADK-Go vs Genkit Go）

> **测试日期**：2026-12-14 · **基线版本**：`github.com/Mirelth/Mirelth-Synth/v8`  
> **数据来源**：全部数值均来自同机独立子进程实测并落盘于 [`synth/bench/results/`](../synth/bench/results/)，无任何估算或手工改写。

---

## 一、测试环境与口径说明

- **硬件与系统**：AMD Ryzen 5 5600（6 核 12 线程），Microsoft Windows NT 10.0.26300.0（`windows/amd64`）
- **Go 工具链**：`go version go1.27.4 windows/amd64`，全部测试与体积构建均启用 `CGO_ENABLED=0`
- **被测版本**：
  - **Synth**：`v8`（`synth/pkg` + `synth/pkg/core`）
  - **CloudWeGo Eino**：`github.com/cloudwego/eino@v0.9.23`
  - **Google ADK-Go**：`google.golang.org/adk@v1.11.0`
  - **Firebase Genkit Go**：`github.com/firebase/genkit/go@v1.14.0`
- **统一场景（`ReferenceScenario`）**：
  - `100` 个并发会话 × 每会话 `4` 轮（3 轮工具调用 `competitors_noop` + 1 轮最终文本收尾），合计 **400 次模型调用、300 次工具调用**。
  - 模型侧全部使用 **零延迟、零网络** 本地 Mock，原子计数器对账 `turns_executed == 400` 且 `tool_rounds == 300`，不一致直接失败。
- **口径透明说明**：
  1. **Peak RSS**：在 Windows 平台上 `runtime.MemStats.Sys` 为进程向 OS 申请的虚拟内存近似值（Linux 环境下自动切换为 `/proc/self/status` 的 `VmHWM`）。为避免同进程污染，4 条臂均在**独立操作系统子进程**中单独运行采样。
  2. **独立静态二进制体积**：使用 `CGO_ENABLED=0 GOWORK=off go build -trimpath -ldflags="-s -w"` 分别编译 [`synth/bench/competitors/runners/cmd/size-*`](../synth/bench/competitors/runners/cmd/) 四个最小单二进制入口实测，避免合编测试二进制失真。
  3. **冷启动（in-process）**：测量从框架运行时初始化（如 `NewPool` / `react.NewAgent` / `llmagent.New+runner.New` / `genkit.Init`）到首个 1 轮会话完成的耗时，不含 OS 进程启动开销。

---

## 二、同机实测结果汇总

| 维度 | Synth v8 | Eino (`v0.9.23`) | ADK-Go (`v1.11.0`) | Genkit Go (`v1.14.0`) |
|---|---|---|---|---|
| **独立静态二进制体积** (`CGO=0 -s -w`) | **9,662,464 B (9.21 MiB)** | 10,906,112 B (10.40 MiB) | 15,306,240 B (14.60 MiB) | 14,052,864 B (13.40 MiB) |
| **每轮 ReAct 调度开销** (`react_overhead_us_per_turn`) | **21 µs** | 25 µs | 58 µs | 1,992 µs |
| **100 并发会话 × 4 轮墙钟耗时** (`wall_time_us`) | 7,905 µs | **4,259 µs** | 10,262 µs | 139,990 µs |
| **并发吞吐** (`sessions_per_second`) | 12,650.22 /s | **23,479.69 /s** | 9,744.69 /s | 714.34 /s |
| **进程内冷启动** (`cold_start_us`) | **543 µs** | 548 µs | 554 µs | 21,451 µs |
| **进程峰值内存近似** (`peak_rss_bytes`, Windows `MemStats.Sys`) | 24,209,656 B (23.09 MiB) | **24,185,080 B (23.06 MiB)** | 24,217,848 B (23.10 MiB) | 45,730,040 B (43.61 MiB) |
| **内置 WASM 沙箱实例化+调用** (`wasm_instantiate_us`, 100 次均值) | **21 µs** | 不支持 (`0`) | 不支持 (`0`) | 不支持 (`0`) |

> 原始 JSON 落盘文件：
> - [`competitors-synth.json`](../synth/bench/results/competitors-synth.json)
> - [`competitors-eino.json`](../synth/bench/results/competitors-eino.json)
> - [`competitors-adk-go.json`](../synth/bench/results/competitors-adk-go.json)
> - [`competitors-genkit-go.json`](../synth/bench/results/competitors-genkit-go.json)

---

## 三、客观分析与工程结论

1. **静态二进制体积与单轮调度开销**：
   - Synth 凭借轻量公共子包 `synth/pkg/core`（零 `grpc`/`wazero`/`pgx`/`yaml` 传递依赖），最小静态二进制仅 **9.21 MiB**，在四者中体积最小（比 Eino 小 11.4%，比 Genkit Go 小 31.2%，比 ADK-Go 小 36.9%）。
   - 单 Agent 每轮 ReAct 调度开销为 **21 µs**，与 Eino（25 µs）同处 ~20 µs 量级，显著低于 ADK-Go（58 µs）与 Genkit Go（1,992 µs）。
2. **高并发调度与进程内冷启动**：
   - 在 100 并发会话 × 4 轮场景下，Eino 以 **23,479.69 sessions/s** 领先，Synth 为 **12,650.22 sessions/s**（`7,905 µs` 墙钟耗时，主要差异来自 Synth `Pool` 初始化工作池、会话注册与结构化调度），均远高于 ADK-Go（9,744.69 sessions/s）与 Genkit Go（714.34 sessions/s）。
   - 进程内冷启动方面，经 v8.1 调度与锁优化后 Synth `NewPool` 冷启动降至 **543 µs**（与 Eino 548 µs、ADK-Go 554 µs 同处 ~0.5 ms 量级），远快于 Genkit Go（21,451 µs）及真实 LLM 首字节延迟。
3. **安全隔离能力（差异化护城河）**：
   - Eino、ADK-Go 与 Genkit Go 均**无内置代码执行沙箱**；Synth 原生集成纯 Go `wazero` WASM 沙箱与 Ed25519 公钥钉扎，单次最小模块实例化 + 调用 + 关闭均值仅 **21 µs**，在保持 `CGO_ENABLED=0` 单二进制的前提下守住 `INV-0` 安全边界。

---

## 四、一键复现命令

为保持主模块 `go.mod` 与下游消费者零污染，竞品框架仅隔离在独立子模块 `synth/bench/competitors/runners/` 中：

```powershell
cd synth/bench/competitors/runners
$env:GOWORK="off"; $env:CGO_ENABLED="0"

# 1. 运行四条臂的冒烟与轮次对账测试
go test -v -count=1 ./...

# 2. 运行并发 Benchmark
go test -bench=BenchmarkAll -benchtime=1x .

# 3. 如需在当前机器重新落盘 4 份参考 JSON（独立子进程）
$env:SYNTH_BENCH_WRITE_RESULTS="1"
go test -v -count=1 -run "^TestGenerateSynthResult$" .
go test -v -count=1 -run "^TestGenerateEinoResult$" .
go test -v -count=1 -run "^TestGenerateADKResult$" .
go test -v -count=1 -run "^TestGenerateGenkitResult$" .
```
