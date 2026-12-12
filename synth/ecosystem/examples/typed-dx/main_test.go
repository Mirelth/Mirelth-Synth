package main

import (
	"context"
	"testing"
	"time"
)

// TestTypedDXExample 验证示例三件套端到端可运行且结果符合预期。
func TestTypedDXExample(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	report, forecast, err := run(ctx)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.City != "上海" || report.Temp != 26 {
		t.Errorf("WeatherReport = %+v, want {上海 26 ...}", report)
	}
	if forecast.City != "上海" || forecast.Temp != 27 {
		t.Errorf("Forecast = %+v, want {上海 27}", forecast)
	}
}
