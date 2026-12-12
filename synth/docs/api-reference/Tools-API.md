# Tools API 参考

> `package tools` — Tool 接口与内置工具构造函数。

## Tool 接口

```go
type Tool interface {
    Name() string                           // 工具唯一名称
    Description() string                     // 工具描述（LLM 据此决定是否调用）
    Parameters() json.RawMessage             // 参数 JSON Schema
    Execute(ctx context.Context, args json.RawMessage) (*Result, error)
}

type Result struct {
    Content  string         `json:"content"`
    IsError  bool           `json:"is_error"`
    Metadata map[string]any `json:"metadata,omitempty"`
}
```

## 内置工具

| 工具 | 构造函数 | 说明 |
|------|----------|------|
| FileSystem | `NewFileSystem(rootDir string) (*FileSystem, error)` | 读写文件 |
| Shell | `NewShell()` | 执行 Shell 命令 |
| Web | `NewWeb()` | HTTP 请求 |
| HTTPClient | `NewHTTPClient()` | HTTP 客户端封装（插件版） |
| API | `NewAPI()` | REST API 调用 |
| Database | `NewDatabase(dbPath string, opts ...DatabaseOption) (*Database, error)` | SQL 查询 |
| CodeExecution | `NewCodeExecution()` | 沙箱代码执行 |
| Knowledge | `NewKnowledgeSearch(searcher KnowledgeSearcher)` | 知识检索 |

## 工具注册表

`internal/tools` 提供 `NewRegistry()`；经公共 API 暴露为 `synth.NewToolRegistry()`：

```go
type Registry struct{}

func NewRegistry() *Registry              // 公共入口：synth.NewToolRegistry()
func (r *Registry) Register(tool Tool) error
func (r *Registry) RegisterMultiple(tools ...Tool) error
func (r *Registry) Get(name string) (Tool, bool)
func (r *Registry) GetPermission(name string) (*Permission, bool)
func (r *Registry) RegisterPlugin(plugin ToolPlugin) error
```

## Executor

```go
type Executor struct{}

func NewExecutor(registry *Registry) *Executor
func NewExecutorWithConfig(registry *Registry, cfg ExecutorConfig) *Executor

func (e *Executor) Execute(ctx context.Context, tc *FunctionCall) (*Result, error)
func (e *Executor) ExecuteBatch(ctx context.Context, calls []*FunctionCall) ([]*Result, error)
```

**FunctionCall 结构：**

```go
type FunctionCall struct {
    ID        string `json:"id"`
    Name      string `json:"name"`
    Arguments string `json:"arguments"`  // JSON-encoded
}
```

## 权限

```go
type Permission struct {
    AllowedRoles        []string         `json:"allowed_roles,omitempty"`
    BlockedPaths        []string         `json:"blocked_paths,omitempty"`
    RequireConfirmation bool             `json:"require_confirmation,omitempty"`
    ConfirmFunc         ConfirmationFunc `json:"-"`
}

type ConfirmationFunc func(toolName string, args json.RawMessage) bool
```

## ScopePolicy

作用域权限策略接口，由 `Executor` 在工具执行前调用：

```go
type ScopePolicy interface {
    Allow(agentID, resource string) bool                       // 是否允许该 Agent 访问该资源
    Validate(agentScopes map[string][]string) error            // 校验一组 scope 配置是否合法
}

// 基于文件路径的权限策略：内部字段不导出，经构造器与访问器使用
type FileScopePolicy struct{ /* mu、agentScopes 等私有字段 */ }

func NewFileScopePolicy() *FileScopePolicy
func (p *FileScopePolicy) SetScope(agentID string, paths []string)
func (p *FileScopePolicy) GetScope(agentID string) []string
func (p *FileScopePolicy) RemoveScope(agentID string)
func (p *FileScopePolicy) ValidateCurrent() error
```

> 语义：未注册的 Agent、或已注册但 scope 为空的 Agent，`Allow` 一律返回 `false`（默认拒绝）；
> 作用域条目为 `/`（或 Windows 的 `\`）表示放行全部路径。
> 源码：`synth/internal/tools/scope.go`。

**执行流程：**

```
ToolCall → Executor.Execute()
    ↓
1. Registry.Get(name) 查找工具
2. ScopePolicy.Allow(agentID, resource) 权限检查
3. Permission.RequireConfirmation 确认检查
4. context.WithTimeout 设置超时
5. tool.Execute(ctx, args) 执行
6. 记录指标、返回 Result
```

## MCP 协议集成

### MCPClient

连接外部 MCP Server：

```go
func NewMCPClient(baseURL string) *MCPClient

