package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/llm"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/memory"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/tools"
)

type mockSubAgent struct {
	name    string
	resp    *Response
	respErr error
	called  bool
	lastMsg Message
}

func (m *mockSubAgent) Run(ctx context.Context, input Message) (*Response, error) {
	m.called = true
	m.lastMsg = input
	if m.respErr != nil {
		return nil, m.respErr
	}
	return m.resp, nil
}

func (m *mockSubAgent) StreamRun(ctx context.Context, input Message) (<-chan StreamEvent, error) {
	ch := make(chan StreamEvent, 1)
	go func() {
		defer close(ch)
		if m.resp != nil {
			ch <- StreamEvent{Type: StreamEventComplete, Content: m.resp.Content}
		}
	}()
	return ch, nil
}

func (m *mockSubAgent) Stop() {}

func (m *mockSubAgent) Stats() AgentStats {
	return AgentStats{Status: StatusIdle}
}

func (m *mockSubAgent) Name() string { return m.name }

func TestAgentTool_ImplementsTool(t *testing.T) {
	sub := &mockSubAgent{name: "sub-agent"}
	agentTool := NewAgentTool(sub)

	var _ tools.Tool = agentTool
}

func TestAgentTool_Name(t *testing.T) {
	sub := &mockSubAgent{name: "research-agent"}
	agentTool := NewAgentTool(sub)

	if agentTool.Name() != "agent_research-agent" {
		t.Errorf("Name() = %q, want %q", agentTool.Name(), "agent_research-agent")
	}
}

func TestAgentTool_NameWithCustomPrefix(t *testing.T) {
	sub := &mockSubAgent{name: "research"}
	agentTool := NewAgentTool(sub, AgentToolConfig{Description: "研究助手"})

	if agentTool.Name() != "agent_research" {
		t.Errorf("Name() = %q, want %q", agentTool.Name(), "agent_research")
	}
}

func TestAgentTool_Description(t *testing.T) {
	sub := &mockSubAgent{name: "sub"}
	agentTool := NewAgentTool(sub, AgentToolConfig{Description: "自定义描述"})

	if agentTool.Description() != "自定义描述" {
		t.Errorf("Description() = %q, want %q", agentTool.Description(), "自定义描述")
	}
}

func TestAgentTool_DescriptionDefault(t *testing.T) {
	sub := &mockSubAgent{name: "sub"}
	agentTool := NewAgentTool(sub)

	desc := agentTool.Description()
	if desc == "" {
		t.Error("Description() should not be empty when no custom description provided")
	}
}

func TestAgentTool_Parameters(t *testing.T) {
	sub := &mockSubAgent{name: "sub"}
	agentTool := NewAgentTool(sub)

	params := agentTool.Parameters()
	if len(params) == 0 {
		t.Fatal("Parameters() should not be empty")
	}

	var schema map[string]any
	if err := json.Unmarshal(params, &schema); err != nil {
		t.Fatalf("Parameters() should be valid JSON: %v", err)
	}

	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("Schema should have 'properties' field")
	}
	if _, hasInput := props["input"]; !hasInput {
		t.Error("Schema properties should contain 'input' field")
	}
}

func TestAgentTool_Execute(t *testing.T) {
	sub := &mockSubAgent{
		name: "math-agent",
		resp: &Response{Content: "42"},
	}
	agentTool := NewAgentTool(sub)

	args := json.RawMessage(`{"input": "2+2*20"}`)
	result, err := agentTool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.IsError {
		t.Errorf("IsError should be false, got error: %s", result.Content)
	}
	if result.Content != "42" {
		t.Errorf("Content = %q, want %q", result.Content, "42")
	}
	if !sub.called {
		t.Error("Sub-agent should have been called")
	}
	if sub.lastMsg.Content != "2+2*20" {
		t.Errorf("Sub-agent input = %q, want %q", sub.lastMsg.Content, "2+2*20")
	}
}

func TestAgentTool_ExecuteError(t *testing.T) {
	sub := &mockSubAgent{
		name:    "failing-agent",
		respErr: errors.New("agent crashed"),
	}
	agentTool := NewAgentTool(sub)

	args := json.RawMessage(`{"input": "test"}`)
	result, err := agentTool.Execute(context.Background(), args)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !result.IsError {
		t.Error("IsError should be true for failed agent execution")
	}
}

