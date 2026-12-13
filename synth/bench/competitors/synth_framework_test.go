package competitors

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// referenceResultPath 是落盘参考结果的固定路径（相对本包目录）。
const referenceResultPath = "../results/competitors-synth.json"

// TestSynthArmSmoke 是确定性冒烟：小场景下会话数、轮数与结果结构必须自洽。
// 多跑一次并对比计数，确认 MockLLM 驱动没有随机性。
func TestSynthArmSmoke(t *testing.T) {
	scenario := Scenario{ConcurrentSessions: 8, TurnsPerSession: 2, Prompt: "smoke"}
	arm := NewSynthFramework()

	first, err := Run(context.Background(), arm, scenario)
	if err != nil {
		t.Fatalf("Synth 臂运行失败: %v", err)
	}
	if first.Metrics.Sessions != 8 {
		t.Fatalf("sessions=%d，期望 8", first.Metrics.Sessions)
	}
	if first.Metrics.Turns != 16 {
		t.Fatalf("turns_executed=%d，期望 16", first.Metrics.Turns)
	}
	if first.Metrics.WallTimeUS <= 0 || first.Metrics.BinaryBytes <= 0 || first.Metrics.PeakRSSBytes <= 0 {
		t.Fatalf("关键度量非正: %+v", first.Metrics)
	}
	if first.Metrics.WASMInstantiateUS <= 0 || first.Metrics.WASMInstantiateSamples != wasmSamples {
		t.Fatalf("WASM 度量异常: %+v", first.Metrics)
	}
	if len(first.Notes) == 0 {
		t.Fatal("结果缺少口径说明 notes")
	}
	if want := sessionsPerSecond(time.Duration(first.Metrics.WallTimeUS)*time.Microsecond, first.Metrics.Sessions); first.Metrics.SessionsPerSecond != want {
		t.Fatalf("sessions_per_second=%v 无法由 wall_time_us=%d 复算（期望 %v）",
			first.Metrics.SessionsPerSecond, first.Metrics.WallTimeUS, want)
	}

	// 观测值对账：CallTools 次数 = 会话数 × 轮数，工具调用次数 = 会话数 × (轮数-1)。
	_, stats, err := concurrentSessions(context.Background(), scenario)
	if err != nil {
		t.Fatalf("观测统计运行失败: %v", err)
	}
	if stats.Sessions != 8 {
		t.Fatalf("观测 sessions=%d，期望 8", stats.Sessions)
	}
	if wantCalls := 8 * 2; stats.Turns != wantCalls {
		t.Fatalf("CallTools 观测 %d 次，期望 %d（8 会话 × 2 轮）", stats.Turns, wantCalls)
	}
	if wantToolRounds := 8 * 1; stats.ToolCallRounds != wantToolRounds {
		t.Fatalf("工具调用观测 %d 次，期望 %d（8 会话 × 1 轮）", stats.ToolCallRounds, wantToolRounds)
	}

	second, err := Run(context.Background(), arm, scenario)
	if err != nil {
		t.Fatalf("第二次运行失败: %v", err)
	}
	if second.Metrics.Sessions != first.Metrics.Sessions || second.Metrics.Turns != first.Metrics.Turns {
		t.Fatalf("计数不稳定: 第一次 %d/%d，第二次 %d/%d",
			first.Metrics.Sessions, first.Metrics.Turns,
			second.Metrics.Sessions, second.Metrics.Turns)
	}
}

// TestCommittedReferenceResult 校验落盘参考结果的结构与场景与代码一致。
// 不比较机器相关数值，保证在任意 CI 机器上确定性通过。
func TestCommittedReferenceResult(t *testing.T) {
	result, err := ReadResult(referenceResultPath)
	if err != nil {
		t.Fatalf("读取参考结果失败（请先按 README 生成）: %v", err)
	}
	if result.Framework != "synth" {
		t.Fatalf("framework=%q，期望 synth", result.Framework)
	}
	if result.Metrics.WASMInstantiateSamples != wasmSamples {
		t.Fatalf("wasm_instantiate_samples=%d，期望 %d", result.Metrics.WASMInstantiateSamples, wasmSamples)
	}
	reference := ReferenceScenario()
	if result.Scenario != reference {
		t.Fatalf("场景与 ReferenceScenario 不一致: %+v != %+v", result.Scenario, reference)
	}
}

// TestGenerateReferenceResult 仅在显式设置 SYNTH_BENCH_WRITE_RESULTS=1 时
// 运行，用参考场景重新生成 results/competitors-synth.json。
// 默认 `go test -count=1` 不写任何文件，避免测试互相污染。
func TestGenerateReferenceResult(t *testing.T) {
	if os.Getenv("SYNTH_BENCH_WRITE_RESULTS") != "1" {
		t.Skip("设置 SYNTH_BENCH_WRITE_RESULTS=1 才生成参考结果（避免普通测试写盘）")
	}
	result, err := Run(context.Background(), NewSynthFramework(), ReferenceScenario())
	if err != nil {
		t.Fatalf("生成参考结果失败: %v", err)
	}
	path := filepath.Join("..", "results", "competitors-synth.json")
	if err := WriteResult(path, result); err != nil {
		t.Fatalf("写入参考结果失败: %v", err)
	}
	t.Logf("已写入 %s: sessions=%d turns=%d cold_start=%dus wall=%dus rss=%d bytes",
		path, result.Metrics.Sessions, result.Metrics.Turns,
		result.Metrics.ColdStartUS, result.Metrics.WallTimeUS, result.Metrics.PeakRSSBytes)
}
