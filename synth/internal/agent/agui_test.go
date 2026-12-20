package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/llm"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/tools"
)

// TestEventsSeq_FullEventsAndEarlyBreak 验证 Go 1.23+ iter.Seq2 全事件流：
// ① 正常路径依次产出 token/tool_call/tool_result/complete；
// ② 调用方提前 break 不阻塞、不泄漏。
func TestEventsSeq_FullEventsAndEarlyBreak(t *testing.T) {
	t.Run("含工具调用的完整事件流", func(t *testing.T) {
		reg := tools.NewRegistry()
		_ = reg.Register(&simpleFuncTool{
			name: "ping_tool",
			fn:   func(_ context.Context, _ json.RawMessage) (*tools.Result, error) { return tools.NewResult("pong"), nil },
		})

		mock := llm.NewMockLLM(t).
			WithToolResponse([]llm.FunctionCall{{ID: "tc-1", Name: "ping_tool", Arguments: `{}`}}).
			WithResponse("final answer").
			WithResponse("final answer")

		a := newReActAgent(ReActConfig{Name: "seq-agent", Model: mock, MaxTurns: 5})
		a.WithToolkit(reg)

		seen := make(map[StreamEventType]int)
		var finalContent string
		for ev, err := range a.EventsSeq(context.Background(), UserMessage("run ping")) {
			if err != nil {
				t.Fatalf("EventsSeq 返回意外错误: %v", err)
			}
			seen[ev.Type]++
			if ev.Type == StreamEventComplete {
				finalContent = ev.Content
			}
		}

		if seen[StreamEventToolCall] < 1 {
			t.Errorf("期望至少 1 次 tool_call 事件，实际 %d", seen[StreamEventToolCall])
		}
		if seen[StreamEventToolResult] < 1 {
			t.Errorf("期望至少 1 次 tool_result 事件，实际 %d", seen[StreamEventToolResult])
		}
		if seen[StreamEventComplete] != 1 || finalContent != "final answer" {
			t.Errorf("期望 1 次 complete 事件且内容为 final answer，实际 count=%d content=%q", seen[StreamEventComplete], finalContent)
		}
	})

	t.Run("提前 break 优雅停止", func(t *testing.T) {
		mock := llm.NewMockLLM(t).WithResponse("hello world")
		a := newReActAgent(ReActConfig{Name: "seq-break", Model: mock, MaxTurns: 3})

		count := 0
		for _, err := range a.EventsSeq(context.Background(), UserMessage("hi")) {
			if err != nil {
				t.Fatalf("意外错误: %v", err)
			}
			count++
			break
		}
		if count != 1 {
			t.Fatalf("提前 break 后期望收到 1 个事件，实际 %d", count)
		}
	})

	t.Run("LLM 错误通过 iter.Seq2 err 返回", func(t *testing.T) {
		mock := llm.NewMockLLM(t).WithError(errors.New("provider down"))
		a := newReActAgent(ReActConfig{Name: "seq-err", Model: mock, MaxTurns: 2})

		var gotErr error
		for _, err := range a.EventsSeq(context.Background(), UserMessage("hi")) {
			if err != nil {
				gotErr = err
				break
			}
		}
		if gotErr == nil {
			t.Fatalf("期望返回非空错误，实际 nil")
		}
	})
}

// simpleFuncTool 测试辅助工具
type simpleFuncTool struct {
	name string
	fn   func(context.Context, json.RawMessage) (*tools.Result, error)
}

func (s *simpleFuncTool) Name() string               { return s.name }
func (s *simpleFuncTool) Description() string        { return "test tool" }
func (s *simpleFuncTool) Parameters() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (s *simpleFuncTool) Execute(ctx context.Context, args json.RawMessage) (*tools.Result, error) {
	return s.fn(ctx, args)
}

// parseAGUISSE 解析 SSE 响应体中的 AG-UI 事件列表
func parseAGUISSE(t *testing.T, body []byte) []AGUIEvent {
	t.Helper()
	var events []AGUIEvent
	scanner := bufio.NewScanner(bytes.NewReader(body))
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		var ev AGUIEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			t.Fatalf("解析 AG-UI JSON 失败 %q: %v", payload, err)
		}
		events = append(events, ev)
	}
	return events
}

