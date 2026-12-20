package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/llm"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/tools"
)

func TestMiddlewareOrderingAndShortCircuit(t *testing.T) {
	var trace []string
	var mu sync.Mutex
	record := func(s string) {
		mu.Lock()
		trace = append(trace, s)
		mu.Unlock()
	}

	mock := llm.NewMockLLM(t)
	mock.WithResponse("core-reply")
	agt := newReActAgent(ReActConfig{Name: "mw-agent", Model: mock, MaxTurns: 2})

	agt.UseRunMiddleware(
		func(next RunFunc) RunFunc {
			return func(ctx context.Context, req RunRequest) (*Response, error) {
				record("run1:before")
				resp, err := next(ctx, req)
				record("run1:after")
				return resp, err
			}
		},
		func(next RunFunc) RunFunc {
			return func(ctx context.Context, req RunRequest) (*Response, error) {
				record("run2:before")
				resp, err := next(ctx, req)
				record("run2:after")
				return resp, err
			}
		},
	)
	agt.UseTurnMiddleware(
		func(next TurnFunc) TurnFunc {
			return func(ctx context.Context, req TurnRequest) turnOutcome {
				record("turn1:before")
				out := next(ctx, req)
				record("turn1:after")
				return out
			}
		},
	)

	resp, err := agt.Run(context.Background(), UserMessage("hello"))
	if err != nil || resp.Content != "core-reply" {
		t.Fatalf("Run 异常: resp=%+v err=%v", resp, err)
	}
	want := "run1:before,run2:before,turn1:before,turn1:after,run2:after,run1:after"
	if got := strings.Join(trace, ","); got != want {
		t.Fatalf("中间件执行顺序错误:\ngot:  %s\nwant: %s", got, want)
	}

	// 验证 RunMiddleware 短路
	trace = nil
	agt.UseRunMiddleware(func(next RunFunc) RunFunc {
		return func(_ context.Context, req RunRequest) (*Response, error) {
			record("short-circuit")
			return &Response{RequestID: req.Cfg.requestID, Content: "blocked"}, nil
		}
	})
	resp2, err := agt.Run(context.Background(), UserMessage("hi"))
	if err != nil || resp2.Content != "blocked" {
		t.Fatalf("短路失败: resp=%+v err=%v", resp2, err)
	}
}

type mwEchoTool struct{}

func (mwEchoTool) Name() string        { return "echo" }
func (mwEchoTool) Description() string { return "echo tool" }
func (mwEchoTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object"}`)
}
func (mwEchoTool) Execute(_ context.Context, _ json.RawMessage) (*tools.Result, error) {
	return tools.NewResult("ok"), nil
}

func TestToolMiddlewareAndCloneIsolation(t *testing.T) {
	var called []string
	var mu sync.Mutex

	reg := tools.NewRegistry()
	_ = reg.Register(mwEchoTool{})

	mock := llm.NewMockLLM(t)
	mock.WithToolResponse([]llm.FunctionCall{{ID: "c1", Name: "echo", Arguments: `{}`}})
	mock.WithResponse("done")

	capAgent, err := NewAgent("tool-mw-agent", "", mock, WithToolkit(reg), WithMaxTurns(3))
	if err != nil {
		t.Fatalf("NewAgent 失败: %v", err)
	}
	capAgent.Inner().UseToolMiddleware(func(next ToolExecFunc) ToolExecFunc {
		return func(ctx context.Context, req ToolExecRequest) ToolExecResult {
			mu.Lock()
			called = append(called, req.Call.Name)
			mu.Unlock()
			return next(ctx, req)
		}
	})

	cloned := capAgent.CloneForSession("s-mw")
	if _, err := cloned.Run(context.Background(), UserMessage("trigger")); err != nil {
		t.Fatalf("cloned.Run 失败: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(called) != 1 || called[0] != "echo" {
		t.Fatalf("CloneForSession 应保留 ToolMiddleware，实际 called=%v", called)
	}
}

func TestToolMiddleware_ParallelExecution(t *testing.T) {
	var called []string
	var mu sync.Mutex

	reg := tools.NewRegistry()
	_ = reg.Register(mwEchoTool{})

	mock := llm.NewMockLLM(t)
	mock.WithToolResponse([]llm.FunctionCall{
		{ID: "c1", Name: "echo", Arguments: `{}`},
		{ID: "c2", Name: "echo", Arguments: `{}`},
	})
	mock.WithResponse("done")

	agt := newReActAgent(ReActConfig{
		Name:             "parallel-mw-agent",
		Model:            mock,
		MaxTurns:         3,
		ParallelToolExecution: true,
		MaxParallelTools: 2,
	})
	agt.UseToolMiddleware(func(next ToolExecFunc) ToolExecFunc {
		return func(ctx context.Context, req ToolExecRequest) ToolExecResult {
			mu.Lock()
			called = append(called, req.Call.ID)
			mu.Unlock()
			return next(ctx, req)
		}
	})
	capAgent := agt.WithToolkit(reg)
	if _, err := capAgent.Run(context.Background(), UserMessage("trigger")); err != nil {
		t.Fatalf("并行 Run 失败: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(called) != 2 {
		t.Fatalf("并行工具调用应触发 2 次 ToolMiddleware，实际 called=%v", called)
	}
}
