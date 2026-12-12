// compaction_test.go — 自动上下文压缩公共 API 测试（Phase2 P0-3）
//
// 覆盖：pkg 导出可用性、阈值触发与不触发（默认关闭行为不变）、
// 压缩后 system prompt 与任务目标保留、链式 API WithAutoCompaction 端到端生效。
package synth

import (
	"context"
	"strings"
	"sync"
	"testing"
)

// pkgEchoProvider 记录每次 LLM 请求的消息快照，按预设内容返回
type pkgEchoProvider struct {
	mu      sync.Mutex
	replies []string
	seen    [][]ChatMessage
}

func (p *pkgEchoProvider) record(msgs []ChatMessage) {
	p.seen = append(p.seen, append([]ChatMessage(nil), msgs...))
}

func (p *pkgEchoProvider) reply() string {
	if len(p.replies) == 0 {
		return "ok"
	}
	r := p.replies[0]
	p.replies = p.replies[1:]
	return r
}

func (p *pkgEchoProvider) Complete(_ context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.record(req.Messages)
	return &CompletionResponse{ID: "echo", Role: "assistant", Content: p.reply()}, nil
}

func (p *pkgEchoProvider) CallTools(_ context.Context, req *ToolCallRequest) (*ToolCallResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.record(req.Messages)
	return &ToolCallResponse{Content: p.reply()}, nil
}

func (p *pkgEchoProvider) Stream(_ context.Context, _ *CompletionRequest) (<-chan Chunk, error) {
	ch := make(chan Chunk, 1)
	ch <- Chunk{Done: true}
	close(ch)
	return ch, nil
}

func (p *pkgEchoProvider) Info() ModelInfo {
	return ModelInfo{Name: "pkg-echo", Provider: "echo", SupportsTools: true, MaxContext: 4096}
}

func (p *pkgEchoProvider) requests() [][]ChatMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([][]ChatMessage, len(p.seen))
	copy(out, p.seen)
	return out
}

// compactionHistory 构造 8 条超阈历史 + 原始目标 + 最新提问
func compactionHistory() []Message {
	history := []Message{{Role: RoleUser, Content: "原始任务目标"}}
	for i := 0; i < 8; i++ {
		history = append(history, Message{Role: RoleAssistant, Content: strings.Repeat("a", 400)})
	}
	return append(history, Message{Role: RoleUser, Content: "最后一问"})
}

// TestNewContextCompactor_Defaults 零值配置回退默认阈值与保留轮数
func TestNewContextCompactor_Defaults(t *testing.T) {
	c := NewContextCompactor(AutoCompactionConfig{})
	if c == nil {
		t.Fatal("NewContextCompactor 不应返回 nil")
	}
	if got := c.Config().ThresholdTokens; got <= 0 {
		t.Fatalf("默认 ThresholdTokens = %d, 应为正数", got)
	}
	if got := c.Config().KeepRecentTurns; got <= 0 {
		t.Fatalf("默认 KeepRecentTurns = %d, 应为正数", got)
	}
}

// TestContextCompactor_ThresholdAndPreservation 阈值边界 + 压缩后关键信息保留
func TestContextCompactor_ThresholdAndPreservation(t *testing.T) {
	c := NewContextCompactor(AutoCompactionConfig{ThresholdTokens: 300, KeepRecentTurns: 1})
	history := compactionHistory()

	if !c.ShouldCompact(history) {
		t.Fatal("构造的历史应超过阈值")
	}

	out := c.Compact(history)
	if len(out) >= len(history) {
		t.Fatalf("压缩后消息数 = %d，应少于原始 %d", len(out), len(history))
	}
	if out[0].Role != RoleUser || out[0].Content != "原始任务目标" {
		t.Fatalf("应保留原始任务目标，首条 = %+v", out[0])
	}
	joined := ""
	for _, m := range out {
		joined += m.Content + "\n"
	}
	if !strings.Contains(joined, "[上下文已压缩") {
		t.Fatal("压缩后应包含摘要标记")
	}
	if last := out[len(out)-1]; last.Content != "最后一问" {
		t.Fatalf("末条应为最新提问，得到 %q", last.Content)
	}
}

