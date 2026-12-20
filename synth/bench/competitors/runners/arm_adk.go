package runners

import (
	"context"
	"fmt"
	"iter"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/bench/competitors"
	"google.golang.org/adk/agent"
	"google.golang.org/adk/agent/llmagent"
	"google.golang.org/adk/model"
	"google.golang.org/adk/runner"
	"google.golang.org/adk/session"
	"google.golang.org/adk/tool"
	"google.golang.org/adk/tool/functiontool"
	"google.golang.org/genai"
)

const adkVersion = "google.golang.org/adk@v1.11.0"

// ADKFramework 是 Google ADK-Go 臂：使用 llmagent + runner.Runner +
// session.InMemoryService，零延迟本地 Mock LLM，零网络。
type ADKFramework struct{}

// NewADKFramework 创建 ADK-Go 臂。
func NewADKFramework() *ADKFramework { return &ADKFramework{} }

// Name 返回臂名称。
func (*ADKFramework) Name() string { return "adk-go" }

// Run 执行冷启动、并发会话、每轮开销、体积与 RSS 采样。
func (a *ADKFramework) Run(ctx context.Context, scenario competitors.Scenario) (competitors.Result, error) {
	if err := scenario.Validate(); err != nil {
		return competitors.Result{}, err
	}

	coldStart, err := adkColdStart(ctx)
	if err != nil {
		return competitors.Result{}, err
	}
	wall, calls, toolRounds, err := adkConcurrentSessions(ctx, scenario)
	if err != nil {
		return competitors.Result{}, err
	}
	perTurn, err := adkReactOverheadPerTurn(ctx, scenario)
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
		Framework:     a.Name(),
		Scenario:      scenario,
		Metrics: competitors.Metrics{
			ColdStartUS:            competitors.USFloor1(coldStart),
			ColdStartScope:         "in-process: llmagent.New + runner.New -> 首个会话完成（1 轮，无预热）",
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
			fmt.Sprintf("ADK-Go 版本: %s；MockLLM 零延迟、零网络，仅测量框架调度、内存与体积。", adkVersion),
			"ADK-Go 无内置 WASM 沙箱，wasm_instantiate_us / wasm_instantiate_samples 记为 0。",
			fmt.Sprintf("turns_executed=%d（tool_rounds=%d），取自 MockLLM 原子观测计数器。", calls, toolRounds),
			"binary_bytes 为 runners 合编测试二进制大小；各框架独立静态二进制体积见基准报告中的 cmd/size-* 实测。",
		},
	}
	if err := result.Validate(); err != nil {
		return competitors.Result{}, err
	}
	return result, nil
}

