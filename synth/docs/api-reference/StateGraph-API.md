# StateGraph API 参考

> `package synth` — 有环状态图执行内核（静态边 + 条件边 + 条件扇出 + 循环 + 中断/检查点/Time-Travel）。
> 全部符号经 `synth/pkg/stategraph.go` re-export，实现位于 `internal/agent/stategraph`。
> **Stability: Experimental** — StateGraph 为 v8.x 新增，签名可能随使用反馈调整；底层 `CheckpointStore` 契约保持 Stable。

## 概览

```go
type StateGraph[S any] = stategraph.Graph[S]
type StateGraphNodeFunc[S any] = stategraph.NodeFunc[S]
type StateGraphRouter[S any] = stategraph.Router[S]
type StateGraphFanOutRouter[S any] = stategraph.FanOutRouter[S]
type StateGraphMergeFunc[S any] = stategraph.MergeFunc[S]
type StateGraphNodeResult[S any] = stategraph.NodeResult[S]

func NewStateGraph[S any](name string) *StateGraph[S]
func NewStateGraphInterrupt(reason, message string) *StateGraphInterrupt
```

`name` 会写入 checkpoint，`Resume` / `Fork` 时用于校验图身份。

## 构图 API

```go
func (g *Graph[S]) AddNode(name string, fn NodeFunc[S]) *Graph[S]
func (g *Graph[S]) SetEntry(name string) *Graph[S]
func (g *Graph[S]) AddEdge(from, to string) *Graph[S]
func (g *Graph[S]) AddConditionalEdge(from string, router Router[S], targets ...string) *Graph[S]
func (g *Graph[S]) AddConditionalFanOutEdge(from string, router FanOutRouter[S], targets ...string) *Graph[S]
func (g *Graph[S]) WithMerge(fn MergeFunc[S]) *Graph[S]
func (g *Graph[S]) WithMaxSteps(n int) *Graph[S]
func (g *Graph[S]) WithCheckpointStore(store persist.CheckpointStore) *Graph[S]
func (g *Graph[S]) WithStepCheckpoints(enabled bool) *Graph[S]
func (g *Graph[S]) WithOnInterrupt(fn func(PendingInterrupt)) *Graph[S]

func (g *Graph[S]) Validate() error
```

构建方法返回自身以支持链式声明；`Run` 之后图视为只读，可并发用于多个 run（每个 run 的状态互相隔离）。

节点签名：

```go
type NodeFunc[S any] func(ctx context.Context, state S) (S, error)
```

返回 `*Interrupt`（可直接返回或经 `fmt.Errorf("%w")` 包装）表示请求人工审批。

## 条件扇出（AddConditionalFanOutEdge / FanOutRouter）

条件边只返回**一个**目标；条件扇出返回**一组**目标，命中的目标在同一超步内**并发执行**：

```go
type FanOutRouter[S any] func(state S) []string

// 声明扇出边；targets 是允许的返回值集合（编译期校验）
func (g *Graph[S]) AddConditionalFanOutEdge(from string, router FanOutRouter[S], targets ...string) *Graph[S]

// 合并同一超步内并发分支的结果；branches 按节点名字典序排序，base 是超步开始前的状态
func (g *Graph[S]) WithMerge(fn MergeFunc[S]) *Graph[S]
type MergeFunc[S any] func(base S, branches []NodeResult[S]) (S, error)
```

**语义：**

- 路由器在源节点执行完成后调用；返回集合中每个目标进入下一超步，**同时命中即并发执行**。
- `branches` 按节点名字典序固定排序，`MergeFunc` 据此做确定性合并；`base` 是超步开始前的状态，分支状态通过 `NodeResult.State` 读取。
- 空切片 / `nil` 表示不产生后继，run 正常结束（可用于提前终止）；集合中的空字符串元素被忽略；重复目标去重。
- 返回值必须落在声明的 `targets` 集合内，否则运行期返回 `ErrRouterTargetUnknown`。
- **多目标必须配置 `WithMerge`**：编译期只能识别静态多出边（同一节点有 >1 条静态边或「静态边 + 条件边」）并返回 `ErrMergeRequired`；单条条件扇出边在编译期无法预知命中数，故在运行期命中多个目标时返回 `ErrMergeRequired`。
- 同一源节点只保留最后一次条件边声明，`AddConditionalEdge` 与 `AddConditionalFanOutEdge` 混用时后者（或最后一次调用）覆盖前者。
- `WithMaxSteps` 按**节点执行次数**计，含并发分支与重放。

