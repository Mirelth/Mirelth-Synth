package competitors

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/pool"
	"context"
	"fmt"
	"time"

	synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg"
)

const (
	// systemPrompt 是基准 Agent 的系统提示词（固定，避免提示词差异污染对比）。
	systemPrompt = "你是基准测试助手，按指令调用工具并收尾。"
	// wasmSamples 是 WASM 实例化延迟的采样次数。
	wasmSamples = 100
	// reactSamples 是 ReAct 每轮开销的采样运行次数；聚合多次运行再除以
	// 总轮数，避免 Windows 等平台低分辨率计时把单次运行抹成 0。
	reactSamples = 50
)

// SynthFramework 是 Synth 臂：只使用 pkg 公共 API 与内置 WASM 沙箱，
// MockLLM 驱动，零网络、零外部服务。
type SynthFramework struct{}

// NewSynthFramework 创建 Synth 臂。
func NewSynthFramework() *SynthFramework { return &SynthFramework{} }

// Name 返回臂名称。
func (*SynthFramework) Name() string { return "synth" }

// Run 依次测量冷启动、100 并发会话、ReAct 每轮开销、WASM 实例化延迟、
// 二进制体积与进程峰值 RSS，并返回固定字段顺序的结果。
func (s *SynthFramework) Run(ctx context.Context, scenario Scenario) (Result, error) {
	if err := scenario.Validate(); err != nil {
		return Result{}, err
	}

	coldStart, err := coldStart(ctx)
	if err != nil {
		return Result{}, err
	}
	wall, stats, err := concurrentSessions(ctx, scenario)
	if err != nil {
		return Result{}, err
	}
	perTurn, err := reactOverheadPerTurn(ctx, scenario)
	if err != nil {
		return Result{}, err
	}
	wasmAvg, err := measureWASMInstantiation(ctx, wasmSamples)
	if err != nil {
		return Result{}, err
	}
	binBytes, err := executableSize()
	if err != nil {
		return Result{}, err
	}
	rssBytes, rssSource := peakRSS()

	wallUS := usFloor1(wall)
	result := Result{
		SchemaVersion: SchemaVersion,
		Framework:     s.Name(),
		Scenario:      scenario,
		Metrics: Metrics{
			ColdStartUS:            usFloor1(coldStart),
			ColdStartScope:         ColdStartScope,
			PeakRSSBytes:           rssBytes,
			RSSSource:              rssSource,
			ReActOverheadUSPerTurn: usFloor1(perTurn),
			WASMInstantiateUS:      usFloor1(wasmAvg),
			WASMInstantiateSamples: wasmSamples,
			BinaryBytes:            binBytes,
			WallTimeUS:             wallUS,
			Sessions:               stats.Sessions,
			Turns:                  stats.Turns,
			// 由落盘的 wall_time_us 派生，保证读者可用 JSON 中的整数微秒复算。
			SessionsPerSecond: sessionsPerSecond(time.Duration(wallUS)*time.Microsecond, stats.Sessions),
		},
		Notes: synthNotes(),
	}
	if err := result.Validate(); err != nil {
		return Result{}, err
	}
	return result, nil
}

// coldStart 测量「NewPool -> 首个会话完成（1 轮，无预热）」的耗时。
func coldStart(ctx context.Context) (time.Duration, error) {
	start := time.Now()
	p := pool.NewPool(pool.PoolConfig{
		MaxConcurrency: 1,
		DefaultAgent: pool.ReActAgentConfig{
			SystemPrompt: systemPrompt,
			MaxTurns:     1,
		},
	})
	defer p.Close()
	p.SetModel(newMockLLM(1))
	p.SetToolkit(newBenchToolkit())

	results, err := p.Dispatch(ctx, []pool.TaskConfig{{
		ID:     "cold-start",
		Title:  "冷启动",
		Prompt: "cold-start",
	}})
	elapsed := time.Since(start)
	if err != nil {
		return 0, fmt.Errorf("cold start dispatch: %w", err)
	}
	if len(results) != 1 || results[0].Error != nil {
		return 0, fmt.Errorf("cold start 会话失败: %v", firstError(results))
	}
	return elapsed, nil
}

// sessionStats 是并发会话阶段的观测统计，用于把「轮数」从推导值变成
// 可与 MockLLM 调用计数对账的观测值。
type sessionStats struct {
	// Sessions 是完成的会话数。
	Sessions int
	// Turns 是 MockLLM 的 CallTools 观测调用总数（每个会话每轮一次）。
	Turns int
	// ToolCallRounds 是实际发起工具调用的次数（每会话 TurnsPerSession-1 次）。
	ToolCallRounds int
}