func TestAgentTool_ExecuteInvalidArgs(t *testing.T) {
	sub := &mockSubAgent{name: "sub"}
	agentTool := NewAgentTool(sub)

	args := json.RawMessage(`not valid json`)
	result, err := agentTool.Execute(context.Background(), args)
	if err == nil {
		t.Fatal("expected error for invalid JSON args")
	}
	if !result.IsError {
		t.Error("IsError should be true for invalid args")
	}
}

func TestAgentTool_ExecuteMissingInput(t *testing.T) {
	sub := &mockSubAgent{name: "sub"}
	agentTool := NewAgentTool(sub)

	args := json.RawMessage(`{"query": "hello"}`)
	result, err := agentTool.Execute(context.Background(), args)
	if err == nil {
		t.Fatal("expected error for missing 'input' field")
	}
	if !result.IsError {
		t.Error("IsError should be true for missing input")
	}
}

func TestAgentTool_RegistryIntegration(t *testing.T) {
	sub := &mockSubAgent{
		name: "search-agent",
		resp: &Response{Content: "found 3 results"},
	}
	agentTool := NewAgentTool(sub)

	registry := tools.NewRegistry()
	_ = registry.Register(agentTool)

	retrieved, exists := registry.Get("agent_search-agent")
	if !exists {
		t.Fatal("AgentTool should be registered in Registry")
	}

	result, err := retrieved.Execute(context.Background(), json.RawMessage(`{"input": "golang"}`))
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.Content != "found 3 results" {
		t.Errorf("Content = %q, want %q", result.Content, "found 3 results")
	}
}

func TestAgentTool_WithContextPassing(t *testing.T) {
	sub := &mockSubAgent{
		name: "ctx-agent",
		resp: &Response{Content: "done"},
	}
	agentTool := NewAgentTool(sub, AgentToolConfig{PassContext: true})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	args := json.RawMessage(`{"input": "hello"}`)
	result, err := agentTool.Execute(ctx, args)
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.IsError {
		t.Errorf("IsError should be false: %s", result.Content)
	}
}

func TestAgentTool_CustomParamSchema(t *testing.T) {
	customSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"input":    map[string]any{"type": "string", "description": "查询文本"},
			"language": map[string]any{"type": "string", "description": "目标语言"},
		},
		"required": []any{"input"},
	}
	schemaBytes, _ := json.Marshal(customSchema)

	sub := &mockSubAgent{name: "translator"}
	agentTool := NewAgentTool(sub, AgentToolConfig{ParamSchema: schemaBytes})

	params := agentTool.Parameters()
	var schema map[string]any
	if err := json.Unmarshal(params, &schema); err != nil {
		t.Fatalf("Parameters() should be valid JSON: %v", err)
	}

	props, _ := schema["properties"].(map[string]any)
	if _, hasLang := props["language"]; !hasLang {
		t.Error("Custom schema should contain 'language' field")
	}
}

// ===== Phase2 P0-3：隔离上下文窗口（Isolated Subagent）=====

// stubResultSummarizer 固定返回预设摘要，实现 ResultSummarizer 接口
type stubResultSummarizer struct {
	summary string
	err     error
	calls   int
	last    string
}

func (s *stubResultSummarizer) Summarize(_ context.Context, answer string) (string, error) {
	s.calls++
	s.last = answer
	if s.err != nil {
		return "", s.err
	}
	return s.summary, nil
}

// captureMemoryStore 记录写入的全部 Episode，用于断言记忆会话隔离
type captureMemoryStore struct {
	mu       sync.Mutex
	episodes []memory.Episode
}

func (s *captureMemoryStore) Add(_ context.Context, ep *memory.Episode) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.episodes = append(s.episodes, *ep)
	return nil
}

func (s *captureMemoryStore) UpdateSummary(_ context.Context, _, _, _ string) error { return nil }

func (s *captureMemoryStore) sessions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.episodes))
	for _, ep := range s.episodes {
		out = append(out, ep.SessionID)
	}
	return out
}

// fixedTool 固定输出的测试工具
type fixedTool struct {
	name   string
	output string
}

func (f *fixedTool) Name() string        { return f.name }
func (f *fixedTool) Description() string { return "固定输出测试工具" }
func (f *fixedTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}
func (f *fixedTool) Execute(context.Context, json.RawMessage) (*tools.Result, error) {
	return tools.NewResult(f.output), nil
}

// scriptedStep 一次 LLM 调用的预设返回
type scriptedStep struct {
	content string
	calls   []llm.FunctionCall
}

