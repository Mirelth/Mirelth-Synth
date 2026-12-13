# 竞品臂接入说明（Eino / ADK-Go / Genkit Go）

> 状态：**未接入**。当前只有 `synth` 臂可运行；三条竞品臂是 `UnavailableArm` 占位，
> 任何 `Run` 调用都会返回 `ErrNotApproved`。
>
> 原因：Eino、ADK-Go、Genkit Go 都不在 [AGENTS.md §2.1](../../../AGENTS.md) 的依赖白名单内，
> 接入须按 §2.2 走维护者审批。本目录的源码**不得** import 这些框架——否则默认构建
> 会因缺依赖失败，等于绕过白名单。`TestNoCompetitorFrameworkImports` 会在 CI 中
> 扫描本包 `.go` 文件并断言这一点；它用 `go/build.MatchFile` 按当前构建约束过滤，
> 因此按本文加 `//go:build bench_eino` 等文件后，默认构建测试仍保持绿色。

## 为什么只落地框架与 Synth 臂

- 本机无法访问 `proxy.golang.org`，`go get` 竞品框架必然失败。
- 白名单约束优先于跑分诉求：为对比而偷偷加 `require` 会破坏 §2.1，且让所有
  下游消费者被动拉入未审批依赖。
- 场景、指标与结果格式已与具体框架解耦，批准后每个竞品只需新增一个实现
  `Framework` 的文件，其余代码零改动。

## 统一的臂接口

```go
type Framework interface {
    Name() string
    Run(ctx context.Context, scenario Scenario) (Result, error)
}
```

`Scenario`（并发会话数、每会话轮次、固定 prompt）与 `Result`（见
`framework.go` 的 `Metrics`）是全部臂共用的唯一契约。竞品实现只需：

1. 用框架原生 API 构造等价场景：`ConcurrentSessions` 个独立会话并发运行，
   每个会话 `TurnsPerSession` 轮 ReAct（或框架等价物），模型侧接本地 Mock。
2. 填充同一组 `Metrics` 字段，口径不得改动；无法测量的字段写 `0` 并在
   `Notes` 里说明，禁止用不同口径冒充同一指标。
3. 结果写入 `synth/bench/results/competitors-<name>.json`，schema 与 Synth 臂一致。

## 三条竞品臂的接入规格

| 臂 | import 路径 | 构建标签（建议） | 需新增 require | 审批 |
|----|-------------|------------------|----------------|------|
| `eino` | `github.com/cloudwego/eino` | `bench_eino` | `github.com/cloudwego/eino <approved-version>` | AGENTS.md §2.2 |
| `adk-go` | `google.golang.org/adk` | `bench_adk` | `google.golang.org/adk <approved-version>` | AGENTS.md §2.2 |
| `genkit-go` | `github.com/firebase/genkit/go` | `bench_genkit` | `github.com/firebase/genkit/go <approved-version>` | AGENTS.md §2.2 |

同一份数据也由 `AdapterSpecs()` 以结构体形式提供，测试会校验每条规格都声明了
`§2.2` 审批要求。

## 批准后的落地步骤（以 Eino 为例）

1. 提交 PR，按 AGENTS.md §2.2 说明横向对比的硬性需求与使用边界，取得维护者书面批准。
2. 新增 `synth/bench/competitors/eino_arm.go`，首行构建约束：
   `//go:build bench_eino`。
3. 在 `go.mod` 增加 `require`，并同步 AGENTS.md §2.1 白名单条目与该依赖的允许范围。
4. 实现 `Framework`（模板见下），模型侧使用本包的 MockLLM 语义，禁止访问网络。
5. 在 `Builtin()` 中注册该臂（仅批准后），保持无 tag 构建不引入依赖。
6. 生成结果：`SYNTH_BENCH_WRITE_RESULTS=1 go test -tags bench_eino -run TestGenerateEinoResult ./bench/competitors/`。
7. 验证默认门仍通过：`CGO_ENABLED=0 go build ./...`、`go test -count=1 ./bench/competitors/...`。

### 实现模板（仅示例，当前仓库中不存在该文件）

```go
//go:build bench_eino

package competitors

import (
    "context"

    "github.com/cloudwego/eino"
)

type einoArm struct{}

func NewEinoArm() Framework { return &einoArm{} }

func (*einoArm) Name() string { return "eino" }

func (*einoArm) Run(ctx context.Context, sc Scenario) (Result, error) {
    // 按 Scenario 构造 N 个会话、每会话 T 轮，模型侧接本地 Mock，
    // 复用 measureWASMInstantiation / executableSize / peakRSS 等公共度量。
    // 返回 Result{Framework: "eino", Scenario: sc, Metrics: ..., Notes: ...}。
    panic("approved adapter not implemented")
}
```

## 结果文件与确定性

- 结果 JSON 固定字段顺序、无时间戳 / 主机名 / 随机 ID，可直接 diff。
- 数值随机器变化是预期行为；CI 只校验 schema 与场景（`TestCommittedReferenceResult`），
  不比较绝对数值。跨框架比较请用同机同场景的派生比值。
- 普通 `go test -count=1` **不写任何文件**；只有设置 `SYNTH_BENCH_WRITE_RESULTS=1`
  才会重新生成参考结果。
