package runners

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/bench/competitors"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/flow/agent/react"
	"github.com/cloudwego/eino/schema"
)

const (
	einoVersion    = "github.com/cloudwego/eino@v0.9.23"
	benchSysPrompt = "你是基准测试助手，按指令调用工具并收尾。"
	reactSamples   = 50
)

// EinoFramework 是 CloudWeGo Eino 臂：使用原生 react.Agent +
// ToolCallingChatModel + InvokableTool，零延迟本地 Mock，零网络。
type EinoFramework struct{}

// NewEinoFramework 创建 Eino 臂。
func NewEinoFramework() *EinoFramework { return &EinoFramework{} }

// Name 返回臂名称。
func (*EinoFramework) Name() string { return "eino" }

// Run 执行冷启动、并发会话、每轮 ReAct 开销、体积与 RSS 采样。
func (e *EinoFramework) Run(ctx context.Context, scenario competitors.Scenario) (competitors.Result, error) {
	if err := scenario.Validate(); err != nil {
		return competitors.Result{}, err
	}

	coldStart, err := einoColdStart(ctx)
	if err != nil {
		return competitors.Result{}, err
	}
	wall, calls, toolRounds, err := einoConcurrentSessions(ctx, scenario)
	if err != nil {
		return competitors.Result{}, err
	}
	perTurn, err := einoReactOverheadPerTurn(ctx, scenario)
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
		Framework:     e.Name(),
		Scenario:      scenario,
		Metrics: competitors.Metrics{
			ColdStartUS:            competitors.USFloor1(coldStart),
			ColdStartScope:         "in-process: react.NewAgent -> 首个会话完成（1 轮，无预热）",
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
			fmt.Sprintf("Eino 版本: %s；MockModel 零延迟、零网络，仅测量框架调度、内存与体积。", einoVersion),
			"Eino 无内置 WASM 沙箱，wasm_instantiate_us / wasm_instantiate_samples 记为 0。",
			fmt.Sprintf("turns_executed=%d（tool_rounds=%d），取自 MockChatModel 原子观测计数器。", calls, toolRounds),
			"binary_bytes 为 runners 合编测试二进制大小；各框架独立静态二进制体积见基准报告中的 cmd/size-* 实测。",
		},
	}
	if err := result.Validate(); err != nil {
		return competitors.Result{}, err
	}
	return result, nil
}

func newEinoAgent(ctx context.Context, turns int, mdl *einoMockModel) (*react.Agent, error) {
	return react.NewAgent(ctx, &react.AgentConfig{
		ToolCallingModel: mdl,
		ToolsConfig: compose.ToolsNodeConfig{
			Tools: []tool.BaseTool{einoNoopTool{}},
		},
		MaxStep: turns*2 + 2,
	})
}

func einoColdStart(ctx context.Context) (time.Duration, error) {
	start := time.Now()
	mdl := newEinoMockModel(1)
	ag, err := newEinoAgent(ctx, 1, mdl)
	if err != nil {
		return 0, fmt.Errorf("eino cold start NewAgent: %w", err)
	}
	_, err = ag.Generate(ctx, []*schema.Message{
		schema.SystemMessage(benchSysPrompt),
		schema.UserMessage("cold-start"),
	})
	elapsed := time.Since(start)
	if err != nil {
		return 0, fmt.Errorf("eino cold start Generate: %w", err)
	}
	return elapsed, nil
}

func einoConcurrentSessions(ctx context.Context, scenario competitors.Scenario) (time.Duration, int, int, error) {
	mdl := newEinoMockModel(scenario.TurnsPerSession)
	ag, err := newEinoAgent(ctx, scenario.TurnsPerSession, mdl)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("eino NewAgent: %w", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, scenario.ConcurrentSessions)
	start := time.Now()
	for i := 0; i < scenario.ConcurrentSessions; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := ag.Generate(ctx, []*schema.Message{
				schema.SystemMessage(benchSysPrompt),
				schema.UserMessage(scenario.Prompt),
			})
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
			return 0, 0, 0, fmt.Errorf("eino concurrent session: %w", err)
		}
	}

	calls := int(mdl.calls.Load())
	toolRounds := int(mdl.toolRounds.Load())
	wantCalls := scenario.ConcurrentSessions * scenario.TurnsPerSession
	if calls != wantCalls {
		return 0, 0, 0, fmt.Errorf("eino calls=%d，期望 %d", calls, wantCalls)
	}
	wantToolRounds := scenario.ConcurrentSessions * (scenario.TurnsPerSession - 1)
	if toolRounds != wantToolRounds {
		return 0, 0, 0, fmt.Errorf("eino toolRounds=%d，期望 %d", toolRounds, wantToolRounds)
	}
	return wall, calls, toolRounds, nil
}

func einoReactOverheadPerTurn(ctx context.Context, scenario competitors.Scenario) (time.Duration, error) {
	start := time.Now()
	for i := 0; i < reactSamples; i++ {
		mdl := newEinoMockModel(scenario.TurnsPerSession)
		ag, err := newEinoAgent(ctx, scenario.TurnsPerSession, mdl)
		if err != nil {
			return 0, fmt.Errorf("eino react sample NewAgent: %w", err)
		}
		if _, err := ag.Generate(ctx, []*schema.Message{
			schema.SystemMessage(benchSysPrompt),
			schema.UserMessage(scenario.Prompt),
		}); err != nil {
			return 0, fmt.Errorf("eino react sample Generate: %w", err)
		}
	}
	total := time.Since(start)
	return total / time.Duration(reactSamples*scenario.TurnsPerSession), nil
}

type einoMockModel struct {
	targetTurns int
	calls       atomic.Int64
	toolRounds  atomic.Int64
}

func newEinoMockModel(turns int) *einoMockModel {
	if turns <= 0 {
		turns = 1
	}
	return &einoMockModel{targetTurns: turns}
}

func (m *einoMockModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.calls.Add(1)
	completed := 0
	for _, msg := range input {
		if msg.Role == schema.Assistant && len(msg.ToolCalls) > 0 {
			completed++
		}
	}
	if completed+1 >= m.targetTurns {
		return schema.AssistantMessage("done", nil), nil
	}
	m.toolRounds.Add(1)
	return schema.AssistantMessage("", []schema.ToolCall{{
		ID:   "call-0",
		Type: "function",
		Function: schema.FunctionCall{
			Name:      competitors.BenchToolName,
			Arguments: "{}",
		},
	}}), nil
}

func (m *einoMockModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func (m *einoMockModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

type einoNoopTool struct{}

func (einoNoopTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: competitors.BenchToolName,
		Desc: "基准用零操作工具，恒定返回 ok",
	}, nil
}

func (einoNoopTool) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	return "ok", nil
}
