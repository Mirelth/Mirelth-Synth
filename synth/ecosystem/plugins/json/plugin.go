package jsonplugin

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/tools"
	synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg"
)

// Plugin 是 JSON/CSV 数据处理插件，封装 tools.JSONTool 和 tools.CSVTool
type Plugin struct {
	jsonTool *tools.JSONTool
	csvTool  *tools.CSVTool
}

// New 创建新的 JSON 插件实例
func New() *Plugin {
	return &Plugin{
		jsonTool: tools.NewJSONTool(),
		csvTool:  tools.NewCSVTool(),
	}
}

// Name 返回插件名称
func (p *Plugin) Name() string { return "json" }

// Version 返回插件版本
func (p *Plugin) Version() string { return "0.1.0" }

// Tools 返回插件提供的工具列表（JSON 和 CSV 处理器）
func (p *Plugin) Tools() []synth.Tool {
	return []synth.Tool{p.jsonTool, p.csvTool}
}

// Init 初始化插件（JSON/CSV 工具无需额外配置）
func (p *Plugin) Init(config map[string]any) error { return nil }

// Close 关闭插件资源
func (p *Plugin) Close() error { return nil }
