// Package studio 导出 Synth 离线开发者 UI（DevUI）公共嵌入式 API。
//
// 外部 Go 应用可通过本包将自定义 Agent / StateGraph / WASM 插件目录 / Eval 回归报告
// 直接挂载到零 Node 单二进制 StudioHandler 上（不依赖 Node、npm 或外网 CDN）。
package studio

import (
	internalstudio "github.com/Mirelth/Mirelth-Synth/v9/synth/internal/studio"
)

type (
	StudioHandler = internalstudio.StudioHandler
	Option        = internalstudio.Option
	ServerConfig  = internalstudio.ServerConfig

	PlaygroundService     = internalstudio.PlaygroundService
	PlaygroundRunRequest  = internalstudio.PlaygroundRunRequest
	PlaygroundRunResponse = internalstudio.PlaygroundRunResponse
	PlaygroundTurn        = internalstudio.PlaygroundTurn
	PlaygroundToolCall    = internalstudio.PlaygroundToolCall

	GraphService       = internalstudio.GraphService
	GraphTopology      = internalstudio.GraphTopology
	GraphNode          = internalstudio.GraphNode
	GraphEdge          = internalstudio.GraphEdge
	CheckpointFork     = internalstudio.CheckpointFork
	GraphInterrupt     = internalstudio.GraphInterrupt
	GraphResumeRequest = internalstudio.GraphResumeRequest

	WasmPluginService = internalstudio.WasmPluginService
	WasmPluginsReport = internalstudio.WasmPluginsReport
	WasmPluginInfo    = internalstudio.WasmPluginInfo
	INV0Summary       = internalstudio.INV0Summary

	EvalService      = internalstudio.EvalService
	EvalRunsResponse = internalstudio.EvalRunsResponse
	EvalRunSummary   = internalstudio.EvalRunSummary
	EvalGraderStat   = internalstudio.EvalGraderStat
)

var (
	NewStudioHandler    = internalstudio.NewStudioHandler
	BuildDefaultHandler = internalstudio.BuildDefaultHandler

	WithPlayground  = internalstudio.WithPlayground
	WithGraph       = internalstudio.WithGraph
	WithWasmPlugins = internalstudio.WithWasmPlugins
	WithEval        = internalstudio.WithEval

	NewAgentPlaygroundAdapter = internalstudio.NewAgentPlaygroundAdapter
	NewCheckpointGraphAdapter = internalstudio.NewCheckpointGraphAdapter
	NewLocalWasmPluginAdapter = internalstudio.NewLocalWasmPluginAdapter
	NewDirEvalAdapter         = internalstudio.NewDirEvalAdapter

	ErrInterruptNotFound = internalstudio.ErrInterruptNotFound
	ErrInterruptResolved = internalstudio.ErrInterruptResolved
)
