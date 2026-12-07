// Package mcp 提供独立的 Model Context Protocol (MCP) 服务端暴露与底层协议实验实现
// （含 Server、Resources、Prompts、Notifications 等能力）。
//
// 职责边界说明：
//   - 主框架与 CLI（cmd/synth/mcp.go、pkg/tools.go）当前生产级 MCP 客户端与注册表
//     统一使用父包 internal/tools 顶层的 MCPProtocolClient、MCPRegistry 与 MCPToolAdapter。
//   - 本子包定位为独立 MCP Protocol Server 及底层协议扩展包，不替代父包的生产客户端路径。
package mcp
