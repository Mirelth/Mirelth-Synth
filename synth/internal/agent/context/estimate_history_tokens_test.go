// estimate_history_tokens_test.go — EstimateHistoryTokens 单独测试文件
// （token_budget_test.go 已覆盖裁剪行为，此处只覆盖自动压缩使用的估算口径）
package context

import (
	"strings"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/core"
)

// TestEstimateHistoryTokens_CountsContent 纯 Content 口径：1 token ≈ 4 字符
func TestEstimateHistoryTokens_CountsContent(t *testing.T) {
	msgs := []core.Message{
		{Role: core.RoleUser, Content: strings.Repeat("a", 400)},
		{Role: core.RoleAssistant, Content: strings.Repeat("b", 200)},
	}
	if got := EstimateHistoryTokens(msgs); got != 150 {
		t.Fatalf("EstimateHistoryTokens = %d, want 150", got)
	}
}

// TestEstimateHistoryTokens_CountsToolCalls 与 EstimateTokens 的差异：
// 工具调用参数、多模态文本必须计入（ReAct 历史以工具调用为主）
func TestEstimateHistoryTokens_CountsToolCalls(t *testing.T) {
	msgs := []core.Message{
		{
			Role:    core.RoleAssistant,
			Content: "",
			ToolCalls: []core.ToolCall{
				// 2 + 2 + 396 = 400 字符 → 100 token
				{ID: "id", Name: "nm", Args: strings.Repeat("a", 396)},
			},
		},
	}
	if got := EstimateHistoryTokens(msgs); got != 100 {
		t.Fatalf("EstimateHistoryTokens = %d, want 100（应计入 ToolCalls）", got)
	}
	if legacy := EstimateTokens(msgs); legacy != 0 {
		t.Fatalf("EstimateTokens = %d, want 0（旧口径不计 ToolCalls）", legacy)
	}
}

// TestEstimateHistoryTokens_Empty 空历史为 0
func TestEstimateHistoryTokens_Empty(t *testing.T) {
	if got := EstimateHistoryTokens(nil); got != 0 {
		t.Fatalf("EstimateHistoryTokens(nil) = %d, want 0", got)
	}
}
