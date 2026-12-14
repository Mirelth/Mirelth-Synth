package runners

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/bench/competitors"
	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"
)

const genkitVersion = "github.com/firebase/genkit/go@v1.14.0"

// GenkitFramework 是 Firebase Genkit Go 臂：使用 genkit.Init + DefineModel +
// DefineTool + genkit.Generate，零延迟本地 Mock，零网络。
type GenkitFramework struct{}

// NewGenkitFramework 创建 Genkit Go 臂。
func NewGenkitFramework() *GenkitFramework { return &GenkitFramework{} }

// Name 返回臂名称。
func (*GenkitFramework) Name() string { return "genkit-go" }

// Run 执行冷启动、并发会话、每轮开销、体积与 RSS 采样。
func (g *GenkitFramework) Run(ctx context.Context, scenario competitors.Scenario) (competitors.Result, error) {
	if err := scenario.Validate(); err != nil {
		return competitors.Result{}, err
	}

	coldStart, err := genkitColdStart(ctx)
	if err != nil {
		return competitors.Result{}, err
	}
	wall, calls, toolRounds, err := genkitConcurrentSessions(ctx, scenario)
	if err != nil {
		return competitors.Result{}, err
	}
	perTurn, err := genkitReactOverheadPerTurn(ctx, scenario)
	if err != nil {
		return competitors.Result{}, err
	}
	binBytes, err := competitors.ExecutableSize()
	if err != nil {
		return competitors.Result{}, err
	}
	rssBytes, rssSource := competitors.PeakRSS()

	wallUS := competitors.USFloor1(wall)
	result := competitors.Result{
		SchemaVersion: competitors.SchemaVersion,
		Framework:     g.Name(),
		Scenario:      scenario,
		Metrics: competitors.Metrics{
			ColdStartUS:            competitors.USFloor1(coldStart),
			ColdStartScope:         "in-process: genkit.Init + DefineModel/Tool -> 首个会话完成（1 轮，无预热）",
			PeakRSSBytes:           rssBytes,
			RSSSource:              rssSource,
			ReActOverheadUSPerTurn: competitors.USFloor1(perTurn),
			WASMInstantiateUS:      0,
			WASMInstantiateSamples: 0,
			BinaryBytes:            binBytes,
			WallTimeUS:             wallUS,
			Sessions:               scenario.ConcurrentSessions,
			Turns:                  calls,
			SessionsPerSecond:      competitors.SessionsPerSecond(time.Duration(wallUS)*time.Microsecond, scenario.ConcurrentSessions),
		},
		Notes: []string{
			fmt.Sprintf("Genkit Go 版本: %s；MockModel 零延迟、零网络，仅测量框架调度、内存与体积。", genkitVersion),
			"Genkit Go 无内置 WASM 沙箱，wasm_instantiate_us / wasm_instantiate_samples 记为 0。",
			fmt.Sprintf("turns_executed=%d（tool_rounds=%d），取自 MockModel 原子观测计数器。", calls, toolRounds),
			"binary_bytes 为 runners 合编测试二进制大小；各框架独立静态二进制体积见基准报告中的 cmd/size-* 实测。",
		},
	}
	if err := result.Validate(); err != nil {
		return competitors.Result{}, err
	}
	return result, nil
}

type genkitMockState struct {
	targetTurns int
	calls       atomic.Int64
	toolRounds  atomic.Int64
}