// recordingProvider 按脚本返回并记录每次请求的消息快照（用于断言上下文隔离）
type recordingProvider struct {
	name  string
	mu    sync.Mutex
	steps []scriptedStep
	seen  [][]llm.ChatMessage
}

func (p *recordingProvider) record(msgs []llm.ChatMessage) {
	cp := make([]llm.ChatMessage, len(msgs))
	copy(cp, msgs)
	p.seen = append(p.seen, cp)
}

func (p *recordingProvider) pop() scriptedStep {
	if len(p.steps) == 0 {
		return scriptedStep{content: "done"}
	}
	s := p.steps[0]
	p.steps = p.steps[1:]
	return s
}

func (p *recordingProvider) Complete(_ context.Context, req *llm.CompletionRequest) (*llm.CompletionResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.record(req.Messages)
	step := p.pop()
	return &llm.CompletionResponse{ID: "recording", Content: step.content, Role: "assistant"}, nil
}

func (p *recordingProvider) CallTools(_ context.Context, req *llm.ToolCallRequest) (*llm.ToolCallResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.record(req.Messages)
	step := p.pop()
	return &llm.ToolCallResponse{Content: step.content, ToolCalls: step.calls}, nil
}

func (p *recordingProvider) Stream(_ context.Context, _ *llm.CompletionRequest) (<-chan llm.Chunk, error) {
	ch := make(chan llm.Chunk, 1)
	ch <- llm.Chunk{Done: true}
	close(ch)
	return ch, nil
}

func (p *recordingProvider) Info() llm.ModelInfo {
	return llm.ModelInfo{Name: p.name, Provider: "recording", SupportsTools: true, MaxContext: 4096}
}

func (p *recordingProvider) requests() [][]llm.ChatMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([][]llm.ChatMessage, len(p.seen))
	copy(out, p.seen)
	return out
}

// joinedRequest 把一次请求的消息拼成文本，便于断言内容出现/不出现
func joinedRequest(msgs []llm.ChatMessage) string {
	var sb strings.Builder
	for _, m := range msgs {
		sb.WriteString(m.Role)
		sb.WriteString(": ")
		sb.WriteString(m.Content)
		sb.WriteString("\n")
	}
	return sb.String()
}

func toolMessageCount(msgs []llm.ChatMessage) int {
	n := 0
	for _, m := range msgs {
		if m.Role == string(RoleTool) {
			n++
		}
	}
	return n
}

// TestAgentTool_Isolated_UniqueSessionPerCall 隔离模式下每次调用使用互不相同的独立会话
func TestAgentTool_Isolated_UniqueSessionPerCall(t *testing.T) {
	sub := &mockSubAgent{name: "iso", resp: &Response{Content: "ok"}}
	agentTool := NewAgentTool(sub, AgentToolConfig{Isolated: true})

	args := json.RawMessage(`{"input": "task"}`)
	if _, err := agentTool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	first := sub.lastMsg.Metadata.SessionID

	if _, err := agentTool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	second := sub.lastMsg.Metadata.SessionID

	if first == "" || second == "" {
		t.Fatal("隔离模式必须为子 Agent 设置独立会话 ID")
	}
	if !strings.HasPrefix(first, isolatedSessionPrefix) {
		t.Fatalf("会话 ID = %q, 应以 %q 开头", first, isolatedSessionPrefix)
	}
	if first == second {
		t.Fatalf("两次调用的会话 ID 相同（%q），隔离失败", first)
	}
}

// TestAgentTool_NonIsolated_SessionUntouched 隔离关闭时行为不变：不覆写会话 ID
func TestAgentTool_NonIsolated_SessionUntouched(t *testing.T) {
	sub := &mockSubAgent{name: "plain", resp: &Response{Content: "ok"}}
	agentTool := NewAgentTool(sub)

	if _, err := agentTool.Execute(context.Background(), json.RawMessage(`{"input": "task"}`)); err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if sub.lastMsg.Metadata.SessionID != "" {
		t.Fatalf("非隔离模式不应设置会话 ID，得到 %q", sub.lastMsg.Metadata.SessionID)
	}
	if sub.lastMsg.Content != "task" {
		t.Fatalf("子 Agent 输入 = %q, want %q", sub.lastMsg.Content, "task")
	}
}

