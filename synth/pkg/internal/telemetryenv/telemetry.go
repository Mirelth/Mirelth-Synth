// Package telemetryenv 是 pkg 与 pkg/core 共用的 OTel 环境变量构造实现。
//
// 抽出的目的：让轻量 synth/pkg/core 也能导出 TelemetryFromEnv / WithTelemetry，
// 同时保持 synth/pkg 原有导出签名与行为不变。
package telemetryenv

import (
	"os"
	"strings"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/metrics"
	obsotel "github.com/Mirelth/Mirelth-Synth/v9/synth/internal/observability/export/otel"
)

// DefaultServiceVersion 是轻量入口（pkg/core）使用的服务版本占位。
// synth/pkg 会传入自身的 const Version，保持单一事实源。
const DefaultServiceVersion = "8.0.0"

// With 将 TelemetryProvider 的 Tracer 与 Metrics 一次性注入 Agent。
func With(tp *obsotel.TelemetryProvider) agent.Option {
	opts := []agent.Option{agent.WithTracer(tp.Tracer())}
	if tp.MetricsEnabled() {
		opts = append(opts, agent.WithMetrics(tp.Metrics()))
	}
	return func(c *agent.AgentConfig) {
		for _, o := range opts {
			o(c)
		}
	}
}

// FromEnv 从环境变量构造 TelemetryProvider；未配置时返回 (nil, false, nil)。
//
// 环境变量：
//
//	SYNTH_OTEL_ENABLED=1            显式启用
//	OTEL_EXPORTER_OTLP_ENDPOINT  导出端点（设置即视为启用，OpenTelemetry 标准变量）
//	OTEL_SERVICE_NAME            服务名（默认 synth）
//	OTEL_EXPORTER_OTLP_HEADERS   附加请求头，格式 key=value[,key2=value2]
//	SYNTH_OTEL_EXPORT_INTERVAL   周期导出间隔（time.ParseDuration，默认 30s）
//
// 返回的 Provider 含后台导出 goroutine，调用方必须在退出时调用 Shutdown()。
func FromEnv(serviceVersion string) (*obsotel.TelemetryProvider, bool, error) {
	endpoint := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	enabled := isEnvTruthy(os.Getenv("SYNTH_OTEL_ENABLED")) || endpoint != ""
	if !enabled {
		return nil, false, nil
	}

	serviceName := strings.TrimSpace(os.Getenv("OTEL_SERVICE_NAME"))
	if serviceName == "" {
		serviceName = "synth"
	}

	cfg := obsotel.TelemetryConfig{
		ServiceName:    serviceName,
		ServiceVersion: serviceVersion,
		OTLPEndpoint:   endpoint,
		OTLPHeaders:    ParseOTLPHeaders(os.Getenv("OTEL_EXPORTER_OTLP_HEADERS")),
		ExportInterval: 30 * time.Second,
		EnableTraces:   true,
		EnableMetrics:  true,
	}
	if raw := strings.TrimSpace(os.Getenv("SYNTH_OTEL_EXPORT_INTERVAL")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			cfg.ExportInterval = d
		}
	}

	tp, err := obsotel.NewTelemetryProvider(cfg, metrics.NewMetrics())
	if err != nil {
		return nil, false, err
	}
	return tp, true, nil
}

// isEnvTruthy 判定环境变量是否表示"开启"。
func isEnvTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// ParseOTLPHeaders 解析 "key=value,key2=value2" 形式的 OTLP 请求头。
func ParseOTLPHeaders(raw string) map[string]string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	out := make(map[string]string)
	for _, pair := range strings.Split(raw, ",") {
		kv := strings.SplitN(strings.TrimSpace(pair), "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.TrimSpace(kv[0])
		if k == "" {
			continue
		}
		out[k] = strings.TrimSpace(kv[1])
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
