// v9_cut_scope_test.go — v9.0「伞包 pkg 已移除符号」防回流断言。
//
// 全部 Phase 3/4 裁切符号（cluster / debate / multi_agent / learning /
// DAGWorkflow / WorkflowExecution / worldmodel）已从伞包 synth/pkg 导出面移除，
// 本测试锁死 100% 防回流（对齐 v8_cut_scope_test.go）。
package synth

import (
	"os"
	"sort"
	"strings"
	"testing"
)

const v9CutScopePath = "v9_cut_scope.txt"

var v9CutScopeHeaderKeywords = []string{"事实来源", "维护者", "Phase 3/4", "synth/pkg/{core"}

func loadV9CutScope(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(v9CutScopePath)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", v9CutScopePath, err)
	}
	content := string(raw)
	for _, kw := range v9CutScopeHeaderKeywords {
		if !strings.Contains(content, kw) {
			t.Errorf("%s 头部缺少纪律关键字 %q", v9CutScopePath, kw)
		}
	}
	seen := make(map[string]bool)
	var out []string
	for idx, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if seen[line] {
			t.Errorf("%s 第 %d 行存在重复符号 %q", v9CutScopePath, idx+1, line)
			continue
		}
		seen[line] = true
		out = append(out, line)
	}
	if len(out) == 0 {
		t.Fatalf("%s 未登记任何符号", v9CutScopePath)
	}
	return out
}

func TestV9CutScopeFullyRemoved(t *testing.T) {
	scope := loadV9CutScope(t)
	exports := collectPkgExportedSymbols(t)

	var resurrected []string
	for _, name := range scope {
		if _, ok := exports[name]; ok {
			resurrected = append(resurrected, name)
		}
	}
	if len(resurrected) > 0 {
		sort.Strings(resurrected)
		t.Errorf("v9.0 已移除清单中有 %d 个符号回流到 pkg/ 导出面:\n  %s",
			len(resurrected), strings.Join(resurrected, "\n  "))
		return
	}
	t.Logf("v9.0 瘦身防回流通过：%d 个已移除符号均不在 pkg/ 导出面", len(scope))
}
