package core

import (
	obsotel "github.com/Mirelth/Mirelth-Synth/v9/synth/internal/observability/export/otel"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/internal/telemetryenv"
)

// TelemetryProvider 遥测 Provider（traces + metrics），与 synth/pkg 同源。
type TelemetryProvider = obsotel.TelemetryProvider

// TelemetryFromEnv 从环境变量构造 TelemetryProvider；未配置时返回 (nil, false, nil)。
// 与 synth/pkg.TelemetryFromEnv 行为一致，服务版本使用轻量入口默认值。
func TelemetryFromEnv() (*TelemetryProvider, bool, error) {
	return telemetryenv.FromEnv(telemetryenv.DefaultServiceVersion)
}

// WithTelemetry 将 TelemetryProvider 的 Tracer 与 Metrics 注入 Agent。
var WithTelemetry = telemetryenv.With
