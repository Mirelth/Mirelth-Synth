package eval_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/core"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/lifecycle"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/eval"
)

type stubCoreAgent struct {
	name      string
	reply     string
	toolCalls []core.ToolCall
	tokens    int
	err       error
}

func (a *stubCoreAgent) Run(_ context.Context, input core.Message) (*core.Response, error) {
	if a.err != nil {
		return nil, a.err
	}
	return &core.Response{
		Content:   a.reply + " | input=" + input.Content,
		ToolCalls: a.toolCalls,
		Usage:     core.Usage{TotalTokens: a.tokens},
	}, nil
}

func (a *stubCoreAgent) StreamRun(_ context.Context, _ core.Message) (<-chan core.StreamEvent, error) {
	ch := make(chan core.StreamEvent)
	close(ch)
	return ch, nil
}

func (a *stubCoreAgent) Stop()                   {}
func (a *stubCoreAgent) Stats() core.AgentStats  { return core.AgentStats{Status: lifecycle.StatusIdle} }
func (a *stubCoreAgent) Name() string            { return a.name }

func TestLoadEvalSetFSAndValidate(t *testing.T) {
	fsys := fstest.MapFS{
		"evals/smoke.json": {
			Data: []byte(`{
				"name": "smoke",
				"min_pass_rate": 0.8,
				"cases": [
					{"id": "c1", "input": "hi", "expected_contains": ["hello"]},
					{"id": "c2", "input": "audit", "expected_tools": ["fs_read", "grep"], "ordered_tools": true}
				]
			}`),
		},
		"evals/invalid.json": {
			Data: []byte(`{"name": "bad", "cases": []}`),
		},
	}

	set, err := eval.LoadEvalSetFS(fsys, "evals/smoke.json")
	if err != nil {
		t.Fatalf("LoadEvalSetFS 失败: %v", err)
	}
	if set.Name != "smoke" || len(set.Cases) != 2 {
		t.Fatalf("解析结果不符合预期: %+v", set)
	}

	if _, err := eval.LoadEvalSetFS(fsys, "evals/invalid.json"); err == nil {
		t.Fatal("空 Cases 应返回校验错误")
	}
}

func TestBuiltInGraders(t *testing.T) {
	ctx := context.Background()
	tc := eval.EvalCase{
		ID:                  "g1",
		ExpectedContains:    []string{"CVE-2026", "remediation"},
		ExpectedNotContains: []string{"PANIC", "secret_key"},
		ExpectedRegex:       []string{`CVE-\d{4}`},
		ExpectedTools:       []string{"read_file", "grep"},
		OrderedTools:        true,
	}

	good := eval.Output{
		Content: "Found CVE-2026-0001; remediation: upgrade.",
		ToolCalls: []eval.ToolInvocation{
			{Name: "list_dir"},
			{Name: "read_file"},
			{Name: "grep"},
		},
	}
	for _, g := range eval.DefaultGraders() {
		if res := g.Grade(ctx, tc, good); !res.Passed {
			t.Errorf("正向输出在 %s 不应失败: %+v", g.Name(), res)
		}
	}

	badOrder := eval.Output{
		Content:   "Found CVE-2026-0001; remediation: ok",
		ToolCalls: []eval.ToolInvocation{{Name: "grep"}, {Name: "read_file"}},
	}
	if res := (eval.ToolTrajectoryGrader{}).Grade(ctx, tc, badOrder); res.Passed {
		t.Fatal("OrderedTools=true 时乱序工具调用应失败")
	}

	badForbid := eval.Output{Content: "CVE-2026 remediation leaked secret_key"}
	if res := (eval.NotContainsGrader{}).Grade(ctx, tc, badForbid); res.Passed {
		t.Fatal("命中 ExpectedNotContains 应失败")
	}
}