// concurrentSessions 运行 ConcurrentSessions 个并发会话，每会话
// TurnsPerSession 轮，返回墙钟耗时与观测统计。
//
// 统计来自共享 MockLLM 的原子计数器：每次 CallTools 计一次调用，
// 返回工具调用的那一次另计入 ToolCallRounds。计数与场景推导值不一致即报错，
// 避免「结果看起来对、实际少跑/多跑轮」。
func concurrentSessions(ctx context.Context, scenario Scenario) (time.Duration, sessionStats, error) {
	model := newMockLLM(scenario.TurnsPerSession)
	p := pool.NewPool(pool.PoolConfig{
		MaxConcurrency: scenario.ConcurrentSessions,
		DefaultAgent: pool.ReActAgentConfig{
			SystemPrompt: systemPrompt,
			MaxTurns:     scenario.TurnsPerSession,
		},
	})
	defer p.Close()
	p.SetModel(model)
	p.SetToolkit(newBenchToolkit())

	tasks := make([]pool.TaskConfig, scenario.ConcurrentSessions)
	for i := range tasks {
		id := fmt.Sprintf("session-%03d", i)
		tasks[i] = pool.TaskConfig{
			ID:        id,
			Title:     "并发会话",
			Prompt:    scenario.Prompt,
			SessionID: id,
		}
	}

	start := time.Now()
	results, err := p.Dispatch(ctx, tasks)
	wall := time.Since(start)
	if err != nil {
		return 0, sessionStats{}, fmt.Errorf("dispatch %d 会话: %w", len(tasks), err)
	}
	if len(results) != len(tasks) {
		return 0, sessionStats{}, fmt.Errorf("dispatch 返回 %d 个结果，期望 %d", len(results), len(tasks))
	}
	for _, r := range results {
		if r == nil || r.Error != nil {
			return 0, sessionStats{}, fmt.Errorf("会话失败: %v", firstError(results))
		}
	}

	stats := sessionStats{
		Sessions:       len(results),
		Turns:          int(model.CallToolsCount()),
		ToolCallRounds: int(model.ToolCallRounds()),
	}
	expectedCalls := stats.Sessions * scenario.TurnsPerSession
	if stats.Turns != expectedCalls {
		return 0, sessionStats{}, fmt.Errorf("MockLLM 调用 %d 次，期望 %d（%d 会话 × %d 轮）",
			stats.Turns, expectedCalls, stats.Sessions, scenario.TurnsPerSession)
	}
	expectedToolRounds := stats.Sessions * (scenario.TurnsPerSession - 1)
	if stats.ToolCallRounds != expectedToolRounds {
		return 0, sessionStats{}, fmt.Errorf("工具调用 %d 次，期望 %d（%d 会话 × %d 轮）",
			stats.ToolCallRounds, expectedToolRounds, stats.Sessions, scenario.TurnsPerSession-1)
	}
	return wall, stats, nil
}

// reactOverheadPerTurn 测量每轮 ReAct 调度开销：用全新 Agent 跑
// TurnsPerSession 轮，聚合 reactSamples 次运行后除以总轮数
// （构建 Agent 的成本按轮摊入，MockLLM 与工具均为零延迟）。
func reactOverheadPerTurn(ctx context.Context, scenario Scenario) (time.Duration, error) {
	start := time.Now()
	for i := 0; i < reactSamples; i++ {
		agent, err := synth.NewAgent(
			"react-overhead",
			systemPrompt,
			newMockLLM(scenario.TurnsPerSession),
			synth.WithMaxTurns(scenario.TurnsPerSession),
			synth.WithToolkit(newBenchToolkit()),
		)
		if err != nil {
			return 0, fmt.Errorf("创建 ReAct 基准 Agent: %w", err)
		}
		if _, err := agent.Run(ctx, synth.UserMessage(scenario.Prompt)); err != nil {
			return 0, fmt.Errorf("ReAct 基准运行: %w", err)
		}
	}
	total := time.Since(start)
	turns := reactSamples * scenario.TurnsPerSession
	return total / time.Duration(turns), nil
}

// firstError 返回结果集中第一个错误，全部成功时返回 nil。
func firstError(results []*pool.TaskResult) error {
	for _, r := range results {
		if r != nil && r.Error != nil {
			return r.Error
		}
	}
	return nil
}

// synthNotes 返回写进结果 JSON 的口径说明（固定顺序、无时间戳）。
func synthNotes() []string {
	return []string{
		"MockLLM 零延迟、零网络：本结果量的是框架开销、内存与体积，不代表真实模型推理性能。",
		"竞品臂（eino/adk-go/genkit-go）已接入独立子模块 synth/bench/competitors/runners/，主模块保持零竞品依赖。",
		"cold_start_us 为进程内近似（NewPool -> 首个会话完成）；进程级冷启动需外部 `time` 包装可执行文件。",
		"turns_executed 取 MockLLM 观测到的 CallTools 调用总数（= sessions × turns_per_session），非纯推导值；不一致时运行直接报错。",
		"耗时类字段（cold_start_us / react_overhead_us_per_turn / wall_time_us）统一取整数微秒；不足 1µs 记 1µs 地板值，避免把真实开销抹成 0。",
		"binary_bytes 为 go test 测试二进制大小；发布版 CLI 需单独构建后测量。",
		"wasm_instantiate_us 为已编译最小模块的匿名实例化 + 常量调用 + 关闭均值。",
		"跨框架比较应使用同机同场景的派生比值（如 sessions_per_second、us/session）；绝对值随 CPU/OS/Go 版本漂移。",
	}
}
