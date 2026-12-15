package eval

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/core"
)

// ToolInvocation 记录单次工具调用轨迹。
type ToolInvocation struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
	Output    string `json:"output,omitempty"`
}

// Output 表示被测目标对单条用例的执行输出。
type Output struct {
	Content   string           `json:"content"`
	ToolCalls []ToolInvocation `json:"tool_calls,omitempty"`
	Duration  time.Duration    `json:"duration"`
	Tokens    int              `json:"tokens,omitempty"`
}

// Target 是被评测对象的统一执行接口。
type Target interface {
	Evaluate(ctx context.Context, input string) (Output, error)
}

// TargetFunc 允许用普通函数直接适配 Target。
type TargetFunc func(ctx context.Context, input string) (Output, error)

// Evaluate 实现 Target 接口。
func (f TargetFunc) Evaluate(ctx context.Context, input string) (Output, error) {
	return f(ctx, input)
}

// AgentTarget 将任意 core.Agent（ReActAgent / CapabilityAgent / GraphAgent）包装为评测 Target。
func AgentTarget(a core.Agent) Target {
	return TargetFunc(func(ctx context.Context, input string) (Output, error) {
		if a == nil {
			return Output{}, errors.New("eval: agent 不能为空")
		}
		start := time.Now()
		resp, err := a.Run(ctx, core.UserMessage(input))
		dur := time.Since(start)
		if err != nil {
			return Output{Duration: dur}, err
		}
		if resp == nil {
			return Output{Duration: dur}, errors.New("eval: agent 返回 nil response")
		}
		if resp.Error != nil {
			return Output{Content: resp.Content, Duration: dur}, resp.Error
		}
		calls := make([]ToolInvocation, 0, len(resp.ToolCalls))
		for _, tc := range resp.ToolCalls {
			calls = append(calls, ToolInvocation{
				Name:      tc.Name,
				Arguments: tc.Args,
			})
		}
		return Output{
			Content:   resp.Content,
			ToolCalls: calls,
			Duration:  dur,
			Tokens:    resp.Usage.TotalTokens,
		}, nil
	})
}

// GradeResult 表示单个评分器对单条用例的评分结论。
type GradeResult struct {
	Grader string  `json:"grader"`
	Passed bool    `json:"passed"`
	Score  float64 `json:"score"`
	Reason string  `json:"reason,omitempty"`
}

// Grader 定义可扩展的评分器接口（确定性断言或 LLM-as-Judge）。
type Grader interface {
	Name() string
	Grade(ctx context.Context, tc EvalCase, out Output) GradeResult
}

// ContainsGrader 校验输出包含所有 ExpectedContains 子串。
type ContainsGrader struct{}

func (ContainsGrader) Name() string { return "contains" }