// TestAgent_AutoCompactionDisabledByDefault 默认关闭：上下文不被压缩
func TestAgent_AutoCompactionDisabledByDefault(t *testing.T) {
	provider := &pkgEchoProvider{}
	agent, err := NewAgent("plain-agent", "system prompt", provider, WithMaxTurns(2))
	if err != nil {
		t.Fatalf("NewAgent error: %v", err)
	}

	history := compactionHistory()
	if _, err := agent.RunMessages(context.Background(), history); err != nil {
		t.Fatalf("RunMessages error: %v", err)
	}

	reqs := provider.requests()
	if len(reqs) != 1 {
		t.Fatalf("LLM 调用次数 = %d, want 1", len(reqs))
	}
	// 引擎在历史缺少 system 消息时补一条系统提示词 → 请求消息数 = 历史 + 1
	if got, want := len(reqs[0]), len(history)+1; got != want {
		t.Fatalf("默认关闭时不应压缩：请求消息数 = %d, want %d", got, want)
	}
	for _, m := range reqs[0] {
		if strings.Contains(m.Content, "[上下文已压缩") {
			t.Fatal("默认关闭时不应出现压缩标记")
		}
	}
}

// TestAgent_AutoCompactionCompactsContext 链式 API 开启后：超阈压缩且关键信息保留
func TestAgent_AutoCompactionCompactsContext(t *testing.T) {
	provider := &pkgEchoProvider{}
	agent, err := NewAgent("compact-agent", "system prompt", provider, WithMaxTurns(2))
	if err != nil {
		t.Fatalf("NewAgent error: %v", err)
	}
	agent = agent.WithAutoCompaction(AutoCompactionConfig{
		ThresholdTokens: 300,
		KeepRecentTurns: 1,
	})

	history := compactionHistory()
	if _, err := agent.RunMessages(context.Background(), history); err != nil {
		t.Fatalf("RunMessages error: %v", err)
	}

	reqs := provider.requests()
	if len(reqs) != 1 {
		t.Fatalf("LLM 调用次数 = %d, want 1", len(reqs))
	}
	sent := reqs[0]
	if got, limit := len(sent), len(history)+1; got >= limit {
		t.Fatalf("开启自动压缩后请求消息数 = %d，应少于 %d", got, limit)
	}
	if sent[0].Role != string(RoleSystem) || !strings.Contains(sent[0].Content, "system prompt") {
		t.Fatalf("首条应保留 system prompt，得到 %+v", sent[0])
	}

	joined := ""
	for _, m := range sent {
		joined += m.Content + "\n"
	}
	if !strings.Contains(joined, "原始任务目标") {
		t.Fatal("压缩后应保留原始任务目标")
	}
	if !strings.Contains(joined, "[上下文已压缩") {
		t.Fatal("应出现压缩摘要标记")
	}
	if last := sent[len(sent)-1]; last.Content != "最后一问" {
		t.Fatalf("末条应为最新提问，得到 %q", last.Content)
	}
}

// TestAgent_AutoCompactionBelowThreshold 未超阈时不压缩（边界语义：超阈才压缩）
func TestAgent_AutoCompactionBelowThreshold(t *testing.T) {
	provider := &pkgEchoProvider{}
	agent, err := NewAgent("compact-agent", "system prompt", provider, WithMaxTurns(2))
	if err != nil {
		t.Fatalf("NewAgent error: %v", err)
	}
	agent = agent.WithAutoCompaction(AutoCompactionConfig{ThresholdTokens: 100000})

	history := compactionHistory()
	if _, err := agent.RunMessages(context.Background(), history); err != nil {
		t.Fatalf("RunMessages error: %v", err)
	}

	reqs := provider.requests()
	if len(reqs) != 1 {
		t.Fatalf("LLM 调用次数 = %d, want 1", len(reqs))
	}
	if got, want := len(reqs[0]), len(history)+1; got != want {
		t.Fatalf("未超阈时不应压缩：请求消息数 = %d, want %d", got, want)
	}
}