func TestSuiteRunnerConcurrencyTimeoutAndAgentTarget(t *testing.T) {
	var inFlight int32
	var maxInFlight int32

	target := eval.TargetFunc(func(ctx context.Context, input string) (eval.Output, error) {
		cur := atomic.AddInt32(&inFlight, 1)
		for {
			prev := atomic.LoadInt32(&maxInFlight)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxInFlight, prev, cur) {
				break
			}
		}
		defer atomic.AddInt32(&inFlight, -1)

		if input == "slow" {
			<-ctx.Done()
			return eval.Output{}, ctx.Err()
		}
		time.Sleep(15 * time.Millisecond)
		return eval.Output{Content: "ok:" + input}, nil
	})

	set := &eval.EvalSet{
		Name: "conc",
		Cases: []eval.EvalCase{
			{ID: "c1", Input: "a", ExpectedContains: []string{"ok:a"}},
			{ID: "c2", Input: "b", ExpectedContains: []string{"ok:b"}},
			{ID: "c3", Input: "slow", Timeout: 20 * time.Millisecond},
		},
	}

	runner := eval.NewSuiteRunner(eval.WithConcurrency(3))
	rep, err := runner.Run(context.Background(), target, set)
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if rep.Total != 3 || rep.Passed != 2 || rep.Failed != 1 {
		t.Fatalf("统计不符合预期: %+v", rep)
	}
	if rep.Cases[0].ID != "c1" || rep.Cases[1].ID != "c2" || rep.Cases[2].ID != "c3" {
		t.Fatalf("并发结果未按原用例顺序返回: %+v", rep.Cases)
	}
	if rep.Cases[2].Error == "" {
		t.Fatal("超时用例应记录 Error")
	}
	if atomic.LoadInt32(&maxInFlight) < 2 {
		t.Fatalf("期望并发执行 >=2，实际 maxInFlight=%d", maxInFlight)
	}

	// 验证 AgentTarget 适配 core.Agent
	ag := &stubCoreAgent{
		name:      "sec",
		reply:     "done",
		toolCalls: []core.ToolCall{{Name: "scan"}},
		tokens:    42,
	}
	agSet := &eval.EvalSet{
		Name:  "agent-target",
		Cases: []eval.EvalCase{{ID: "a1", Input: "ping", ExpectedContains: []string{"done", "ping"}, ExpectedTools: []string{"scan"}}},
	}
	eval.RunTest(t, eval.AgentTarget(ag), agSet)
}

func TestBaselineSaveLoadAndRegression(t *testing.T) {
	baseReport := &eval.Report{
		SetName:  "reg",
		Total:    2,
		Passed:   2,
		PassRate: 1.0,
		Cases: []eval.CaseReport{
			{ID: "c1", Passed: true},
			{ID: "c2", Passed: true},
		},
	}
	b := eval.BuildBaseline(baseReport)
	path := filepath.Join(t.TempDir(), "baseline.json")
	if err := eval.SaveBaseline(path, b); err != nil {
		t.Fatalf("SaveBaseline 失败: %v", err)
	}
	loaded, err := eval.LoadBaseline(path)
	if err != nil {
		t.Fatalf("LoadBaseline 失败: %v", err)
	}

	worse := &eval.Report{
		SetName:  "reg",
		Total:    2,
		Passed:   1,
		PassRate: 0.5,
		Cases: []eval.CaseReport{
			{ID: "c1", Passed: true},
			{ID: "c2", Passed: false},
		},
	}
	reg := eval.CompareBaseline(worse, loaded, 0)
	if !reg.Regressed || len(reg.RegressedCases) != 1 || reg.RegressedCases[0] != "c2" {
		t.Fatalf("应检测到 c2 回归: %+v", reg)
	}

	// FuncGrader 测试
	fg := eval.FuncGrader{
		GraderName: "judge",
		Fn: func(_ context.Context, _ eval.EvalCase, out eval.Output) eval.GradeResult {
			return eval.GradeResult{Passed: out.Tokens > 0, Score: 1}
		},
	}
	if res := fg.Grade(context.Background(), eval.EvalCase{ID: "x"}, eval.Output{Tokens: 10}); !res.Passed || res.Grader != "judge" {
		t.Fatalf("FuncGrader 结果异常: %+v", res)
	}

	// 错误分支
	if _, err := eval.AgentTarget(nil).Evaluate(context.Background(), "hi"); !errors.Is(err, err) || err == nil {
		t.Fatal("nil agent 应返回错误")
	}
}
