package runners

import (
	"context"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/bench/competitors"
)

func BenchmarkAll_ConcurrentSessions(b *testing.B) {
	sc := competitors.ReferenceScenario()
	ctx := context.Background()

	b.Run("synth", func(b *testing.B) {
		arm := competitors.NewSynthFramework()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			res, err := arm.Run(ctx, sc)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(res.Metrics.SessionsPerSecond, "sessions/s")
		}
	})

	b.Run("eino", func(b *testing.B) {
		arm := NewEinoFramework()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			res, err := arm.Run(ctx, sc)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(res.Metrics.SessionsPerSecond, "sessions/s")
		}
	})

	b.Run("adk-go", func(b *testing.B) {
		arm := NewADKFramework()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			res, err := arm.Run(ctx, sc)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(res.Metrics.SessionsPerSecond, "sessions/s")
		}
	})

	b.Run("genkit-go", func(b *testing.B) {
		arm := NewGenkitFramework()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			res, err := arm.Run(ctx, sc)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(res.Metrics.SessionsPerSecond, "sessions/s")
		}
	})
}
