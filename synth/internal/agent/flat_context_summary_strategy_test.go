// summary_strategy_test.go — 摘要压缩策略测试（v3.4-2）
package agent

import (
	"strings"
	"testing"
)

func msgs(roles []Role) []Message {
	out := make([]Message, 0, len(roles))
	for i, r := range roles {
		out = append(out, Message{Role: r, Content: "msg-" + string(r) + "-" + string(rune('a'+i))})
	}
	return out
}

// TestSummarizingStrategy_TrimsWithGoal 验证超出窗口时：
// 保留系统消息与首个用户目标，中间历史折叠为摘要标记，并保留最近 N 条。
func TestSummarizingStrategy_TrimsWithGoal(t *testing.T) {
	s := NewSummarizingStrategy(6)
	history := append(
		[]Message{{Role: RoleSystem, Content: "system"}},
		msgs([]Role{RoleUser, RoleAssistant, RoleUser, RoleTool, RoleAssistant, RoleUser, RoleTool, RoleUser})...,
	)

	got := s.Trim(history, 6)
	if len(got) > 6 {
		t.Fatalf("裁剪后 len = %d, want <= 6", len(got))
	}
	// 系统消息保留
	if got[0].Role != RoleSystem {
		t.Errorf("应保留系统消息, got %+v", got[0])
	}
	// 目标（首条 user 消息）保留
	foundGoal := false
	for _, m := range got {
		if m.Role == RoleUser && strings.Contains(m.Content, "msg-user-a") {
			foundGoal = true
		}
	}
	if !foundGoal {
		t.Errorf("应保留首个用户目标 msg-user-a, got %+v", got)
	}
	// 压缩标记存在
	foundSummary := false
	for _, m := range got {
		if strings.Contains(m.Content, "已压缩") {
			foundSummary = true
		}
	}
	if !foundSummary {
		t.Errorf("应包含压缩标记, got %+v", got)
	}
}

// TestSummarizingStrategy_WithinLimit 验证未超限时原样返回。
func TestSummarizingStrategy_WithinLimit(t *testing.T) {
	s := NewSummarizingStrategy(10)
	history := msgs([]Role{RoleUser, RoleAssistant, RoleUser})
	got := s.Trim(history, 10)
	if len(got) != len(history) {
		t.Fatalf("未超限不应裁剪, len = %d, want %d", len(got), len(history))
	}
}

// TestSummarizingStrategy_NoSystem 验证无系统消息时仅保留目标+最近。
func TestSummarizingStrategy_NoSystem(t *testing.T) {
	s := NewSummarizingStrategy(4)
	history := msgs([]Role{RoleUser, RoleAssistant, RoleUser, RoleAssistant, RoleUser, RoleTool, RoleUser})
	got := s.Trim(history, 4)
	if len(got) > 4 {
		t.Fatalf("裁剪后 len = %d, want <= 4", len(got))
	}
	foundGoal := false
	for _, m := range got {
		if m.Role == RoleUser && strings.Contains(m.Content, "msg-user-a") {
			foundGoal = true
		}
	}
	if !foundGoal {
		t.Errorf("无系统消息时也应保留目标, got %+v", got)
	}
}

// TestSummarizingStrategy_KeepsNewestMessage 回归（Phase2 P0-3）：
// 折叠标记占用保留位，末尾截断不得裁掉最新的消息——否则「保留最近 N 条」被破坏。
func TestSummarizingStrategy_KeepsNewestMessage(t *testing.T) {
	s := NewSummarizingStrategy(6)
	history := append(
		[]Message{{Role: RoleSystem, Content: "system"}},
		msgs([]Role{
			RoleUser, RoleAssistant, RoleUser, RoleAssistant,
			RoleUser, RoleAssistant, RoleUser,
		})...,
	)
	newest := history[len(history)-1]

	got := s.Trim(history, 6)
	if len(got) > 6 {
		t.Fatalf("裁剪后 len = %d, want <= 6", len(got))
	}
	if last := got[len(got)-1]; last.Content != newest.Content {
		t.Fatalf("末条应为最新消息 %q, got %q", newest.Content, last.Content)
	}
}