// TestAgentTool_Isolated_SummarizesFinalAnswer 隔离模式可选摘要：只回传摘要
func TestAgentTool_Isolated_SummarizesFinalAnswer(t *testing.T) {
	sub := &mockSubAgent{name: "iso", resp: &Response{Content: "很长的原始答案"}}
	summarizer := &stubResultSummarizer{summary: "摘要答案"}
	agentTool := NewAgentTool(sub, AgentToolConfig{Isolated: true, ResultSummarizer: summarizer})

	result, err := agentTool.Execute(context.Background(), json.RawMessage(`{"input": "task"}`))
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.Content != "摘要答案" {
		t.Fatalf("Content = %q, want %q", result.Content, "摘要答案")
	}
	if summarizer.calls != 1 || summarizer.last != "很长的原始答案" {
		t.Fatalf("摘要器应收到最终答案，calls=%d last=%q", summarizer.calls, summarizer.last)
	}
}

// TestAgentTool_Isolated_SummarizeErrorFallsBackToRaw 摘要失败降级回传原文，工具调用仍成功
func TestAgentTool_Isolated_SummarizeErrorFallsBackToRaw(t *testing.T) {
	sub := &mockSubAgent{name: "iso", resp: &Response{Content: "原始答案"}}
	summarizer := &stubResultSummarizer{err: errors.New("summarize failed")}
	agentTool := NewAgentTool(sub, AgentToolConfig{Isolated: true, ResultSummarizer: summarizer})

	result, err := agentTool.Execute(context.Background(), json.RawMessage(`{"input": "task"}`))
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.IsError {
		t.Fatal("摘要失败不应使工具调用失败")
	}
	if result.Content != "原始答案" {
		t.Fatalf("Content = %q, want %q", result.Content, "原始答案")
	}
}

// TestAgentTool_NonIsolated_IgnoresSummarizer 隔离关闭时不启用摘要（行为不变）
func TestAgentTool_NonIsolated_IgnoresSummarizer(t *testing.T) {
	sub := &mockSubAgent{name: "plain", resp: &Response{Content: "原始答案"}}
	summarizer := &stubResultSummarizer{summary: "摘要答案"}
	agentTool := NewAgentTool(sub, AgentToolConfig{ResultSummarizer: summarizer})

	result, err := agentTool.Execute(context.Background(), json.RawMessage(`{"input": "task"}`))
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.Content != "原始答案" {
		t.Fatalf("Content = %q, want %q", result.Content, "原始答案")
	}
	if summarizer.calls != 0 {
		t.Fatal("非隔离模式不应调用结果摘要器")
	}
}

// TestAgentTool_NilResponse 子 Agent 返回 nil 响应且无错误时转为错误结果
func TestAgentTool_NilResponse(t *testing.T) {
	sub := &mockSubAgent{name: "nil-resp"}
	agentTool := NewAgentTool(sub)

	result, err := agentTool.Execute(context.Background(), json.RawMessage(`{"input": "task"}`))
	if err == nil {
		t.Fatal("expected error for nil response")
	}
	if result == nil || !result.IsError {
		t.Fatalf("应返回错误结果，得到 %+v", result)
	}
}

