package synth_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/testutil"
)

// ===== NewTypedTool =====

type tdxWeatherArgs struct {
	City string `json:"city" jsonschema:"description=城市名称"`
	Days int    `json:"days,omitempty" jsonschema:"minimum=1,maximum=7"`
}

type tdxWeatherOut struct {
	City string  `json:"city"`
	Temp float64 `json:"temp"`
}

// TestNewTypedTool_GeneratesSchema 验证 struct tag 自动生成 JSON Schema。
func TestNewTypedTool_GeneratesSchema(t *testing.T) {
	tool := synth.NewTypedTool("weather", "查询城市天气",
		func(_ context.Context, in tdxWeatherArgs) (tdxWeatherOut, error) {
			return tdxWeatherOut{City: in.City, Temp: 20}, nil
		})

	if tool.Name() != "weather" {
		t.Errorf("Name() = %q, want weather", tool.Name())
	}
	if tool.Description() != "查询城市天气" {
		t.Errorf("Description() = %q", tool.Description())
	}

	var schema struct {
		Type       string                    `json:"type"`
		Properties map[string]map[string]any `json:"properties"`
		Required   []string                  `json:"required"`
	}
	if err := json.Unmarshal(tool.Parameters(), &schema); err != nil {
		t.Fatalf("Parameters() 不是合法 JSON: %v", err)
	}
	if schema.Type != "object" {
		t.Errorf("schema.type = %q, want object", schema.Type)
	}
	if got := schema.Properties["city"]["type"]; got != "string" {
		t.Errorf("city.type = %v, want string", got)
	}
	if got := schema.Properties["city"]["description"]; got != "城市名称" {
		t.Errorf("city.description = %v, want 城市名称", got)
	}
	if got := schema.Properties["days"]["type"]; got != "integer" {
		t.Errorf("days.type = %v, want integer", got)
	}
	if got := schema.Properties["days"]["minimum"]; got != float64(1) {
		t.Errorf("days.minimum = %v, want 1", got)
	}
	// city 无 omitempty → required；days 有 omitempty → 非必填
	if len(schema.Required) != 1 || schema.Required[0] != "city" {
		t.Errorf("required = %v, want [city]", schema.Required)
	}
}

// TestNewTypedTool_ExecuteStrongTyped 验证入参反序列化与强类型输出。
func TestNewTypedTool_ExecuteStrongTyped(t *testing.T) {
	var got tdxWeatherArgs
	tool := synth.NewTypedTool("weather", "查询城市天气",
		func(_ context.Context, in tdxWeatherArgs) (tdxWeatherOut, error) {
			got = in
			return tdxWeatherOut{City: in.City, Temp: 23.5}, nil
		})

	res, err := tool.Execute(context.Background(), json.RawMessage(`{"city":"上海","days":3}`))
	if err != nil {
		t.Fatalf("Execute 返回错误: %v", err)
	}
	if res.IsError {
		t.Fatalf("Execute 返回错误结果: %s", res.Content)
	}
	if got.City != "上海" || got.Days != 3 {
		t.Errorf("fn 收到 %+v, want {上海 3}", got)
	}

	var out tdxWeatherOut
	if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
		t.Fatalf("输出不是合法 JSON: %v (%s)", err, res.Content)
	}
	if out.City != "上海" || out.Temp != 23.5 {
		t.Errorf("输出 = %+v, want {上海 23.5}", out)
	}
}

// TestNewTypedTool_InvalidArgs 验证非法入参不触发业务函数并返回错误结果。
func TestNewTypedTool_InvalidArgs(t *testing.T) {
	called := false
	tool := synth.NewTypedTool("weather", "查询城市天气",
		func(_ context.Context, in tdxWeatherArgs) (tdxWeatherOut, error) {
			called = true
			return tdxWeatherOut{}, nil
		})

	cases := map[string]string{
		"invalid json":     `{"city":`,
		"wrong type":       `{"city":123}`,
		"missing required": `{"days":2}`,
		"below minimum":    `{"city":"上海","days":0}`,
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			called = false
			res, err := tool.Execute(context.Background(), json.RawMessage(args))
			if err != nil {
				t.Fatalf("Execute 返回 transport 错误: %v", err)
			}
			if res == nil || !res.IsError {
				t.Fatalf("期望错误结果，got %+v", res)
			}
			if called {
				t.Error("非法入参不应触发业务函数")
			}
		})
	}
}