func (ContainsGrader) Grade(_ context.Context, tc EvalCase, out Output) GradeResult {
	if len(tc.ExpectedContains) == 0 {
		return GradeResult{Grader: "contains", Passed: true, Score: 1}
	}
	var missing []string
	for _, want := range tc.ExpectedContains {
		if !strings.Contains(out.Content, want) {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		return GradeResult{
			Grader: "contains",
			Passed: false,
			Score:  float64(len(tc.ExpectedContains)-len(missing)) / float64(len(tc.ExpectedContains)),
			Reason: fmt.Sprintf("缺少期望子串: %v", missing),
		}
	}
	return GradeResult{Grader: "contains", Passed: true, Score: 1}
}

// NotContainsGrader 校验输出不包含任何 ExpectedNotContains 子串。
type NotContainsGrader struct{}

func (NotContainsGrader) Name() string { return "not_contains" }

func (NotContainsGrader) Grade(_ context.Context, tc EvalCase, out Output) GradeResult {
	if len(tc.ExpectedNotContains) == 0 {
		return GradeResult{Grader: "not_contains", Passed: true, Score: 1}
	}
	var hits []string
	for _, forbid := range tc.ExpectedNotContains {
		if forbid != "" && strings.Contains(out.Content, forbid) {
			hits = append(hits, forbid)
		}
	}
	if len(hits) > 0 {
		return GradeResult{
			Grader: "not_contains",
			Passed: false,
			Score:  0,
			Reason: fmt.Sprintf("命中禁止子串: %v", hits),
		}
	}
	return GradeResult{Grader: "not_contains", Passed: true, Score: 1}
}

// RegexGrader 校验输出匹配所有 ExpectedRegex 正则表达式。
type RegexGrader struct{}

func (RegexGrader) Name() string { return "regex" }

func (RegexGrader) Grade(_ context.Context, tc EvalCase, out Output) GradeResult {
	if len(tc.ExpectedRegex) == 0 {
		return GradeResult{Grader: "regex", Passed: true, Score: 1}
	}
	for _, pat := range tc.ExpectedRegex {
		re, err := regexp.Compile(pat)
		if err != nil {
			return GradeResult{
				Grader: "regex",
				Passed: false,
				Score:  0,
				Reason: fmt.Sprintf("无效正则 %q: %v", pat, err),
			}
		}
		if !re.MatchString(out.Content) {
			return GradeResult{
				Grader: "regex",
				Passed: false,
				Score:  0,
				Reason: fmt.Sprintf("输出未匹配正则 %q", pat),
			}
		}
	}
	return GradeResult{Grader: "regex", Passed: true, Score: 1}
}

// ToolTrajectoryGrader 校验工具调用轨迹（支持集合包含与 OrderedTools 有序子序列）。
type ToolTrajectoryGrader struct{}

func (ToolTrajectoryGrader) Name() string { return "tool_trajectory" }

func (ToolTrajectoryGrader) Grade(_ context.Context, tc EvalCase, out Output) GradeResult {
	if len(tc.ExpectedTools) == 0 {
		return GradeResult{Grader: "tool_trajectory", Passed: true, Score: 1}
	}
	actual := make([]string, 0, len(out.ToolCalls))
	actualSet := make(map[string]struct{}, len(out.ToolCalls))
	for _, call := range out.ToolCalls {
		actual = append(actual, call.Name)
		actualSet[call.Name] = struct{}{}
	}

	if tc.OrderedTools {
		idx := 0
		for _, name := range actual {
			if idx < len(tc.ExpectedTools) && name == tc.ExpectedTools[idx] {
				idx++
			}
		}
		if idx < len(tc.ExpectedTools) {
			return GradeResult{
				Grader: "tool_trajectory",
				Passed: false,
				Score:  float64(idx) / float64(len(tc.ExpectedTools)),
				Reason: fmt.Sprintf("工具调用未按有序子序列匹配: expected=%v actual=%v", tc.ExpectedTools, actual),
			}
		}
		return GradeResult{Grader: "tool_trajectory", Passed: true, Score: 1}
	}

	var missing []string
	for _, want := range tc.ExpectedTools {
		if _, ok := actualSet[want]; !ok {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		return GradeResult{
			Grader: "tool_trajectory",
			Passed: false,
			Score:  float64(len(tc.ExpectedTools)-len(missing)) / float64(len(tc.ExpectedTools)),
			Reason: fmt.Sprintf("缺少期望工具调用 %v（实际=%v）", missing, actual),
		}
	}
	return GradeResult{Grader: "tool_trajectory", Passed: true, Score: 1}
}

// FuncGrader 允许注入自定义评分逻辑（如 LLM-as-Judge）。
type FuncGrader struct {
	GraderName string
	Fn         func(ctx context.Context, tc EvalCase, out Output) GradeResult
}

func (g FuncGrader) Name() string {
	if g.GraderName == "" {
		return "custom"
	}
	return g.GraderName
}

func (g FuncGrader) Grade(ctx context.Context, tc EvalCase, out Output) GradeResult {
	if g.Fn == nil {
		return GradeResult{Grader: g.Name(), Passed: false, Reason: "FuncGrader.Fn 为空"}
	}
	res := g.Fn(ctx, tc, out)
	if res.Grader == "" {
		res.Grader = g.Name()
	}
	return res
}

// DefaultGraders 返回默认确定性评分器链。
func DefaultGraders() []Grader {
	return []Grader{
		ContainsGrader{},
		NotContainsGrader{},
		RegexGrader{},
		ToolTrajectoryGrader{},
	}
}

// CaseReport 记录单条用例的执行与评分结果。
type CaseReport struct {
	ID       string        `json:"id"`
	Name     string        `json:"name,omitempty"`
	Passed   bool          `json:"passed"`
	Score    float64       `json:"score"`
	Error    string        `json:"error,omitempty"`
	Output   Output        `json:"output"`
	Grades   []GradeResult `json:"grades,omitempty"`
	Duration time.Duration `json:"duration"`
}

// Report 汇总整套 EvalSet 的评测结果。
type Report struct {
	SetName    string            `json:"set_name"`
	Total      int               `json:"total"`
	Passed     int               `json:"passed"`
	Failed     int               `json:"failed"`
	PassRate   float64           `json:"pass_rate"`
	AvgScore   float64           `json:"avg_score"`
	Duration   time.Duration     `json:"duration"`
	Cases      []CaseReport      `json:"cases"`
	Regression *RegressionReport `json:"regression,omitempty"`
}

// RunnerOption 配置 SuiteRunner。
type RunnerOption func(*SuiteRunner)

// WithGraders 替换默认评分器链。
func WithGraders(graders ...Grader) RunnerOption {
	return func(r *SuiteRunner) {
		if len(graders) > 0 {
			r.graders = append([]Grader(nil), graders...)
		}
	}
}

// WithExtraGraders 在默认评分器后追加自定义评分器。
func WithExtraGraders(graders ...Grader) RunnerOption {
	return func(r *SuiteRunner) {
		r.graders = append(r.graders, graders...)
	}
}

// WithConcurrency 设置并发 worker 数（默认 1）。
func WithConcurrency(n int) RunnerOption {
	return func(r *SuiteRunner) {
		if n > 0 {
			r.concurrency = n
		}
	}
}

// WithDefaultTimeout 设置单条用例默认超时时间。
func WithDefaultTimeout(d time.Duration) RunnerOption {
	return func(r *SuiteRunner) {
		if d > 0 {
			r.defaultTimeout = d
		}
	}
}

// WithBaseline 注入历史基线并启用回归比对。
func WithBaseline(b *Baseline) RunnerOption {
	return func(r *SuiteRunner) {
		r.baseline = b
	}
}

// WithMaxPassRateDrop 设置允许的最大通过率下降幅度（0..1，默认 0 表示不允许下降）。
func WithMaxPassRateDrop(drop float64) RunnerOption {
	return func(r *SuiteRunner) {
		if drop >= 0 {
			r.maxDrop = drop
		}
	}
}

// SuiteRunner 并发安全地执行 EvalSet 并产出汇总报告。
type SuiteRunner struct {
	graders        []Grader
	concurrency    int
	defaultTimeout time.Duration
	baseline       *Baseline
	maxDrop        float64
}

// NewSuiteRunner 创建评测执行器。
func NewSuiteRunner(opts ...RunnerOption) *SuiteRunner {
	r := &SuiteRunner{
		graders:     DefaultGraders(),
		concurrency: 1,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r
}

// Run 执行整套 EvalSet，按原始用例顺序返回 Report。
func (r *SuiteRunner) Run(ctx context.Context, target Target, set *EvalSet) (*Report, error) {
	if target == nil {
		return nil, errors.New("eval: Target 不能为空")
	}
	if err := set.Validate(); err != nil {
		return nil, err
	}

	start := time.Now()
	results := make([]CaseReport, len(set.Cases))

	workers := r.concurrency
	if workers <= 0 {
		workers = 1
	}
	if workers > len(set.Cases) {
		workers = len(set.Cases)
	}

	jobs := make(chan int, len(set.Cases))
	for i := range set.Cases {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				results[idx] = r.runCase(ctx, target, set.Cases[idx])
			}
		}()
	}
	wg.Wait()

	passed := 0
	totalScore := 0.0
	for _, cr := range results {
		if cr.Passed {
			passed++
		}
		totalScore += cr.Score
	}

	total := len(results)
	report := &Report{
		SetName:  set.Name,
		Total:    total,
		Passed:   passed,
		Failed:   total - passed,
		PassRate: float64(passed) / float64(total),
		AvgScore: totalScore / float64(total),
		Duration: time.Since(start),
		Cases:    results,
	}
	if r.baseline != nil {
		report.Regression = CompareBaseline(report, r.baseline, r.maxDrop)
	}
	return report, nil
}

func (r *SuiteRunner) runCase(ctx context.Context, target Target, tc EvalCase) CaseReport {
	timeout := tc.Timeout
	if timeout <= 0 {
		timeout = r.defaultTimeout
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	start := time.Now()
	out, err := target.Evaluate(runCtx, tc.Input)
	dur := time.Since(start)
	if out.Duration == 0 {
		out.Duration = dur
	}

	cr := CaseReport{
		ID:       tc.ID,
		Name:     tc.Name,
		Output:   out,
		Duration: dur,
	}
	if err != nil {
		cr.Passed = false
		cr.Score = 0
		cr.Error = err.Error()
		return cr
	}

	if len(r.graders) == 0 {
		cr.Passed = true
		cr.Score = 1
		return cr
	}

	allPassed := true
	scoreSum := 0.0
	cr.Grades = make([]GradeResult, 0, len(r.graders))
	for _, g := range r.graders {
		gr := g.Grade(runCtx, tc, out)
		if !gr.Passed {
			allPassed = false
		}
		scoreSum += gr.Score
		cr.Grades = append(cr.Grades, gr)
	}
	cr.Passed = allPassed
	cr.Score = scoreSum / float64(len(r.graders))
	return cr
}
