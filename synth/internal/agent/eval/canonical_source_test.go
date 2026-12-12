// canonical_source_test.go — agent 评估执行面单一事实源守卫（Batch 6 收敛）
//
// 收敛结果：Agent 行为评估器实现归属 internal/eval/agentkit（评估框架
// internal/eval 的评估执行面子包）；本包只保留类型别名、构造器转发与
// core.Agent 适配胶水，禁止再承载评估实现。
package eval

import (
	"reflect"
	"testing"
)

// canonicalEvalKitPath 评估执行面实现包的导入路径。
const canonicalEvalKitPath = "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/eval/agentkit"

// TestShimAliasesCanonicalEvalKit 断言本包导出类型均为 canonicalEvalKitPath 的类型别名。
func TestShimAliasesCanonicalEvalKit(t *testing.T) {
	types := map[string]reflect.Type{
		"Response":            reflect.TypeOf(Response{}),
		"ToolCall":            reflect.TypeOf(ToolCall{}),
		"EvalInput":           reflect.TypeOf(EvalInput{}),
		"EvalResult":          reflect.TypeOf(EvalResult{}),
		"CriterionResult":     reflect.TypeOf(CriterionResult{}),
		"EvalCase":            reflect.TypeOf(EvalCase{}),
		"EvalSuiteResult":     reflect.TypeOf(EvalSuiteResult{}),
		"CaseResult":          reflect.TypeOf(CaseResult{}),
		"ExactMatchEvaluator": reflect.TypeOf(ExactMatchEvaluator{}),
		"ContainsEvaluator":   reflect.TypeOf(ContainsEvaluator{}),
		"ToolUsageEvaluator":  reflect.TypeOf(ToolUsageEvaluator{}),
		"WeightedEvaluator":   reflect.TypeOf(WeightedEvaluator{}),
		"CompositeEvaluator":  reflect.TypeOf(CompositeEvaluator{}),
		"LLMEvaluator":        reflect.TypeOf(LLMEvaluator{}),
		"EvalRunner":          reflect.TypeOf(EvalRunner{}),
	}
	for name, typ := range types {
		if got := typ.PkgPath(); got != canonicalEvalKitPath {
			t.Errorf("%s 应为 %s 的类型别名，实际归属 %s：本包不得再承载实现", name, canonicalEvalKitPath, got)
		}
	}
}
