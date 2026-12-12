# Workflow API 参考

> `package synth` — 工作流执行引擎 `WorkflowExecution`。本页覆盖构图、执行 API，以及五种工作流统一到 StateGraph 执行内核后新增的**运行期约束**。

## 概览

`WorkflowExecution` 支持五种工作流类型：

| 常量 | 值 | 说明 |
|------|-----|------|
| `synth.LinearWorkflow` | `linear` | 线性顺序执行 |
| `synth.ConditionalWorkflow` | `conditional` | 按条件选择转换 |
| `synth.LoopWorkflow` | `loop` | 循环执行，受 `MaxIterations` 限制 |
| `synth.ParallelForkJoinWf` | `parallel_fork_join` | 并行分叉、并发执行分支后合并 |
| `synth.StateMachineWf` | `state_machine` | 状态机，受 `MaxIterations` 限制 |

五种模式不再各走一条独立遍历器：`Execute` 先把 `WorkflowNode` / `Transition` 编译成一张 `stategraph.Graph`，再单次执行。公开 API 签名与结果字段保持不变，但状态图对状态表示提出了显式约束，见[运行期约束](#运行期约束)。

## 创建与配置

```go
func NewWorkflowExecution(config WorkflowConfig) *WorkflowExecution

type WorkflowConfig struct {
    Type          WorkflowType   // 五种类型之一
    Name          string
    Description   string
    MaxIterations int            // 默认 100（<=0 时取默认值）
    Timeout       time.Duration  // 默认 10 分钟（<=0 时取默认值）
    RetryPolicy   *WfRetryPolicy
    ErrorHandling ErrorHandling
    EnableLogging bool
    SaveSnapshot  bool
}

type ErrorHandling struct {
    OnError         string // "fail"（默认）/ "retry" / "skip" / "fallback"
    MaxRetries      int    // 默认 3
    FallbackStep    string
    ContinueOnError bool
}
```

## 构图 API

```go
func (w *WorkflowExecution) AddNode(node *WorkflowNode) error
func (w *WorkflowExecution) AddTransition(t *Transition) error
func (w *WorkflowExecution) SetStartNode(nodeID string) error
func (w *WorkflowExecution) SetVariable(key string, value any)
func (w *WorkflowExecution) GetVariable(key string) (any, bool)
func (w *WorkflowExecution) Execute(initialInput map[string]any) (*WorkflowResult, error)
func (w *WorkflowExecution) Export() ([]byte, error)
```

节点通过 `NodeConfig.CustomLogic` 注入业务逻辑；未设置时按 `Agent` 执行：

```go
type NodeConfig struct {
    PromptTemplate string
    Parameters     map[string]any
    Timeout        time.Duration
    RetryCount     int
    CustomLogic    func(ctx context.Context, input map[string]any) (map[string]any, error)
}
```

```go
wf := synth.NewWorkflowExecution(synth.WorkflowConfig{
    Type: synth.LinearWorkflow,
    Name: "greet",
})

_ = wf.AddNode(&synth.WorkflowNode{
    ID:   "greet",
    Name: "生成问候",
    Type: synth.TaskNode,
    Config: &synth.NodeConfig{
        CustomLogic: func(ctx context.Context, input map[string]any) (map[string]any, error) {
            name, _ := input["name"].(string)
            return map[string]any{"message": "hello, " + name}, nil
        },
    },
})
_ = wf.SetStartNode("greet")

result, err := wf.Execute(map[string]any{"name": "synth"})
```

## 运行期约束

### 状态必须 JSON 可序列化

StateGraph 在每次超步前用 JSON 往返复制状态，以隔离并发分支并支持 checkpoint。因此：

- `Execute` 的**初始输入**必须可 JSON 序列化；
- 每个节点的**输出**（`CustomLogic` 返回值）也必须可 JSON 序列化。

不满足时 `Execute` 返回包装 `ErrStateNotSerializable` 的错误，**不做静默降级**，`result.Status` 置为 `synth.WfStatusFailed`，同时 `result.Error` 保存该错误：

```text
workflow: state is not JSON-serializable: initial input: json: unsupported type: chan int
workflow: state is not JSON-serializable: node build output: json: unsupported type: func()
```

调用方可以按错误文本中的 `state is not JSON-serializable` 判定（该错误变量目前只在 `internal/agent/workflow` 包导出，`pkg` 层未 re-export）：

```go
result, err := wf.Execute(input)
if err != nil && strings.Contains(err.Error(), "state is not JSON-serializable") {
    log.Printf("工作流状态含不可序列化值: %v", err)
}
```

常见不可序列化值：`chan`、`func`、`complex`、含循环引用的结构、`NaN` / `±Inf` 浮点数。

### 数值与复合类型经 JSON 往返归一化

状态在进入每个节点前都会经过一次 JSON 序列化 / 反序列化，值会变为 JSON 原生类型：

| 输入类型 | 节点收到的类型 |
|----------|----------------|
| `int`、`int64`、`float32` | `float64` |
| `float64` | `float64` |
| 结构体（struct） | `map[string]any` |
| `[]T`（任意元素类型） | `[]any` |
| `nil` | `nil`（JSON `null`） |

因此 `CustomLogic`、`NodeCondition.CustomFunc` 以及基于 `Field` 的条件判断都不应依赖具体数值类型：

```go
// 不要这样写：int 经 JSON 往返后已是 float64，断言必然失败
count := input["count"].(int)

// 推荐：兼容 float64 与直接构造的整型状态
func asFloat64(v any) (float64, bool) {
    switch n := v.(type) {
    case float64:
        return n, true
    case int:
        return float64(n), true
    case int64:
        return float64(n), true
    default:
        return 0, false
    }
}
```

JSON 往返同样意味着：自定义结构体字段需要在下游按 `map[string]any` 读取；若下游需要原始具体类型，应在 `CustomLogic` 内自行重建或改为传递 JSON 原生表示。条件比较中的 `==` / `!=` 走字符串化比较（`3` 与 `3.0` 均格式化为 `3`），`>`、`<`、`>=`、`<=` 走数值转换，但自定义回调仍需按 `float64` 处理。

### 并行分支的合并与后继选择

`ParallelForkJoin` 的分叉节点映射为状态图的并发扇出，各分支并发执行：

- 分支节点的每个输出键写入合并状态时加前缀 `<分支节点ID>_<键>`；分支报错写入 `<分支节点ID>_error`。分支失败不会阻断工作流，错误以该键交给下游。
- 合并只做确定性键并集，结果与分支完成顺序无关。
- 分叉后的下游取「各分支转换目标的并集」，再按**字典序取第一个**（`sort.Strings` 后的首元素）作为唯一后继继续执行。原实现在该并集中随机取一个，现为确定性行为。
- 若并集中存在多个不同后继，只有一个会被执行。应把各分支的转换设计为汇合到同一节点，或保证多个候选后继语义等价。

并行拓扑的额外限制（编译阶段返回错误，消息含 `unsupported topology for stategraph compilation`）：

- 并行节点不能作为另一个并行分叉的分支；
- 同一节点不能同时属于两个并行分叉。

### 循环与状态机上限

`MaxIterations` 在循环与状态机模式下按**节点访问次数**计数（不是完整圈数）；默认 100。

**`LoopWorkflow`**：达到上限后循环**正常结束**，不返回错误：

- `result.Status == synth.WfStatusCompleted`，`Execute` 返回 `nil` error；
- `result.Metrics.Iterations` 记为上限值（例如 `MaxIterations: 4` 时为 `4`）；
- `result.Records` 最多包含上限次节点执行记录；
- `_iteration` 在每次节点执行后写入工作流变量，可在 `Execute` 结束后从 `result.Variables` 读取（值为最后一次执行的迭代序号）；节点执行期间的输入 `map` 不包含该键，执行期读取会滞后一次。

```go
wf := synth.NewWorkflowExecution(synth.WorkflowConfig{
    Type:          synth.LoopWorkflow,
    Name:          "spin",
    MaxIterations: 4,
})
// 自环节点执行 4 次后正常结束，Metrics.Iterations == 4
```

**`StateMachine`**：超过上限则视为可能的无限循环，返回错误并把状态置为 `failed`，错误消息形如 `state machine exceeded max iterations (2), possible infinite loop at state "s"`。这与循环模式的「到限即正常结束」语义不同。

顺序 / 条件模式若因转换形成环，由状态图的 max-steps 保护兜底；超限时返回错误（消息含 `max steps exceeded`），状态置为 `failed`。

## 结果与生命周期

```go
func (w *WorkflowExecution) Pause()
func (w *WorkflowExecution) Resume() error
func (w *WorkflowExecution) Cancel()
func (w *WorkflowExecution) GetStatus() WorkflowStatus
func (w *WorkflowExecution) GetResult() *WorkflowResult
func (w *WorkflowExecution) GetHistory() []*ExecutionRecord
func (w *WorkflowExecution) Events() <-chan *WorkflowEvent
```

`WorkflowResult` 关键字段：

| 字段 | 说明 |
|------|------|
| `Status` | `pending` / `running` / `paused` / `completed` / `failed` / `cancelled` |
| `Output` | 节点输出按 `<节点ID>_<键>` 汇总；配置了 `OutputMapping` 时按映射后的键汇总，原键同时保留（均不带节点前缀） |
| `Variables` | 执行结束时的工作流变量快照 |
| `Records` | 每个节点的执行记录（输入、输出、状态、耗时） |
| `Metrics` | `ExecutedNodes`、`FailedNodes`、`Iterations`、`BranchesTaken` 等 |
| `Error` | 工作流级错误（失败时） |
| `PathTaken` | 实际执行的节点 ID 序列 |

## 相关文档

- [Orchestration API](Orchestration-API.md) — Pipeline / Handoff / DAG / GroupChat / Debate 等上层编排模式
- [多 Agent 编排指南](../guides/多Agent编排.md)
