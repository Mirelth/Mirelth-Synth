package runners

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/bench/competitors"
)

func allArms() []competitors.Framework {
	return []competitors.Framework{
		competitors.NewSynthFramework(),
		NewEinoFramework(),
		NewADKFramework(),
		NewGenkitFramework(),
	}
}

// TestAllCompetitorArmsSmoke 验证 Synth 与 3 条竞品臂在相同小场景下全部可运行、
// 结果结构合法且轮次对账一致。
func TestAllCompetitorArmsSmoke(t *testing.T) {
	scenario := competitors.Scenario{
		ConcurrentSessions: 8,
		TurnsPerSession:    2,
		Prompt:             "smoke",
	}
	ctx := context.Background()
	for _, arm := range allArms() {
		arm := arm
		t.Run(arm.Name(), func(t *testing.T) {
			res, err := competitors.Run(ctx, arm, scenario)
			if err != nil {
				t.Fatalf("%s 运行失败: %v", arm.Name(), err)
			}
			if res.Metrics.Sessions != 8 || res.Metrics.Turns != 16 {
				t.Fatalf("%s 计数异常: sessions=%d turns=%d", arm.Name(), res.Metrics.Sessions, res.Metrics.Turns)
			}
		})
	}
}

func generateResultForArm(t *testing.T, arm competitors.Framework, fileName string) {
	t.Helper()
	if os.Getenv("SYNTH_BENCH_WRITE_RESULTS") != "1" {
		t.Skip("设置 SYNTH_BENCH_WRITE_RESULTS=1 才生成参考结果")
	}
	res, err := competitors.Run(context.Background(), arm, competitors.ReferenceScenario())
	if err != nil {
		t.Fatalf("%s 生成结果失败: %v", arm.Name(), err)
	}
	outPath := filepath.Join("..", "..", "results", fileName)
	if err := competitors.WriteResult(outPath, res); err != nil {
		t.Fatalf("写入 %s 失败: %v", outPath, err)
	}
	t.Logf("已写入 %s: cold_start=%dus wall=%dus sps=%.2f per_turn=%dus rss=%d",
		outPath, res.Metrics.ColdStartUS, res.Metrics.WallTimeUS,
		res.Metrics.SessionsPerSecond, res.Metrics.ReActOverheadUSPerTurn, res.Metrics.PeakRSSBytes)
}

func TestGenerateSynthResult(t *testing.T) {
	generateResultForArm(t, competitors.NewSynthFramework(), "competitors-synth.json")
}

func TestGenerateEinoResult(t *testing.T) {
	generateResultForArm(t, NewEinoFramework(), "competitors-eino.json")
}

func TestGenerateADKResult(t *testing.T) {
	generateResultForArm(t, NewADKFramework(), "competitors-adk-go.json")
}

func TestGenerateGenkitResult(t *testing.T) {
	generateResultForArm(t, NewGenkitFramework(), "competitors-genkit-go.json")
}
