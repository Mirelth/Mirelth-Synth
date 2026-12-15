package eval

import (
	"context"
	"strings"
	"testing"
)

// RunTest 将 EvalSet 接入标准 `go test`，为每条用例创建子测试并输出可读失败原因。
// 若总通过率低于 set.MinPassRate 或命中 Baseline 回归，则标记测试失败。
func RunTest(t *testing.T, target Target, set *EvalSet, opts ...RunnerOption) *Report {
	t.Helper()
	runner := NewSuiteRunner(opts...)
	report, err := runner.Run(context.Background(), target, set)
	if err != nil {
		t.Fatalf("eval: 执行评测失败: %v", err)
	}

	for _, cr := range report.Cases {
		cr := cr
		subName := cr.ID
		if cr.Name != "" {
			subName = cr.ID + "/" + cr.Name
		}
		t.Run(subName, func(t *testing.T) {
			t.Helper()
			if cr.Passed {
				return
			}
			var reasons []string
			if cr.Error != "" {
				reasons = append(reasons, "error: "+cr.Error)
			}
			for _, g := range cr.Grades {
				if !g.Passed {
					reasons = append(reasons, g.Grader+": "+g.Reason)
				}
			}
			t.Errorf("用例 %s 未通过: %s (tools=%v)", cr.ID, strings.Join(reasons, "; "), toolNames(cr.Output.ToolCalls))
		})
	}

	if set.MinPassRate > 0 && report.PassRate+1e-9 < set.MinPassRate {
		t.Errorf("eval: %s 通过率 %.1f%% 低于门槛 %.1f%%",
			set.Name, report.PassRate*100, set.MinPassRate*100)
	}
	if report.Regression != nil && report.Regression.Regressed {
		t.Errorf("eval: %s 检测到基线回归: %s (regressed=%v)",
			set.Name, report.Regression.Summary, report.Regression.RegressedCases)
	}
	return report
}

func toolNames(calls []ToolInvocation) []string {
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		out = append(out, c.Name)
	}
	return out
}
