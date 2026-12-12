# Agent API 参考

> `package agent` — Agent 类型与构造函数。

## 类型定义

### CapabilityAgent

```go
type CapabilityAgent struct {
    // 私有字段
}
```

`CapabilityAgent` 是 Agent 的推荐实现（v0.7.0 起），通过 Functional Options 注入能力。

### AgentConfig

`AgentConfig` 为分组结构（能力配置各自成组），日常使用推荐直接用 Functional Options：

```go
type AgentConfig struct {
    // 核心配置（必填）
    Name           string
    SystemPrompt   string
    Model          llm.Provider
    PromptTemplate *PromptTemplate

    // 标量配置
    MaxTurns    int     // 默认 50
    Temperature float64 // 默认 0.0
    SessionID   string

    // 能力分组
    Memory        MemoryConfig
    RAG           RAGConfig
    Observability ObservabilityConfig
    Resilience    ResilienceConfig
    Tools         ToolsConfig
    Learning      LearningConfig
    Cognition     CognitionConfig
    Autonomy      AutonomyConfig
    Skills        SkillsConfig
    Realtime      RealtimeConfig

    // 运行时辅助
    Lifecycle *Lifecycle
    Logger    *slog.Logger
}
```

### Message

```go
type Message struct {
    Role         Role                     `json:"role"`           // system / user / assistant / tool
    Content      string                   `json:"content"`
    ContentParts []multimodal.ContentPart `json:"content_parts,omitempty"`  // 多模态内容
    ToolCalls    []ToolCall               `json:"tool_calls,omitempty"`
    Metadata     Metadata                 `json:"metadata,omitempty"`
}
```

### Response

```go
type Response struct {
    RequestID string     `json:"request_id"`
    Content   string     `json:"content"`
    ToolCalls []ToolCall `json:"tool_calls,omitempty"`
    Usage     Usage      `json:"usage"`
    Metrics   Metrics    `json:"metrics"`
    Error     error      `json:"-"`
}
```

### Usage

```go
type Usage struct {
    PromptTokens     int `json:"prompt_tokens"`
    CompletionTokens int `json:"completion_tokens"`
    TotalTokens      int `json:"total_tokens"`
}
```

## Agent 接口

所有编排模式与 `Pool` 均面向该接口编程（`CapabilityAgent` 是其推荐实现）：

```go
type Agent interface {
    Run(ctx context.Context, input Message) (*Response, error)
    StreamRun(ctx context.Context, input Message) (<-chan StreamEvent, error)
    Stop()               // 停止当前运行，无返回值
    Stats() AgentStats   // 运行统计
    Name() string        // Agent 名称
}
```

## 流式运行

`StreamRun` 返回只读事件通道，流结束后由 Provider 关闭：

```go
ch, err := agent.StreamRun(ctx, input)
for event := range ch {
    switch event.Type {
    case synth.StreamEventThought:
        fmt.Print(event.Content)
    case synth.StreamEventToolCall:
        fmt.Printf("[工具调用] %v\n", event.Data)
    case synth.StreamEventComplete:
        fmt.Println("\n[完成]")
    }
}
```

> 需要统一消费 token / 工具 / 生命周期事件时，优先用 `agent.EventsSeq(ctx, msg)`（Go 1.23+ `iter.Seq2`，提前 break 会取消运行）。

## 构造函数

```go
// NewAgent 是创建 Agent 的推荐入口（v0.7.0 起）
// 只暴露核心字段，能力通过 Functional Options 注入
func NewAgent(name, systemPrompt string, model llm.Provider, opts ...Option) (*CapabilityAgent, error)
```

**常用 Option 函数：**

| Option | 说明 |
|--------|------|
| `WithMaxTurns(n int)` | 设置最大 ReAct 轮次 |
| `WithTemperature(t float64)` | 设置温度参数 |
| `WithMemory(m MemoryStore)` | 注入记忆后端（`MemoryStore` 接口：`Add` / `UpdateSummary`） |
| `WithToolkit(r *tools.Registry)` | 注入工具注册表 |
| `WithPromptTemplate(t *PromptTemplate)` | 自定义提示模板（`PromptTemplate` 为 `internal/agent/prompt` 的别名） |
| `WithCache(cache llm.LLMCache)` | 注入 LLM 缓存 |
| `WithHooks(h Hooks)` | 注入 Hook 管理器（`Hooks` 为 `internal/hooks` 的别名） |
| `WithInputGuard(g InputGuard)` | 注入输入端护栏，`InputGuard = func(content string) (sanitized string, blocked bool, err error)` |

## 方法

```go
// Run 同步执行 Agent，接收 Message 输入并返回 Response
func (c *CapabilityAgent) Run(ctx context.Context, input Message) (*Response, error)

// StreamRun 流式执行，返回 StreamEvent 只读通道（channel 在流结束后由 Provider 关闭）
func (c *CapabilityAgent) StreamRun(ctx context.Context, input Message) (<-chan StreamEvent, error)

// Stop 停止当前运行
func (c *CapabilityAgent) Stop()
```

## 示例

```go
agent, err := synth.NewAgent("my-agent", "你是助手", provider,
    synth.WithMaxTurns(10),
    synth.WithMemory(mem),
    synth.WithToolkit(registry),
)
if err != nil {
    log.Fatal(err)
}

resp, err := agent.Run(ctx, synth.UserMessage("今天北京天气？"))
fmt.Println(resp.Content)
```

## 相关类型

- `AgentStats`：运行统计（轮次、工具调用次数等；`internal/agent/types.go` 的别名）

## 错误处理

| 错误类型 | 说明 |
|----------|------|
| `ErrMaxTurnsExceeded` | 超过最大轮次 |

```go
resp, err := agent.Run(ctx, synth.UserMessage("..."))
if errors.Is(err, agent.ErrMaxTurnsExceeded) {
    fmt.Println("Agent 达到最大轮次限制")
}
```
