package tools

// 本文件从 mcp.go 拆分而来，包含 MCPClient 的实现和工具适配器。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

type MCPClient struct {
	transport   mcpTransport
	serverInfo  *MCPServerInfo
	tools       []MCPToolDefinition
	mu          sync.RWMutex
	logger      *slog.Logger
	initialized bool
	toolPrefix  string // v3.9-4：工具名命名空间前缀，隔离多 server 同名工具
}

// resolveMCPCommand 解析 MCP 服务器启动命令。
// 主流 MCP server 多通过 `npx -y @modelcontextprotocol/server-xxx` 启动，
// 在 Windows 上 npx/npm 实为 .cmd 批处理，需显式补充扩展名才能被 exec 找到。
func resolveMCPCommand(command string) string {
	if command == "" {
		return command
	}
	// 已有扩展名或非裸命令名（含路径分隔符），保持不变
	lower := strings.ToLower(command)
	if strings.ContainsAny(command, `/\`) || strings.HasSuffix(lower, ".cmd") ||
		strings.HasSuffix(lower, ".exe") || strings.HasSuffix(lower, ".bat") {
		return command
	}
	// Windows 下为常见包管理器命令补充 .cmd 扩展名
	if runtime.GOOS == "windows" {
		switch lower {
		case "npx", "npm", "pnpm", "yarn", "bunx":
			if _, err := exec.LookPath(command + ".cmd"); err == nil {
				return command + ".cmd"
			}
			if _, err := exec.LookPath(command + ".exe"); err == nil {
				return command + ".exe"
			}
		}
	}
	return command
}

// SetToolPrefix 设置工具名命名空间前缀（v3.9-4）。
// 多个 MCP server 暴露同名工具（如 read_file / get_weather）时，
// 使用前缀 `<serverName>_<toolName>` 隔离，避免注册时互相覆盖。
func (c *MCPClient) SetToolPrefix(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.toolPrefix = strings.Trim(prefix, "_")
}

// NewMCPClient 创建 HTTP 模式 MCP 客户端
func NewMCPClient(baseURL string) *MCPClient {
	return &MCPClient{
		transport: newHTTPTransport(baseURL),
		logger:    slog.Default(),
	}
}

// NewMCPClientStdio 创建 stdio 模式 MCP 客户端（JSON-RPC over stdin/stdout）
func NewMCPClientStdio(stdin io.WriteCloser, stdout io.ReadCloser) *MCPClient {
	return &MCPClient{
		transport: newStdioTransport(stdin, stdout),
		logger:    slog.Default(),
	}
}

// Initialize 初始化 MCP 连接，获取服务端信息和tool列表
func (c *MCPClient) Initialize(ctx context.Context) error {
	// 1. 发送 initialize 请求
	initResp, err := c.sendRequest(ctx, "initialize", MCPInitializeRequest{
		ProtocolVersion: mcpProtocolVersion,
		Capabilities:    map[string]any{},
		ClientInfo:      MCPClientInfo{Name: "Synth", Version: "0.1.0"},
	})
	if err != nil {
		return fmt.Errorf("MCP initialize failed: %w", err)
	}

	// 解析服务端信息
	initData, ok := initResp.Result.(map[string]any)
	if ok {
		c.mu.Lock()
		c.serverInfo = &MCPServerInfo{}
		if si, ok := initData["serverInfo"].(map[string]any); ok {
			if n, ok := si["name"].(string); ok {
				c.serverInfo.Name = n
			}
			if v, ok := si["version"].(string); ok {
				c.serverInfo.Version = v
			}
		}
		c.mu.Unlock()
	}

	// 2. 发送 initialized 通知（无需响应）
	_ = c.sendNotification(ctx, "notifications/initialized", nil)

	// 3. 获取tool列表
	toolsResp, err := c.sendRequest(ctx, "tools/list", nil)
	if err != nil {
		return fmt.Errorf("MCP tools/list failed: %w", err)
	}

	toolsData, ok := toolsResp.Result.(map[string]any)
	if ok {
		if toolsRaw, ok := toolsData["tools"].([]any); ok {
			var tools []MCPToolDefinition
			for _, t := range toolsRaw {
				if tMap, ok := t.(map[string]any); ok {
					tool := MCPToolDefinition{}
					if n, ok := tMap["name"].(string); ok {
						tool.Name = n
					}
					if d, ok := tMap["description"].(string); ok {
						tool.Description = d
					}
					if s, ok := tMap["inputSchema"].(map[string]any); ok {
						tool.InputSchema = s
					}
					tools = append(tools, tool)
				}
			}
			c.mu.Lock()
			c.tools = tools
			c.initialized = true
			c.mu.Unlock()
		}
	}

	c.logger.Info("MCP 客户端初始化完成",
		"server", c.serverInfo.Name,
		"tools", len(c.tools),
	)
	return nil
}

// Tools 返回 MCP 服务器提供的tool列表
func (c *MCPClient) Tools() []MCPToolDefinition {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.tools
}

// CallTool 调用 MCP 服务器上的tool
func (c *MCPClient) CallTool(ctx context.Context, name string, args map[string]any) (*MCPToolCallResult, error) {
	resp, err := c.sendRequest(ctx, "tools/call", MCPToolCallRequest{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		return nil, err
	}

	result := &MCPToolCallResult{}
	if resp.Error != nil {
		result.IsError = true
		result.Content = []MCPContent{{Type: "text", Text: resp.Error.Message}}
		return result, fmt.Errorf("MCP tool error: %s", resp.Error.Message)
	}

	// 解析结果
	if resultMap, ok := resp.Result.(map[string]any); ok {
		if contentRaw, ok := resultMap["content"].([]any); ok {
			for _, c := range contentRaw {
				if cMap, ok := c.(map[string]any); ok {
					content := MCPContent{}
					if t, ok := cMap["type"].(string); ok {
						content.Type = t
					}
					if t, ok := cMap["text"].(string); ok {
						content.Text = t
					}
					result.Content = append(result.Content, content)
				}
			}
		}
		if isError, ok := resultMap["isError"].(bool); ok {
			result.IsError = isError
		}
	}

	return result, nil
}

// RegisterIntoRegistry 将 MCP tool注册到 Tool Registry
func (c *MCPClient) RegisterIntoRegistry(registry *Registry) error {
	c.mu.RLock()
	tools := c.tools
	prefix := c.toolPrefix
	c.mu.RUnlock()

	for _, mcpTool := range tools {
		tool := &mcpToolAdapter{
			client: c,
			def:    mcpTool,
			prefix: prefix,
		}
		if err := registry.Register(tool); err != nil {
			return fmt.Errorf("register MCP tool %q: %w", mcpTool.Name, err)
		}
	}
	c.logger.Info("MCP tool已注册到 Registry", "count", len(tools))
	return nil
}

// Close 关闭 MCP 客户端
func (c *MCPClient) Close() error {
	return c.transport.Close()
}

// ===== 内部方法 =====

func (c *MCPClient) sendRequest(ctx context.Context, method string, params any) (*MCPResponse, error) {
	req := MCPRequest{
		JSONRPC: "2.0",
		ID:      nextMCPID(),
		Method:  method,
		Params:  params,
	}

	resp, err := c.transport.SendRequest(ctx, &req)
	if err != nil {
		return nil, fmt.Errorf("MCP request %q failed: %w", method, err)
	}
	return resp, nil
}

func (c *MCPClient) sendNotification(ctx context.Context, method string, params any) error {
	req := MCPRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}

	return c.transport.SendNotification(ctx, &req)
}

// ===== MCP Tool Adapter =====

// mcpToolAdapter 将 MCP tool适配为 Tool 接口
type mcpToolAdapter struct {
	client *MCPClient
	def    MCPToolDefinition
	prefix string // v3.9-4：命名空间前缀，为空时保持向后兼容
}

func (t *mcpToolAdapter) Name() string {
	if t.prefix == "" {
		return t.def.Name
	}
	return t.prefix + "_" + t.def.Name
}

func (t *mcpToolAdapter) Description() string {
	return t.def.Description
}

func (t *mcpToolAdapter) Parameters() json.RawMessage {
	if t.def.InputSchema != nil {
		raw, _ := json.Marshal(t.def.InputSchema)
		return raw
	}
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (t *mcpToolAdapter) Execute(ctx context.Context, args json.RawMessage) (*Result, error) {
	var argsMap map[string]any
	if err := json.Unmarshal(args, &argsMap); err != nil {
		argsMap = make(map[string]any)
	}

	mcpResult, err := t.client.CallTool(ctx, t.def.Name, argsMap)
	if err != nil {
		return NewErrorResult(err.Error()), err
	}

	// 合并所有文本内容，并限制总大小
	var textParts []string
	totalLen := 0
	for _, content := range mcpResult.Content {
		if content.Type == "text" && content.Text != "" {
			text := content.Text
			remaining := mcpMaxToolResultLen - totalLen
			if remaining <= 0 {
				break
			}
			if len(text) > remaining {
				text = text[:remaining] + "\n... [MCP 结果已截断]"
			}
			textParts = append(textParts, text)
			totalLen += len(text)
		}
	}

	resultText := strings.Join(textParts, "\n")
	if mcpResult.IsError {
		return NewErrorResult(resultText), fmt.Errorf("MCP tool %q returned error", t.def.Name)
	}
	return NewResult(resultText), nil
}