// TestAgentTool_Isolated_ParentContextNotPolluted 父子上下文隔离断言：
// 父 Agent 只收到子 Agent 的最终答案，子 Agent 的中间工具调用/结果不进入父上下文；
// 子 Agent 也不继承父 Agent 的输入与系统提示词——两侧消息序列互相独立。
func TestAgentTool_Isolated_ParentContextNotPolluted(t *testing.T) {
	// 子 Agent：先调用本地工具（产生中间过程），再给出最终答案
	childProvider := &recordingProvider{
		name: "child-model",
		steps: []scriptedStep{
			{calls: []llm.FunctionCall{{ID: "c-call-1", Name: "child_echo", Arguments: "{}"}}},
			{content: "child final answer"},
		},
	}
	childRegistry := tools.NewRegistry()
	_ = childRegistry.Register(&fixedTool{name: "child_echo", output: "child intermediate observation"})
	childAgent := newReActAgent(ReActConfig{
		Name:         "child",
		SystemPrompt: "child system prompt",
		Model:        childProvider,
		MaxTurns:     5,
	}).WithToolkit(childRegistry)

	// 父 Agent：把子 Agent 以隔离模式注册为工具，调用后再给出最终答案
	parentProvider := &recordingProvider{
		name: "parent-model",
		steps: []scriptedStep{
			{calls: []llm.FunctionCall{{ID: "p-call-1", Name: "agent_child", Arguments: `{"input":"delegated task"}`}}},
			{content: "parent final answer"},
		},
	}
	parentRegistry := tools.NewRegistry()
	_ = parentRegistry.Register(NewAgentTool(childAgent, AgentToolConfig{Isolated: true}))
	parentAgent := newReActAgent(ReActConfig{
		Name:         "parent",
		SystemPrompt: "parent system prompt",
		Model:        parentProvider,
		MaxTurns:     5,
	}).WithToolkit(parentRegistry)

	resp, err := parentAgent.Run(context.Background(), UserMessage("parent question"))
	if err != nil {
		t.Fatalf("父 Agent 运行失败: %v", err)
	}
	if resp.Content != "parent final answer" {
		t.Fatalf("父 Agent 最终答案 = %q", resp.Content)
	}

	parentReqs := parentProvider.requests()
	if len(parentReqs) != 2 {
		t.Fatalf("父 Agent LLM 调用次数 = %d, want 2", len(parentReqs))
	}
	firstReq := joinedRequest(parentReqs[0])
	if !strings.Contains(firstReq, "parent question") {
		t.Fatalf("父 Agent 首轮应包含自身输入，实际: %s", firstReq)
	}
	if strings.Contains(firstReq, "child intermediate observation") {
		t.Fatal("父 Agent 上下文不应包含子 Agent 的中间过程")
	}

	secondReq := joinedRequest(parentReqs[1])
	if !strings.Contains(secondReq, "child final answer") {
		t.Fatalf("父 Agent 应收到子 Agent 的最终答案，实际: %s", secondReq)
	}
	if strings.Contains(secondReq, "child intermediate observation") {
		t.Fatal("子 Agent 的中间工具结果污染了父上下文")
	}
	if strings.Contains(secondReq, "child system prompt") {
		t.Fatal("子 Agent 的系统提示词不应进入父上下文")
	}
	if got := toolMessageCount(parentReqs[1]); got != 1 {
		t.Fatalf("父上下文应只有 1 条工具结果消息，得到 %d 条", got)
	}

	childReqs := childProvider.requests()
	if len(childReqs) != 2 {
		t.Fatalf("子 Agent LLM 调用次数 = %d, want 2（应独立跑完自己的 ReAct 轮次）", len(childReqs))
	}
	childFirst := joinedRequest(childReqs[0])
	if !strings.Contains(childFirst, "delegated task") {
		t.Fatalf("子 Agent 应收到委托任务，实际: %s", childFirst)
	}
	if strings.Contains(childFirst, "parent question") || strings.Contains(childFirst, "parent system prompt") {
		t.Fatal("子 Agent 不应继承父 Agent 的输入或系统提示词")
	}
	if !strings.Contains(joinedRequest(childReqs[1]), "child intermediate observation") {
		t.Fatal("子 Agent 自己的消息序列应保留其中间工具结果")
	}
}

// TestAgentTool_ChildMemorySessionIsolation 隔离模式把子 Agent 的记忆写入独立会话，
// 不写入父 Agent 的共享会话；隔离关闭时行为不变（写入共享会话）。
func TestAgentTool_ChildMemorySessionIsolation(t *testing.T) {
	run := func(t *testing.T, isolated bool) []string {
		t.Helper()
		store := &captureMemoryStore{}
		provider := &recordingProvider{name: "child-model", steps: []scriptedStep{{content: "child answer"}}}
		child := newReActAgent(ReActConfig{
			Name:         "child",
			SystemPrompt: "child",
			Model:        provider,
			MaxTurns:     2,
			SessionID:    "shared-session",
		}).WithMemory(store)

		agentTool := NewAgentTool(child, AgentToolConfig{Isolated: isolated})
		if _, err := agentTool.Execute(context.Background(), json.RawMessage(`{"input": "task"}`)); err != nil {
			t.Fatalf("Execute error: %v", err)
		}
		return store.sessions()
	}

	isolatedSessions := run(t, true)
	if len(isolatedSessions) == 0 {
		t.Fatal("子 Agent 运行后应写入记忆")
	}
	for _, sid := range isolatedSessions {
		if sid == "shared-session" {
			t.Fatal("隔离模式不应把子 Agent 记忆写入父 Agent 会话")
		}
		if !strings.HasPrefix(sid, isolatedSessionPrefix) {
			t.Fatalf("隔离模式会话 ID = %q, 应以 %q 开头", sid, isolatedSessionPrefix)
		}
	}

	sharedSessions := run(t, false)
	for _, sid := range sharedSessions {
		if sid != "shared-session" {
			t.Fatalf("隔离关闭时会话 ID = %q, want %q（行为应保持不变）", sid, "shared-session")
		}
	}
}