// TestAGUIHandler_EndToEndSSE 验证标准 AG-UI HTTP SSE 适配器的完整生命周期事件：
// RUN_STARTED → TOOL_CALL_* / TEXT_MESSAGE_* → RUN_FINISHED。
func TestAGUIHandler_EndToEndSSE(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(&simpleFuncTool{
		name: "check_status",
		fn:   func(_ context.Context, _ json.RawMessage) (*tools.Result, error) { return tools.NewResult("all-green"), nil },
	})
	mock := llm.NewMockLLM(t).
		WithToolResponse([]llm.FunctionCall{{ID: "call-1", Name: "check_status", Arguments: `{"scope":"all"}`}}).
		WithResponse("系统状态正常")

	a := newReActAgent(ReActConfig{Name: "agui-agent", Model: mock, MaxTurns: 5})
	a.WithToolkit(reg)

	handler := NewAGUIHandler(a)

	reqBody := `{"threadId":"th-1","runId":"run-1","messages":[{"role":"user","content":"检查状态"}]}`
	req := httptest.NewRequest(http.MethodPost, "/ag-ui", strings.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}

	events := parseAGUISSE(t, rec.Body.Bytes())
	if len(events) < 4 {
		t.Fatalf("事件数过少: got %d (%+v)", len(events), events)
	}
	if events[0].Type != AGUIEventRunStarted || events[0].ThreadID != "th-1" || events[0].RunID != "run-1" {
		t.Fatalf("首个事件应为 RUN_STARTED(th-1/run-1)，实际: %+v", events[0])
	}
	last := events[len(events)-1]
	if last.Type != AGUIEventRunFinished {
		t.Fatalf("末个事件应为 RUN_FINISHED，实际: %+v", last)
	}

	hasToolStart, hasToolResult, hasTextContent := false, false, false
	var textBuf strings.Builder
	for _, ev := range events {
		switch ev.Type {
		case AGUIEventToolCallStart:
			hasToolStart = true
		case AGUIEventToolCallResult:
			hasToolResult = true
		case AGUIEventTextMessageContent:
			hasTextContent = true
			textBuf.WriteString(ev.Delta)
		}
	}
	if !hasToolStart || !hasToolResult {
		t.Errorf("期望包含 TOOL_CALL_START 与 TOOL_CALL_RESULT，实际 events=%+v", events)
	}
	if !hasTextContent || !strings.Contains(textBuf.String(), "系统状态正常") {
		t.Errorf("期望文本增量包含 '系统状态正常'，实际: %q", textBuf.String())
	}
}

// TestAGUIHandler_ValidationAndError 验证方法校验、非法请求与 Agent 报错转为 RUN_ERROR。
func TestAGUIHandler_ValidationAndError(t *testing.T) {
	mock := llm.NewMockLLM(t).WithError(errors.New("upstream error"))
	a := newReActAgent(ReActConfig{Name: "agui-err", Model: mock, MaxTurns: 2})
	handler := NewAGUIHandler(a)

	// GET 被拒绝
	recGet := httptest.NewRecorder()
	handler.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/ag-ui", nil))
	if recGet.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET 期望 405，实际 %d", recGet.Code)
	}

	// 空消息返回 400
	recEmpty := httptest.NewRecorder()
	handler.ServeHTTP(recEmpty, httptest.NewRequest(http.MethodPost, "/ag-ui", strings.NewReader(`{"messages":[]}`)))
	if recEmpty.Code != http.StatusBadRequest {
		t.Errorf("空消息期望 400，实际 %d", recEmpty.Code)
	}

	// 运行时错误输出 RUN_ERROR 事件
	recErr := httptest.NewRecorder()
	handler.ServeHTTP(recErr, httptest.NewRequest(http.MethodPost, "/ag-ui", strings.NewReader(`{"messages":[{"role":"user","content":"hi"}]}`)))
	events := parseAGUISSE(t, recErr.Body.Bytes())
	foundErr := false
	for _, ev := range events {
		if ev.Type == AGUIEventRunError && ev.Message != "" {
			foundErr = true
		}
	}
	if !foundErr {
		t.Fatalf("期望产出非空 message 的 RUN_ERROR 事件，实际: %+v", events)
	}
}

func TestAGUIHandler_ToolCallIDCorrelation(t *testing.T) {
	mock := llm.NewMockLLM(t).
		WithToolResponse([]llm.FunctionCall{{ID: "call-123", Name: "echo", Arguments: `{"msg":"hi"}`}}).
		WithResponse("done")

	reg := tools.NewRegistry()
	_ = reg.Register(&simpleFuncTool{
		name: "echo",
		fn:   func(_ context.Context, _ json.RawMessage) (*tools.Result, error) { return tools.NewResult("ok"), nil },
	})

	a := newReActAgent(ReActConfig{Name: "agui-tcid", Model: mock, MaxTurns: 3})
	a.WithToolkit(reg)
	handler := NewAGUIHandler(a)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/ag-ui", strings.NewReader(`{"messages":[{"role":"user","content":"run echo"}]}`))
	handler.ServeHTTP(rec, req)

	events := parseAGUISSE(t, rec.Body.Bytes())
	var startID, resultID string
	for _, ev := range events {
		if ev.Type == AGUIEventToolCallStart && startID == "" {
			startID = ev.ToolCallID
		}
		if ev.Type == AGUIEventToolCallResult && resultID == "" {
			resultID = ev.ToolCallID
		}
	}
	if startID == "" || resultID == "" {
		t.Fatalf("missing tool call events: startID=%q resultID=%q", startID, resultID)
	}
	if startID != resultID {
		t.Fatalf("TOOL_CALL_RESULT.ToolCallID = %q, want %q (matching TOOL_CALL_START)", resultID, startID)
	}
}