// TestNewTypedTool_FnError 验证业务函数错误转换为工具错误结果。
func TestNewTypedTool_FnError(t *testing.T) {
	tool := synth.NewTypedTool("boom", "总是失败",
		func(_ context.Context, in tdxWeatherArgs) (tdxWeatherOut, error) {
			return tdxWeatherOut{}, errors.New("上游服务不可用")
		})

	res, err := tool.Execute(context.Background(), json.RawMessage(`{"city":"上海"}`))
	if err != nil {
		t.Fatalf("Execute 返回 transport 错误: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Content, "上游服务不可用") {
		t.Errorf("期望包含业务错误的错误结果，got %+v", res)
	}
}

// TestNewTypedTool_StringOutput 验证字符串输出直接透传（不额外 JSON 引号）。
func TestNewTypedTool_StringOutput(t *testing.T) {
	tool := synth.NewTypedTool("echo", "回显",
		func(_ context.Context, in tdxWeatherArgs) (string, error) {
			return "城市=" + in.City, nil
		})

	res, err := tool.Execute(context.Background(), json.RawMessage(`{"city":"北京"}`))
	if err != nil {
		t.Fatalf("Execute 返回错误: %v", err)
	}
	if res.Content != "城市=北京" {
		t.Errorf("Content = %q, want 城市=北京", res.Content)
	}
}

// ===== RunTyped =====

type tdxForecast struct {
	City string `json:"city"`
	Temp int    `json:"temp"`
}

// TestRunTyped_DecodesStruct 验证基于 SchemaFromStruct 的强类型解码。
func TestRunTyped_DecodesStruct(t *testing.T) {
	mock := testutil.NewMockProvider(`{"city":"上海","temp":27}`)
	ag, err := synth.NewAgent("typed-bot", "你是天气助手", mock,
		synth.WithMaxTurns(2),
	)
	if err != nil {
		t.Fatalf("NewAgent: %v", err)
	}

	got, err := synth.RunTyped[tdxForecast](context.Background(), ag, synth.UserMessage("上海天气"))
	if err != nil {
		t.Fatalf("RunTyped: %v", err)
	}
	if got.City != "上海" || got.Temp != 27 {
		t.Errorf("RunTyped = %+v, want {上海 27}", got)
	}
}

// TestRunTyped_ExtractsFencedJSON 验证 Markdown 代码块包裹的 JSON 也能解码。
func TestRunTyped_ExtractsFencedJSON(t *testing.T) {
	mock := testutil.NewMockProvider("这是结果：\n```json\n{\"city\":\"北京\",\"temp\":31}\n```")
	ag, err := synth.NewAgent("typed-bot", "你是天气助手", mock, synth.WithMaxTurns(2))
	if err != nil {
		t.Fatalf("NewAgent: %v", err)
	}

	got, err := synth.RunTyped[tdxForecast](context.Background(), ag, synth.UserMessage("北京天气"))
	if err != nil {
		t.Fatalf("RunTyped: %v", err)
	}
	if got.City != "北京" || got.Temp != 31 {
		t.Errorf("RunTyped = %+v, want {北京 31}", got)
	}
}

// scriptedAgent 是可控返回序列的 Agent 实现，用于精确断言重试次数。
type scriptedAgent struct {
	responses []string
	mu        sync.Mutex
	calls     int
}

func (a *scriptedAgent) Run(_ context.Context, _ synth.Message) (*synth.Response, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := a.calls
	a.calls++
	if idx >= len(a.responses) {
		idx = len(a.responses) - 1
	}
	return &synth.Response{Content: a.responses[idx]}, nil
}

func (a *scriptedAgent) StreamRun(context.Context, synth.Message) (<-chan synth.StreamEvent, error) {
	ch := make(chan synth.StreamEvent)
	close(ch)
	return ch, nil
}

func (a *scriptedAgent) Stop()                   {}
func (a *scriptedAgent) Stats() synth.AgentStats { return synth.AgentStats{} }
func (a *scriptedAgent) Name() string            { return "scripted" }

func (a *scriptedAgent) Calls() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

// TestRunTyped_RetriesOnValidationFailure 验证校验失败带错误信息自动重试。
func TestRunTyped_RetriesOnValidationFailure(t *testing.T) {
	ag := &scriptedAgent{responses: []string{
		`{"city":"上海","temp":"很热"}`, // temp 类型错误
		`{"city":"上海","temp":27}`,
	}}

	got, err := synth.RunTyped[tdxForecast](context.Background(), ag, synth.UserMessage("上海天气"))
	if err != nil {
		t.Fatalf("RunTyped: %v", err)
	}
	if got.Temp != 27 {
		t.Errorf("Temp = %d, want 27", got.Temp)
	}
	if ag.Calls() != 2 {
		t.Errorf("调用次数 = %d, want 2", ag.Calls())
	}
}

// TestRunTyped_BoundedRetries 验证持续失败时有重试上限并返回错误。
func TestRunTyped_BoundedRetries(t *testing.T) {
	ag := &scriptedAgent{responses: []string{`{"city":"上海","temp":"很热"}`}}

	_, err := synth.RunTyped[tdxForecast](context.Background(), ag, synth.UserMessage("上海天气"))
	if err == nil {
		t.Fatal("期望错误，got nil")
	}
	if !strings.Contains(err.Error(), "schema") && !strings.Contains(err.Error(), "校验") {
		t.Errorf("错误应包含校验失败信息，got %v", err)
	}
	if ag.Calls() != 3 {
		t.Errorf("调用次数 = %d, want 3（1 次首试 + 2 次重试）", ag.Calls())
	}
}

// TestRunTyped_NilAgent 验证 nil agent 返回明确错误。
func TestRunTyped_NilAgent(t *testing.T) {
	if _, err := synth.RunTyped[tdxForecast](context.Background(), nil, synth.UserMessage("x")); err == nil {
		t.Fatal("期望错误，got nil")
	}
}

// ===== RunContext =====

type tdxDeps struct {
	Name string
}

type tdxCtxKey struct{}

// TestRunContext_Deps 验证强类型依赖注入与 context.Context 透传。
func TestRunContext_Deps(t *testing.T) {
	parent := context.WithValue(context.Background(), tdxCtxKey{}, "trace-1")
	rc := synth.NewRunContext(parent, tdxDeps{Name: "acme"})

	if rc.Deps.Name != "acme" {
		t.Errorf("Deps.Name = %q, want acme", rc.Deps.Name)
	}
	if got := rc.Value(tdxCtxKey{}); got != "trace-1" {
		t.Errorf("Value = %v, want trace-1", got)
	}
	if _, ok := rc.Deadline(); ok {
		t.Error("不应有 deadline")
	}
	select {
	case <-rc.Done():
		t.Error("Done channel 不应关闭")
	default:
	}
	if err := rc.Err(); err != nil {
		t.Errorf("Err() = %v, want nil", err)
	}
}

// TestRunContext_NilContext 验证 nil context 回退到 Background。
func TestRunContext_NilContext(t *testing.T) {
	var nilCtx context.Context
	rc := synth.NewRunContext[tdxDeps](nilCtx, tdxDeps{Name: "x"})
	if rc == nil || rc.Err() != nil {
		t.Fatalf("nil context 应回退到 Background, got %+v", rc)
	}
}