**示例：按状态决定并发执行哪些分支**

```go
type researchState map[string]any

g := synth.NewStateGraph[researchState]("research").
    AddNode("plan", planNode).
    AddNode("web", webSearchNode).
    AddNode("kb", knowledgeBaseNode).
    AddNode("write", writeNode).
    SetEntry("plan").
    // 只有被 plan 标记的分支才会进入下一超步
    AddConditionalFanOutEdge("plan", func(s researchState) []string {
        var out []string
        if s["needWeb"] == true {
            out = append(out, "web")
        }
        if s["needKB"] == true {
            out = append(out, "kb")
        }
        return out
    }, "web", "kb").
    AddEdge("web", "write").
    AddEdge("kb", "write").
    WithMerge(func(base researchState, branches []synth.StateGraphNodeResult[researchState]) (researchState, error) {
        merged := researchState{}
        for k, v := range base {
            merged[k] = v
        }
        for _, branch := range branches { // 已按节点名字典序排序
            for k, v := range branch.State {
                if k != "needWeb" && k != "needKB" {
                    merged[k] = v
                }
            }
        }
        return merged, nil
    })
```

**校验错误：**

| 情况 | 错误 |
|------|------|
| `router` 为 `nil` | `ErrRouterNil` |
| 未声明任何 `targets` | `ErrConditionalNoTargets` |
| 声明的 `targets` 含不存在节点 | `ErrConditionalTargetMissing` |
| 运行期返回未声明目标 | `ErrRouterTargetUnknown` |
| 运行期命中多个目标但未 `WithMerge` | `ErrMergeRequired` |

**与静态并发扇出的区别：** 多条 `AddEdge` 从同一节点出发是**静态**扇出（永远并发）；`AddConditionalFanOutEdge` 是**动态**扇出（按状态决定本轮命中集合，决定权在路由器）。两者都需要 `WithMerge`。

## 执行、中断与检查点

```go
func (g *Graph[S]) Run(ctx context.Context, runID string, initial S) (*RunResult[S], error)
func (g *Graph[S]) Resume(ctx context.Context, checkpointID string, d Decision) (*RunResult[S], error)
func (g *Graph[S]) ResumeDecisions(ctx context.Context, checkpointID string, decisions []Decision) (*RunResult[S], error)
func (g *Graph[S]) Checkpoints(ctx context.Context, runID string) ([]CheckpointInfo, error)
func (g *Graph[S]) Fork(ctx context.Context, checkpointID, newRunID string) (*RunResult[S], error)
```

`RunResult[S]` 关键字段：

| 字段 | 说明 |
|------|------|
| `RunID` | 本次运行 ID |
| `Status` | `synth.StateGraphStatusRunning` / `Interrupted` / `Completed` |
| `State` | 结束时的状态快照 |
| `Steps` | 已执行的节点次数（含并发分支与重放） |
| `Executed` | 实际执行的节点名序列 |
| `Pending` | 待人工审批的中断列表（`Interrupted` 时非空） |
| `CheckpointID` | 最近一次落盘的 checkpoint ID |

- `WithCheckpointStore` 配置存储后，超步边界的 `running` 检查点默认开启；不配置存储却需要持久化（如命中中断）时返回 `ErrCheckpointStoreRequired`。
- 人工决定经 `Decision{Approved, Reason, Node, Input}` 传入；`Node` 为空时投递给该 checkpoint 的全部待审批节点。
- `WithStateGraphDecision` / `StateGraphDecisionFromContext` 在节点内读取本次决定；`StateGraphInterruptEvent` 把待审批中断转换为 AG-UI 事件帧，供 SSE 直接下发。

## 相关文档

- [Workflow API](Workflow-API.md) — 五种工作流统一经 StateGraph 执行内核，以及运行期约束（状态 JSON 可序列化、并行合并规则）
- [Orchestration API](Orchestration-API.md) — Pipeline / Handoff / DAG / GroupChat / Debate 等上层编排模式
