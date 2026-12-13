# Synth Benchmark

性能基准测试套件，用于量化评估和跨框架对比。

## 运行基准

```bash
# 全部基准
cd bench && go test -bench=. -benchmem ./suite/

# 单项基准
go test -bench=BenchmarkAgentRun -benchmem ./suite/
go test -bench=BenchmarkConcurrent -benchmem ./suite/
go test -bench=BenchmarkVectorSearch -benchmem ./suite/

# 生成 CPU Profile
go test -bench=BenchmarkAgentRun -cpuprofile=cpu.prof ./suite/
go tool pprof cpu.prof
```

## 基准指标

| 基准 | 指标 | 说明 |
|------|------|------|
| `BenchmarkToolCalling` | ops/sec | 工具调用准确率和吞吐量 |
| `BenchmarkAgentRun` | ops/sec | 单 Agent 运行吞吐量 |
| `BenchmarkConcurrent` | ops/sec | 10 并发 Agent Pool 吞吐量 |
| `BenchmarkFirstTokenLatency` | ns/op | 首 Token 延迟 |
| `BenchmarkMemoryStore` | ns/op | 记忆写入和搜索延迟 |
| `BenchmarkVectorSearch` | ns/op | 10K 向量搜索延迟 |

## 横向对比基准（competitors/，Phase 3）

`competitors/` 是框架无关的可复现横向基准：统一 `Scenario`（并发会话数 / 每会话轮次 /
MockLLM 驱动）与统一 `Framework` 接口，结果按固定字段顺序落盘，可直接 diff。

> **诚实说明：当前只有 Synth 臂可运行。** Eino、ADK-Go、Genkit Go 不在
> [AGENTS.md §2.1](../../AGENTS.md) 依赖白名单内，本仓库生产与测试构建都**不 import**
> 这些框架；竞品臂目前是返回 `ErrNotApproved` 的占位实现。接入须维护者按 §2.2 批准，
> 具体步骤、构建标签与需新增的 `require` 见 [`competitors/ADAPTERS.md`](competitors/ADAPTERS.md)。
> 本机无 `proxy.golang.org` 访问，因此竞品臂无法在此环境实跑。
> `TestNoCompetitorFrameworkImports` 按当前构建约束过滤源文件：带 `bench_eino` 等标签
> 的批准后文件不参与默认构建校验，不会与新接入冲突。

### 复现命令

```bash
cd synth

# 确定性冒烟 + schema 校验（不写文件、无网络）
CGO_ENABLED=0 go test -count=1 ./bench/competitors/...

# 可复现基准（每次迭代完整跑一遍参考场景：100 并发会话 × 4 轮）
go test -bench=. -benchtime=1x ./bench/competitors/...

# 单独看 100 并发会话吞吐（sessions/s）
go test -bench=BenchmarkSynth_ConcurrentSessions -benchmem ./bench/competitors/

# 仅在需要更新参考结果时写盘（普通测试绝不写文件）
SYNTH_BENCH_WRITE_RESULTS=1 go test -run TestGenerateReferenceResult ./bench/competitors/
```

参考结果：[`results/competitors-synth.json`](results/competitors-synth.json)。

### 指标口径

| 字段 | 含义 | 口径与限制 |
|------|------|------------|
| `cold_start_us` | 冷启动耗时 | 进程内近似：`NewPool` → 首个会话（1 轮，无预热）完成；**不含** OS exec/动态链接。进程级冷启动需在外部用 `time` 包裹可执行文件 |
| `peak_rss_bytes` | 峰值 RSS | Linux 取 `/proc/self/status` 的 `VmHWM`（进程峰值，含此前同进程开销）；其他平台回退 `runtime.MemStats.Sys`，属近似值，来源写在 `rss_source` |
| `react_overhead_us_per_turn` | ReAct 每轮调度开销 | 50 次运行的聚合耗时 ÷ 总轮数；MockLLM 零延迟、工具零操作，含消息编排与 `Agent` 构建摊销 |
| `wasm_instantiate_us` | WASM 实例化延迟 | 已编译最小模块的「匿名实例化 + 常量函数调用 + 关闭」均值（100 次采样），不含首次编译 |
| `binary_bytes` | 二进制体积 | 当前可执行文件大小；`go test` 下是测试二进制，发布版 CLI 需单独构建后测量 |
| `wall_time_us` / `sessions` / `turns_executed` | 场景规模与墙钟 | `turns_executed` 取 MockLLM 的 `CallTools` 观测计数（= `sessions × turns_per_session`），对账失败即报错 |
| `sessions_per_second` | 会话吞吐 | 由落盘的整数 `wall_time_us` 派生：`sessions / (wall_time_us / 1e6)`，四舍五入到两位小数 |

> 口径细节：耗时类字段（`cold_start_us` / `react_overhead_us_per_turn` / `wall_time_us`）
> 统一取整数微秒，**不足 1µs 记 1µs 地板值**，避免把真实开销抹成 0；因此 1µs 表示「≤1µs」。
> `sessions_per_second` 可由 JSON 中的 `sessions` 与 `wall_time_us` 直接复算（两位小数）。
> 冒烟测试会断言观测计数与场景推导值一致，并复算该比值。

### 机器无关的相对口径

绝对耗时随 CPU、OS、Go 版本漂移，跨框架比较请使用同机同场景的**比值**：

- `sessions_per_second`：同场景下并发会话吞吐，框架间可直接比值。
- `us/session = wall_time_us / sessions`：单会话平均成本。
- `react_overhead_us_per_turn / us/session`：把调度开销归一化到会话成本。
- `peak_rss_bytes / sessions`：每并发会话的内存占用。
- `wasm_instantiate_us`：同机同模块下比较绝对延迟，跨机只比较比值。

同一台机器上依次跑 `competitors-<framework>.json` 后，对同名字段求比值即可得到
框架间的相对开销，不受机器绝对性能影响。

## 对比基线

本仓库不维护其他框架（如 LangChain）的等价实现代码；横向对比以基线数据的形式落盘于 `results/` 目录（JSON 基线 + 季度记录），后续评测可与历史基线直接比对。

## 结果发布

每季度在 `results/` 目录发布基准结果，格式为 JSON。

在 GitHub Pages 上托管排行榜：`https://synth.dev/bench`
