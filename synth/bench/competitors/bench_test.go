package competitors

import (
	"context"
	"testing"
)

// BenchmarkSynth_ReferenceScenario 基准：Synth 臂在参考场景（100 并发会话 ×
// 4 轮）下的端到端一次运行（含冷启动、WASM 与体积采样）。
//
// 复现：go test -bench=BenchmarkSynth_ReferenceScenario -benchtime=1x ./bench/competitors/
func BenchmarkSynth_ReferenceScenario(b *testing.B) {
	arm := NewSynthFramework()
	scenario := ReferenceScenario()
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := arm.Run(ctx, scenario); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSynth_ConcurrentSessions 基准：仅测 100 并发会话本体（不含冷启动
// 与 WASM 采样），报告 sessions/s。
func BenchmarkSynth_ConcurrentSessions(b *testing.B) {
	scenario := ReferenceScenario()
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		wall, stats, err := concurrentSessions(ctx, scenario)
		if err != nil {
			b.Fatal(err)
		}
		if stats.Sessions != scenario.ConcurrentSessions || stats.Turns != stats.Sessions*scenario.TurnsPerSession {
			b.Fatalf("会话/轮数不符: sessions=%d turns=%d", stats.Sessions, stats.Turns)
		}
		if wall <= 0 {
			b.Fatal("墙钟耗时非正")
		}
		b.ReportMetric(float64(stats.Sessions)/wall.Seconds(), "sessions/s")
	}
}

// BenchmarkSynth_ReActPerTurn 基准：单 Agent 每轮 ReAct 调度开销
// （MockLLM 零延迟 + 零操作工具）。
func BenchmarkSynth_ReActPerTurn(b *testing.B) {
	scenario := ReferenceScenario()
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		perTurn, err := reactOverheadPerTurn(ctx, scenario)
		if err != nil {
			b.Fatal(err)
		}
		if perTurn <= 0 {
			b.Fatal("每轮开销非正")
		}
		b.ReportMetric(float64(perTurn.Nanoseconds()), "ns/turn")
	}
}

// BenchmarkWASM_Instantiate 基准：已编译最小模块的匿名实例化 + 调用 + 关闭。
func BenchmarkWASM_Instantiate(b *testing.B) {
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		avg, err := measureWASMInstantiation(ctx, wasmSamples)
		if err != nil {
			b.Fatal(err)
		}
		if avg <= 0 {
			b.Fatal("WASM 平均耗时非正")
		}
	}
}

// BenchmarkResult_Marshal 基准：结果 JSON 序列化（固定字段顺序）。
func BenchmarkResult_Marshal(b *testing.B) {
	result, err := Run(context.Background(), NewSynthFramework(), Scenario{
		ConcurrentSessions: 2,
		TurnsPerSession:    1,
		Prompt:             "marshal",
	})
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := MarshalResult(result); err != nil {
			b.Fatal(err)
		}
	}
}
