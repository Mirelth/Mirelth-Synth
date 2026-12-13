# 竞品臂接入说明（Eino / ADK-Go / Genkit Go）

> 状态：**已通过独立子模块隔离接入**（2026-12-14 维护者批准，见 [AGENTS.md §2.2](../../../AGENTS.md)）。
>
> - 主模块 `go.mod` 与 `go.work` **保持零竞品依赖**：本包（`synth/bench/competitors`）的 `UnavailableArm` 占位与 `TestNoCompetitorFrameworkImports` 守卫保持不变，确保主模块构建与下游消费者完全不被竞品依赖污染。
> - 三条竞品臂实现在独立子模块 [`synth/bench/competitors/runners/`](runners/go.mod) 中，通过 `GOWORK=off` 隔离运行。

## 目录与隔离机制

- `synth/bench/competitors/`（主模块内）：定义 `Framework`、`Scenario`、`Result`、`Metrics` 统一契约、`SynthFramework` 臂，以及主模块零污染守卫。
- `synth/bench/competitors/runners/`（独立 `go.mod` 子模块）：引入经 §2.2 批准的竞品依赖并实现等价臂：
  - `arm_eino.go`：`github.com/cloudwego/eino@v0.9.23`（`react.NewAgent` + `ToolCallingChatModel` + `InvokableTool`）
  - `arm_adk.go`：`google.golang.org/adk@v1.11.0`（`llmagent.New` + `runner.New` + `session.InMemoryService`）
  - `arm_genkit.go`：`github.com/firebase/genkit/go@v1.14.0`（`genkit.Init` + `DefineModel` + `DefineTool` + `genkit.Generate`）
  - `cmd/size-{synth,eino,adk,genkit}/`：四条臂各自独立的最小单二进制入口，用于以统一参数 `CGO_ENABLED=0 go build -trimpath -ldflags="-s -w"` 实测真实静态体积。

## 一键复现

```powershell
# 1. 在独立子模块运行全部四条臂的冒烟与对账测试
cd synth/bench/competitors/runners
$env:GOWORK="off"; $env:CGO_ENABLED="0"
go test -v -count=1 ./...

# 2. 分别以独立子进程落盘同机参考结果（避免同进程内前一条臂污染 PeakRSSBytes）
$env:SYNTH_BENCH_WRITE_RESULTS="1"
go test -v -count=1 -run "^TestGenerateSynthResult$" .
go test -v -count=1 -run "^TestGenerateEinoResult$" .
go test -v -count=1 -run "^TestGenerateADKResult$" .
go test -v -count=1 -run "^TestGenerateGenkitResult$" .

# 3. 运行横向并发 Benchmark
go test -bench=BenchmarkAll -benchtime=1x .
```

## 结果文件与确定性

- 结果写入 `synth/bench/results/competitors-<name>.json`，字段顺序固定、无时间戳 / 主机名 / 随机 ID，可直接 diff。
- 数值随机器变化是预期行为；跨框架比较请使用同机同场景结果与派生比值。
- 普通 `go test -count=1` **不写任何文件**；只有设置 `SYNTH_BENCH_WRITE_RESULTS=1` 才会重新生成参考结果。