func (c *MCPClient) Initialize(ctx context.Context) error
func (c *MCPClient) RegisterIntoRegistry(registry *Registry) error
```

**示例：**

```go
client := synth.NewMCPClient("http://localhost:3001/mcp")
client.Initialize(ctx)
client.RegisterIntoRegistry(toolRegistry)
```

### MCPRegistry

管理多个 MCP Server：

```go
func NewMCPRegistry() *MCPRegistry

func (r *MCPRegistry) Register(config MCPClientConfig)
func (r *MCPRegistry) StartAll(ctx context.Context) error
func (r *MCPRegistry) RegisterIntoRegistry(registry *Registry) error
```

**示例：**

```go
mcpReg := synth.NewMCPRegistry()
mcpReg.Register(synth.MCPClientConfig{
    Name:      "filesystem",
    Command:   "npx",
    Args:      []string{"@modelcontextprotocol/server-filesystem", "/tmp"},
    AutoStart: true,
})
mcpReg.StartAll(ctx)
mcpReg.RegisterIntoRegistry(toolRegistry)
```

## 插件系统

### ToolPlugin 接口

```go
type ToolPlugin interface {
    Name() string
    Version() string
    Tools() []Tool
    Init(config map[string]any) error
    Close() error
}
```

### PluginLoader

```go
func NewPluginLoader(registry *Registry) *PluginLoader

func (l *PluginLoader) Load(plugin ToolPlugin) error
func (l *PluginLoader) LoadWithConfig(plugin ToolPlugin, config map[string]any) error
```

**示例：**

```go
loader := synth.NewPluginLoader(registry)
loader.Load(jsonplugin.New())
loader.LoadWithConfig(kvplugin.New(), map[string]any{"db_path": "test.db"})
```

## 自定义工具

```go
type WeatherTool struct{}

func (t *WeatherTool) Name() string { return "get_weather" }
func (t *WeatherTool) Description() string { return "获取天气信息。参数：city (string)" }
func (t *WeatherTool) Parameters() json.RawMessage {
    return json.RawMessage(`{
        "type": "object",
        "properties": {
            "city": {"type": "string", "description": "城市名称"}
        },
        "required": ["city"]
    }`)
}
func (t *WeatherTool) Execute(ctx context.Context, args json.RawMessage) (*tools.Result, error) {
    var params struct{ City string `json:"city"` }
    if err := json.Unmarshal(args, &params); err != nil {
        return nil, err
    }
    return tools.NewResult(fmt.Sprintf("%s: 晴, 25°C", params.City)), nil
}
```

## 错误定义

```go
var (
    ErrInvalidConfig = errors.New("invalid configuration")
    ErrToolNotFound  = errors.New("tool not found")
    ErrToolExecution = errors.New("tool execution failed")
    ErrConfirmDenied = errors.New("tool confirmation denied")
)
```

## 官方插件

| 插件 | 分类 | 工具 | 说明 |
|------|------|------|------|
| http | network | `http_client` | HTTP 客户端封装 |
| sql | database | `sqlite_processor` | SQLite 数据处理 |
| git | vcs | `git_tool` | Git 版本控制 |
| json | data | `json_processor` + `csv_processor` | JSON/CSV 处理 |
| email | communication | `email_sender` | 邮件发送 |
| kv | database | `kv_store` | 键值存储 |

## 完整示例

=== "Go"

    ```go
    package main

    import (
        "context"
        "fmt"
        "log"
        "os"

        synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg"
    )

    func main() {
        // 创建工具注册表
        registry := synth.NewToolRegistry()

        // 注册自定义工具
        registry.Register(&WeatherTool{})

        // 创建 Agent
        provider, err := synth.NewOpenAIProvider(synth.Config{
            APIKey: os.Getenv("OPENAI_API_KEY"),
            Model:  "gpt-4o",
        })
        if err != nil {
            log.Fatal(err)
        }
        agent, _ := synth.NewAgent("tool-agent", "你是助手", provider,
            synth.WithMaxTurns(10),
            synth.WithToolkit(registry),
        )

        resp, err := agent.Run(context.Background(), synth.UserMessage("北京天气怎么样？"))
        if err != nil {
            log.Fatal(err)
        }
        fmt.Println(resp.Content)
    }
    ```
