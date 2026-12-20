// Stability: Stable — 工具系统核心接口、权限作用域与默认工具包（MCP/插件/扩展工具请直接引入 internal/tools 或对应子包）。
package synth

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/tools"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/tools/builtin"
)

type (
	Tool             = tools.Tool
	ToolResult       = tools.Result
	ToolRegistry     = tools.Registry
	ToolExecutor     = tools.Executor
	ToolPermission   = tools.Permission
	ToolFunctionCall = tools.FunctionCall
	ScopePolicy      = tools.ScopePolicy
	FileScopePolicy  = tools.FileScopePolicy
	ToolkitConfig    = builtin.ToolkitConfig
)

var (
	NewToolRegistry    = tools.NewRegistry
	NewToolExecutor    = tools.NewExecutor
	NewToolResult      = tools.NewResult
	NewToolErrorResult = tools.NewErrorResult
	NewFileScopePolicy = tools.NewFileScopePolicy
	DefaultToolkit     = builtin.DefaultToolkit
	MinimalToolkit     = builtin.MinimalToolkit
)
