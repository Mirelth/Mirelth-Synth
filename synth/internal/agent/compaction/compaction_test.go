// compaction_test.go — 自动上下文压缩单测（Phase2 P0-3）
//
// 覆盖：阈值触发/不触发边界、压缩后 system prompt 与任务目标保留、
// 少量超大消息回落 token 预算、压缩边界上的工具调用配对修复、空历史。
package compaction

import (
	"strings"
	"testing"

	agentcontext "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/context"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/core"
)

// padded 构造内容长度固定为 size 的消息（用于精确控制 token 估算）
func padded(role core.Role, prefix string, size int) core.Message {
	content := prefix
	if pad := size - len(content); pad > 0 {
		content += strings.Repeat("x", pad)
	}
	return core.Message{Role: role, Content: content}
}

// toolMsg 构造带 tool_call_id 的工具结果消息
func toolMsg(id, content string) core.Message {
	return core.Message{
		Role:     core.RoleTool,
		Content:  content,
		Metadata: core.Metadata{Extra: map[string]string{"tool_call_id": id}},
	}
}

// containsContent 判断消息序列中是否存在包含 sub 的内容
func containsContent(msgs []core.Message, sub string) bool {
	for i := range msgs {
		if strings.Contains(msgs[i].Content, sub) {
			return true
		}
	}
	return false
}

// spyStrategy 记录被调用的裁剪策略
type spyStrategy struct {
	called      bool
	maxMessages int
}

func (s *spyStrategy) Trim(messages []core.Message, maxMessages int) []core.Message {
	s.called = true
	s.maxMessages = maxMessages
	return messages
}

func TestCompactor_ImplementsContextStrategy(t *testing.T) {
	var _ agentcontext.Strategy = New(Config{})
}

func TestNew_DefaultValues(t *testing.T) {
	c := New(Config{})
	if got := c.Config().ThresholdTokens; got != DefaultThresholdTokens {
		t.Fatalf("ThresholdTokens = %d, want %d", got, DefaultThresholdTokens)
	}
	if got := c.Config().KeepRecentTurns; got != DefaultKeepRecentTurns {
		t.Fatalf("KeepRecentTurns = %d, want %d", got, DefaultKeepRecentTurns)
	}
	if c.Config().Strategy == nil {
		t.Fatal("默认压缩策略不应为 nil")
	}
	if c.Config().Budget == nil {
		t.Fatal("默认预算兜底策略不应为 nil")
	}
}

// TestShouldCompact_ThresholdBoundary 阈值边界：等于阈值不触发，超过即触发。
func TestShouldCompact_ThresholdBoundary(t *testing.T) {
	c := New(Config{ThresholdTokens: 100})

	// 400 字符 / 4 = 100 token，恰好等于阈值 → 不触发
	atLimit := []core.Message{{Role: core.RoleUser, Content: strings.Repeat("a", 400)}}
	if c.ShouldCompact(atLimit) {
		t.Fatal("恰好等于阈值时不应触发压缩")
	}

	// 404 字符 / 4 = 101 token → 触发
	overLimit := []core.Message{{Role: core.RoleUser, Content: strings.Repeat("a", 404)}}
	if !c.ShouldCompact(overLimit) {
		t.Fatal("超过阈值时应触发压缩")
	}

	if c.ShouldCompact(nil) {
		t.Fatal("空历史不应触发压缩")
	}
}

// TestCompact_PreservesSystemGoalAndRecent 压缩后保留 system prompt、原始任务目标与最近消息。
func TestCompact_PreservesSystemGoalAndRecent(t *testing.T) {
	c := New(Config{ThresholdTokens: 300, KeepRecentTurns: 2})

	history := []core.Message{
		{Role: core.RoleSystem, Content: "系统提示词"},
		{Role: core.RoleUser, Content: "原始任务目标"},
	}
	for i := 0; i < 10; i++ {
		history = append(history, padded(core.RoleAssistant, "中间步骤", 200))
	}
	history = append(history, core.Message{Role: core.RoleUser, Content: "最后一问"})

	if !c.ShouldCompact(history) {
		t.Fatal("构造的历史应超过阈值")
	}

	out := c.Compact(history)

	if len(out) >= len(history) {
		t.Fatalf("压缩后消息数 = %d，应少于原始 %d", len(out), len(history))
	}
	if out[0].Content != "系统提示词" {
		t.Fatalf("首条应为 system prompt，得到 %q", out[0].Content)
	}
	if !containsContent(out, "原始任务目标") {
		t.Fatal("压缩后应保留原始任务目标")
	}
	if !containsContent(out, "[上下文已压缩") {
		t.Fatal("压缩后应存在压缩摘要标记")
	}
	if last := out[len(out)-1]; last.Content != "最后一问" {
		t.Fatalf("末条应为最近消息，得到 %q", last.Content)
	}
	if tokens := agentcontext.EstimateHistoryTokens(out); tokens > c.Config().ThresholdTokens {
		t.Fatalf("压缩后 token = %d，应不超过阈值 %d", tokens, c.Config().ThresholdTokens)
	}
}

