# Orchestration API 参考

> `package synth` — 多 Agent 编排模式。全部经 `synth/pkg` 别名暴露。

## Pipeline（管道）

顺序执行多个 Agent，前一个 Agent 的输出作为后一个的输入：

```go
func NewPipeline(steps ...PipelineStep) *Pipeline

type PipelineStep struct {
    Name      string
    Agent     Agent
    Input     string                                                    // 可选，覆盖该步输入
    Condition func(ctx context.Context, prevResult *StepResult) bool    // 可选，条件跳过
}

// 执行
func (p *Pipeline) Run(ctx context.Context, initialInput string) (*PipelineResult, error)
```

**示例：**

```go
pipeline := synth.NewPipeline(
    synth.PipelineStep{Name: "extract", Agent: extractAgent},
    synth.PipelineStep{Name: "transform", Agent: transformAgent},
    synth.PipelineStep{Name: "load", Agent: loadAgent},
)
result, err := pipeline.Run(ctx, rawData)
fmt.Println(result.Final)
```

## Handoff（交接）

按路由函数在多个 Agent 间动态交接：

```go
func NewHandoff(config HandoffConfig) *Handoff

type HandoffConfig struct {
    Agents      []Agent                                        // 参与交接的 Agent（按索引路由）
    Router      func(ctx context.Context, input string) int    // 返回下一个 Agent 的索引
    MaxHandoffs int                                            // 最大交接次数
}

func (h *Handoff) Run(ctx context.Context, input string) (*HandoffResult, error)
```

**示例：**

```go
handoff := synth.NewHandoff(synth.HandoffConfig{
    Agents: []synth.Agent{writerAgent, editorAgent, publisherAgent},
    Router: func(ctx context.Context, input string) int {
        // 按内容决定下一个 Agent；返回 -1 结束交接
        return 1
    },
    MaxHandoffs: 3,
})
result, err := handoff.Run(ctx, draftContent)
```

## DAG（有向无环图）

```go
func NewDAGBuilder(name string) *DAGBuilder

// 链式构建
func (b *DAGBuilder) Node(id string, handler NodeHandler) *DAGBuilder        // NodeHandler: func(ctx, input string) (string, error)
func (b *DAGBuilder) NodeWithAgent(id string, agent core.Agent) *DAGBuilder  // 直接挂 Agent
func (b *DAGBuilder) Edge(from, to string) *DAGBuilder
func (b *DAGBuilder) Build() (*DAGWorkflow, error)                           // 或 MustBuild()（panic on error）
```

**示例：**

```go
dag, err := synth.NewDAGBuilder("etl").
    Node("analyze", func(ctx context.Context, input string) (string, error) {
        resp, err := analyzeAgent.Run(ctx, synth.UserMessage(input))
        if err != nil {
            return "", err
        }
        return resp.Content, nil
    }).
    Node("report", reportHandler).
    Edge("analyze", "report").
    Build()
result, err := dag.Run(ctx, input)
```

## GroupChat（圆桌讨论）

```go
func NewGroupChat(cfg GroupChatConfig) (*GroupChat, error)

type GroupChatConfig struct {
    Agents        []Agent
    MaxRounds     int             // 最大讨论轮次
    SelectSpeaker SpeakerSelector // 发言人选择策略
    Bus           MessageBus      // 消息总线
}

func (g *GroupChat) Run(ctx context.Context, initialMessage Message) (*GroupChatResult, error)
func (g *GroupChat) RunConsensus(ctx context.Context, question Message) (*ConsensusResult, error)
```

**示例：**

```go
chat, err := synth.NewGroupChat(synth.GroupChatConfig{
    Agents:    []synth.Agent{analystAgent, skepticAgent},
    MaxRounds: 5,
})
result, err := chat.Run(ctx, synth.UserMessage("评估这个方案的可行性"))
```

## 错误处理

- Pipeline 步骤可配置 `Condition`（基于上一步结果决定是否执行/跳过）
- DAG 节点失败时内置重试，下游节点可以选择跳过或终止
- 超时控制通过 `context.Context` 传递

## 可观测性

编排器**当前没有专属 Prometheus 指标**（全仓不存在 `synth_orchestration_*`）。
观测能力来自 Agent 运行时指标（`synth/internal/metrics/metrics.go`）与审计/OTel 链路：

- `synth_llm_total_calls` / `synth_llm_total_errors` — LLM 调用数与错误数
- `synth_tool_total_calls` / `synth_tool_total_errors` — 工具调用数与错误数

编排结果（stage 输出、耗时、错误）由各编排器返回值携带；需要 stage 级指标时，在调用方基于
`PipelineResult` / `DAGResult` / `DebateResult` 自行埋点，不要引用不存在的指标名。

## Debate（辩论）

```go
func NewDebate(config DebateConfig) *Debate

type DebateConfig struct {
    MaxRounds int           `json:"max_rounds"` // 最大轮数（默认 3）
    Timeout   time.Duration `json:"timeout"`    // 总超时时间
}

func (d *Debate) AddDebater(debater Debater) error
func (d *Debate) Execute(ctx context.Context, topic string) (*DebateResult, error)
```

**示例：**

```go
debate := synth.NewDebate(synth.DebateConfig{MaxRounds: 3})
debate.AddDebater(proDebater)
debate.AddDebater(conDebater)
result, err := debate.Execute(ctx, "AI 是否应该拥有权利？")
```