func newGenkitRuntime(ctx context.Context, turns int) (*genkit.Genkit, ai.Model, ai.Tool, *genkitMockState) {
	if turns <= 0 {
		turns = 1
	}
	state := &genkitMockState{targetTurns: turns}
	gk := genkit.Init(ctx)

	mdl := genkit.DefineModel(gk, "mock/bench", &ai.ModelOptions{
		Supports: &ai.ModelSupports{
			Multiturn: true,
			Tools:     true,
		},
	}, func(_ context.Context, req *ai.ModelRequest, _ ai.ModelStreamCallback) (*ai.ModelResponse, error) {
		state.calls.Add(1)
		completed := 0
		for _, msg := range req.Messages {
			if msg == nil || msg.Role != ai.RoleModel {
				continue
			}
			for _, p := range msg.Content {
				if p != nil && p.IsToolRequest() {
					completed++
					break
				}
			}
		}
		if completed+1 >= state.targetTurns {
			return &ai.ModelResponse{
				Message:      ai.NewModelTextMessage("done"),
				FinishReason: ai.FinishReasonStop,
			}, nil
		}
		state.toolRounds.Add(1)
		return &ai.ModelResponse{
			Message: ai.NewModelMessage(ai.NewToolRequestPart(&ai.ToolRequest{
				Name:  competitors.BenchToolName,
				Ref:   "call-0",
				Input: map[string]any{},
			})),
			FinishReason: ai.FinishReasonStop,
		}, nil
	})

	noopTool := genkit.DefineTool(gk, competitors.BenchToolName, "基准用零操作工具，恒定返回 ok",
		func(_ *ai.ToolContext, _ struct{}) (string, error) {
			return "ok", nil
		},
	)

	return gk, mdl, noopTool, state
}

func genkitColdStart(ctx context.Context) (time.Duration, error) {
	start := time.Now()
	gk, mdl, noopTool, _ := newGenkitRuntime(ctx, 1)
	_, err := genkit.Generate(ctx, gk,
		ai.WithModel(mdl),
		ai.WithTools(noopTool),
		ai.WithSystem(benchSysPrompt),
		ai.WithPrompt("cold-start"),
		ai.WithMaxTurns(2),
	)
	elapsed := time.Since(start)
	if err != nil {
		return 0, fmt.Errorf("genkit cold start Generate: %w", err)
	}
	return elapsed, nil
}

func genkitConcurrentSessions(ctx context.Context, scenario competitors.Scenario) (time.Duration, int, int, error) {
	gk, mdl, noopTool, state := newGenkitRuntime(ctx, scenario.TurnsPerSession)

	var wg sync.WaitGroup
	errCh := make(chan error, scenario.ConcurrentSessions)
	start := time.Now()
	for i := 0; i < scenario.ConcurrentSessions; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := genkit.Generate(ctx, gk,
				ai.WithModel(mdl),
				ai.WithTools(noopTool),
				ai.WithSystem(benchSysPrompt),
				ai.WithPrompt(scenario.Prompt),
				ai.WithMaxTurns(scenario.TurnsPerSession+1),
			)
			if err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	wall := time.Since(start)
	close(errCh)
	for err := range errCh {
		if err != nil {
			return 0, 0, 0, fmt.Errorf("genkit concurrent session: %w", err)
		}
	}

	calls := int(state.calls.Load())
	toolRounds := int(state.toolRounds.Load())
	wantCalls := scenario.ConcurrentSessions * scenario.TurnsPerSession
	if calls != wantCalls {
		return 0, 0, 0, fmt.Errorf("genkit calls=%d，期望 %d", calls, wantCalls)
	}
	wantToolRounds := scenario.ConcurrentSessions * (scenario.TurnsPerSession - 1)
	if toolRounds != wantToolRounds {
		return 0, 0, 0, fmt.Errorf("genkit toolRounds=%d，期望 %d", toolRounds, wantToolRounds)
	}
	return wall, calls, toolRounds, nil
}

func genkitReactOverheadPerTurn(ctx context.Context, scenario competitors.Scenario) (time.Duration, error) {
	// 进程级初始化一次（与 Eino/ADK/Synth 对齐），避免将 50 次 genkit.Init 开销算入每轮 ReAct 开销。
	gk, mdl, noopTool, _ := newGenkitRuntime(ctx, scenario.TurnsPerSession)
	start := time.Now()
	for i := 0; i < reactSamples; i++ {
		if _, err := genkit.Generate(ctx, gk,
			ai.WithModel(mdl),
			ai.WithTools(noopTool),
			ai.WithSystem(benchSysPrompt),
			ai.WithPrompt(scenario.Prompt),
			ai.WithMaxTurns(scenario.TurnsPerSession+1),
		); err != nil {
			return 0, fmt.Errorf("genkit react sample Generate: %w", err)
		}
	}
	total := time.Since(start)
	return total / time.Duration(reactSamples*scenario.TurnsPerSession), nil
}