// TestTrim_NotTriggeredBelowThreshold 未超阈时原样返回，且委托下游策略（含 maxMessages 透传）。
func TestTrim_NotTriggeredBelowThreshold(t *testing.T) {
	msgs := []core.Message{{Role: core.RoleUser, Content: "hi"}}

	out := New(Config{ThresholdTokens: 1000}).Trim(msgs, 0)
	if len(out) != 1 || out[0].Content != "hi" {
		t.Fatalf("未超阈时应原样返回，得到 %+v", out)
	}

	spy := &spyStrategy{}
	_ = New(Config{ThresholdTokens: 1000, Delegate: spy}).Trim(msgs, 7)
	if !spy.called {
		t.Fatal("未超阈时应委托下游策略")
	}
	if spy.maxMessages != 7 {
		t.Fatalf("委托策略 maxMessages = %d，want 7", spy.maxMessages)
	}
}

// TestTrim_TriggeredAboveThreshold 超阈时 Trim 执行压缩而非委托。
func TestTrim_TriggeredAboveThreshold(t *testing.T) {
	c := New(Config{ThresholdTokens: 50, KeepRecentTurns: 1})
	history := []core.Message{
		{Role: core.RoleSystem, Content: "sys"},
		{Role: core.RoleUser, Content: "目标"},
	}
	for i := 0; i < 6; i++ {
		history = append(history, padded(core.RoleAssistant, "步骤", 100))
	}

	out := c.Trim(history, 0)
	if !containsContent(out, "[上下文已压缩") {
		t.Fatal("超阈时 Trim 应触发压缩")
	}
}

// TestCompact_FewHugeMessages_FallsBackToBudget 少量超大消息无法条数压缩时回落到 token 预算。
func TestCompact_FewHugeMessages_FallsBackToBudget(t *testing.T) {
	c := New(Config{ThresholdTokens: 100})

	history := []core.Message{
		{Role: core.RoleSystem, Content: "sys"},
		{Role: core.RoleUser, Content: strings.Repeat("a", 4000)},
		{Role: core.RoleAssistant, Content: strings.Repeat("b", 4000)},
	}

	out := c.Compact(history)
	if tokens := agentcontext.EstimateHistoryTokens(out); tokens > c.Config().ThresholdTokens {
		t.Fatalf("压缩后 token = %d，应不超过阈值 %d", tokens, c.Config().ThresholdTokens)
	}
	if out[0].Content != "sys" {
		t.Fatalf("token 预算兜底应保留 system 消息，得到 %q", out[0].Content)
	}
	if len(out) >= len(history) {
		t.Fatalf("压缩后消息数 = %d，应少于原始 %d", len(out), len(history))
	}
}

// TestCompact_DropsOrphanToolMessages 压缩边界落在工具消息上时清除孤儿工具结果。
func TestCompact_DropsOrphanToolMessages(t *testing.T) {
	c := New(Config{ThresholdTokens: 100, KeepRecentTurns: 1})

	// 索引：0 system / 1 goal / 2 assistant(old call) / 3 tool(old)
	//       4 assistant(填充) / 5 tool(孤儿，其 assistant 已被裁掉) / 6 assistant(最近)
	history := []core.Message{
		{Role: core.RoleSystem, Content: "sys"},
		{Role: core.RoleUser, Content: "目标"},
		{
			Role:    core.RoleAssistant,
			Content: "早期推理",
			ToolCalls: []core.ToolCall{
				{ID: "old", Name: "search", Args: "{}"},
			},
		},
		toolMsg("old", "早期工具结果"),
		padded(core.RoleAssistant, "填充", 400),
		toolMsg("mid", "孤儿工具结果"),
		{Role: core.RoleAssistant, Content: "最近一轮"},
	}

	out := c.Compact(history)
	for i := range out {
		if out[i].Role == core.RoleTool && out[i].Content == "孤儿工具结果" {
			t.Fatal("压缩后不应保留没有对应 assistant 工具调用的孤儿工具结果")
		}
	}
	if last := out[len(out)-1]; last.Content != "最近一轮" {
		t.Fatalf("末条应为最近消息，得到 %q", last.Content)
	}
}

// TestCompact_KeepsCompleteToolPair 压缩窗口内的完整工具调用配对必须保留。
func TestCompact_KeepsCompleteToolPair(t *testing.T) {
	c := New(Config{ThresholdTokens: 100, KeepRecentTurns: 1})

	history := []core.Message{
		{Role: core.RoleSystem, Content: "sys"},
		{Role: core.RoleUser, Content: "目标"},
		padded(core.RoleAssistant, "早期填充", 400),
		{Role: core.RoleAssistant, Content: "调用搜索"},
	}
	history[3].ToolCalls = []core.ToolCall{{ID: "keep", Name: "search", Args: "{}"}}
	history = append(history, toolMsg("keep", "保留的工具结果"))

	out := c.Compact(history)
	if !containsContent(out, "保留的工具结果") {
		t.Fatal("完整配对（assistant 工具调用 + 工具结果）应全部保留")
	}
	hasCall := false
	for i := range out {
		for _, tc := range out[i].ToolCalls {
			if tc.ID == "keep" {
				hasCall = true
			}
		}
	}
	if !hasCall {
		t.Fatal("保留工具结果时其 assistant 工具调用也必须保留")
	}
}

// TestCompact_EmptyHistory 空历史不 panic、原样返回。
func TestCompact_EmptyHistory(t *testing.T) {
	c := New(Config{})
	if out := c.Compact(nil); len(out) != 0 {
		t.Fatalf("空历史应返回空，得到 %d 条", len(out))
	}
	if out := c.Trim(nil, 0); len(out) != 0 {
		t.Fatalf("空历史 Trim 应返回空，得到 %d 条", len(out))
	}
}
