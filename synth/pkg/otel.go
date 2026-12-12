// Stability: 混合 —
//
//	Tracer 接口与 Noop 实现: Stable。
//	OTLP / Telemetry Provider / WithTelemetry / TelemetryFromEnv: Experimental。
//
// 接线状态（v7.4）：`TelemetryFromEnv()` 是该子集的**生产构造点**——
// `synth start` 生成的 quickstart 项目在启动时读取 OTEL_EXPORTER_OTLP_ENDPOINT /
// SYNTH_OTEL_ENABLED，构造 Provider 并经 `WithTelemetry` 注入 Agent，
// 打通「ReAct loop → LoggingTracer/Metrics → OTLP 导出」端到端链路。
// 端到端证据见 pkg/otel_env_test.go（httptest 收集 /v1/traces 与 /v1/metrics）。
package synth

import (
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent"
	obsotel "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/observability/export/otel"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/internal/telemetryenv"
)

// Tracer 追踪接口
type Tracer = agent.Tracer

// TracerDebug 追踪调试接口
type TracerDebug = agent.TracerDebug

// NoopTracer 空追踪实现
type NoopTracer = agent.NoopTracer

// NewNoopTracer 创建空追踪器
var NewNoopTracer = agent.NewNoopTracer

// OTLPConfig OTLP 导出配置
type OTLPConfig = obsotel.OTLPConfig

// OTLPExporter OTLP 导出器
type OTLPExporter = obsotel.OTLPExporter

// NewOTLPExporter 创建 OTLP 导出器
var NewOTLPExporter = obsotel.NewOTLPExporter

// TelemetryConfig 遥测 Provider 配置
type TelemetryConfig = obsotel.TelemetryConfig

// TelemetryProvider 遥测 Provider（traces + metrics）
type TelemetryProvider = obsotel.TelemetryProvider

// NewTelemetryProvider 创建遥测 Provider
var NewTelemetryProvider = obsotel.NewTelemetryProvider

// WithTelemetry 将 TelemetryProvider 的 Tracer 与 Metrics 一次性注入 Agent，
// 打通「ReAct loop → OTel」运行时接线：loop 产生 span 与指标，
// 由 provider 经 OTLPExporter 导出（周期或 ExportNow）。
//
// Stability: Experimental
func WithTelemetry(tp *obsotel.TelemetryProvider) agent.Option {
	return telemetryenv.With(tp)
}

// TelemetryFromEnv 从环境变量构造 TelemetryProvider（v7.4 端到端接线）。
//
// 未配置时返回 (nil, false, nil)——调用方应视为"不启用遥测"并跳过注入。
// 该函数是 WithTelemetry 的生产构造点：由生成的 quickstart 项目在启动时调用。
//
// 环境变量：
//
//	SYNTH_OTEL_ENABLED=1            显式启用
//	OTEL_EXPORTER_OTLP_ENDPOINT  导出端点（设置即视为启用，OpenTelemetry 标准变量）
//	OTEL_SERVICE_NAME            服务名（默认 synth）
//	OTEL_EXPORTER_OTLP_HEADERS   附加请求头，格式 key=value[,key2=value2]
//	SYNTH_OTEL_EXPORT_INTERVAL      周期导出间隔（time.ParseDuration，默认 30s）
//
// 返回的 Provider 含后台导出 goroutine，调用方必须在退出时调用 Shutdown()。
//
// Stability: Experimental
func TelemetryFromEnv() (*TelemetryProvider, bool, error) {
	return telemetryenv.FromEnv(Version)
}

// parseOTLPHeaders 保留为包内测试入口，实现委托给 telemetryenv。
func parseOTLPHeaders(raw string) map[string]string {
	return telemetryenv.ParseOTLPHeaders(raw)
}