func newADKRunner(turns int, mdl *adkMockLLM) (*runner.Runner, error) {
	noop, err := functiontool.New(functiontool.Config{
		Name:        competitors.BenchToolName,
		Description: "基准用零操作工具，恒定返回 ok",
	}, func(_ tool.Context, _ struct{}) (map[string]any, error) {
		return map[string]any{"status": "ok"}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("adk functiontool.New: %w", err)
	}

	ag, err := llmagent.New(llmagent.Config{
		Name:        "adk_bench_agent",
		Description: "基准测试 Agent",
		Instruction: benchSysPrompt,
		Model:       mdl,
		Tools:       []tool.Tool{noop},
	})
	if err != nil {
		return nil, fmt.Errorf("adk llmagent.New: %w", err)
	}

	return runner.New(runner.Config{
		AppName:           "competitors-bench",
		Agent:             ag,
		SessionService:    session.InMemoryService(),
		AutoCreateSession: true,
	})
}

func runADKOnce(ctx context.Context, r *runner.Runner, sessionID, prompt string) error {
	msg := genai.NewContentFromText(prompt, genai.RoleUser)
	for _, err := range r.Run(ctx, "bench-user", sessionID, msg, agent.RunConfig{}) {
		if err != nil {
			return err
		}
	}
	return nil
}

func adkColdStart(ctx context.Context) (time.Duration, error) {
	start := time.Now()
	r, err := newADKRunner(1, newADKMockLLM(1))
	if err != nil {
		return 0, err
	}
	if err := runADKOnce(ctx, r, "cold-start", "cold-start"); err != nil {
		return 0, fmt.Errorf("adk cold start Run: %w", err)
	}
	return time.Since(start), nil
}

func adkConcurrentSessions(ctx context.Context, scenario competitors.Scenario) (time.Duration, int, int, error) {
	mdl := newADKMockLLM(scenario.TurnsPerSession)
	r, err := newADKRunner(scenario.TurnsPerSession, mdl)
	if err != nil {
		return 0, 0, 0, err
	}

	var wg sync.WaitGroup
	errCh := make(chan error, scenario.ConcurrentSessions)
	start := time.Now()
	for i := 0; i < scenario.ConcurrentSessions; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if err := runADKOnce(ctx, r, fmt.Sprintf("session-%03d", idx), scenario.Prompt); err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	wall := time.Since(start)
	close(errCh)
	for err := range errCh {
		if err != nil {
			return 0, 0, 0, fmt.Errorf("adk concurrent session: %w", err)
		}
	}

	calls := int(mdl.calls.Load())
	toolRounds := int(mdl.toolRounds.Load())
	wantCalls := scenario.ConcurrentSessions * scenario.TurnsPerSession
	if calls != wantCalls {
		return 0, 0, 0, fmt.Errorf("adk calls=%d，期望 %d", calls, wantCalls)
	}
	wantToolRounds := scenario.ConcurrentSessions * (scenario.TurnsPerSession - 1)
	if toolRounds != wantToolRounds {
		return 0, 0, 0, fmt.Errorf("adk toolRounds=%d，期望 %d", toolRounds, wantToolRounds)
	}
	return wall, calls, toolRounds, nil
}

func adkReactOverheadPerTurn(ctx context.Context, scenario competitors.Scenario) (time.Duration, error) {
	start := time.Now()
	for i := 0; i < reactSamples; i++ {
		r, err := newADKRunner(scenario.TurnsPerSession, newADKMockLLM(scenario.TurnsPerSession))
		if err != nil {
			return 0, err
		}
		if err := runADKOnce(ctx, r, fmt.Sprintf("react-%03d", i), scenario.Prompt); err != nil {
			return 0, fmt.Errorf("adk react sample Run: %w", err)
		}
	}
	total := time.Since(start)
	return total / time.Duration(reactSamples*scenario.TurnsPerSession), nil
}

type adkMockLLM struct {
	targetTurns int
	calls       atomic.Int64
	toolRounds  atomic.Int64
}

func newADKMockLLM(turns int) *adkMockLLM {
	if turns <= 0 {
		turns = 1
	}
	return &adkMockLLM{targetTurns: turns}
}

func (*adkMockLLM) Name() string { return "adk-mock-llm" }

func (m *adkMockLLM) GenerateContent(_ context.Context, req *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		m.calls.Add(1)
		completed := 0
		for _, c := range req.Contents {
			if c == nil || c.Role != genai.RoleModel {
				continue
			}
			for _, p := range c.Parts {
				if p != nil && p.FunctionCall != nil {
					completed++
					break
				}
			}
		}
		if completed+1 >= m.targetTurns {
			yield(&model.LLMResponse{
				Content:      genai.NewContentFromText("done", genai.RoleModel),
				TurnComplete: true,
			}, nil)
			return
		}
		m.toolRounds.Add(1)
		yield(&model.LLMResponse{
			Content: &genai.Content{
				Role: genai.RoleModel,
				Parts: []*genai.Part{{
					FunctionCall: &genai.FunctionCall{
						ID:   "call-0",
						Name: competitors.BenchToolName,
						Args: map[string]any{},
					},
				}},
			},
			TurnComplete: true,
		}, nil)
	}
}
