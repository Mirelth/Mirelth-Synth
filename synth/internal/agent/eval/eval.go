// Package eval 为 Agent 评估执行面的兼容入口。
//
// v8.0 Batch 6 收敛：五类评估器（匹配/包含/工具使用/组合/LLM 判定）与套件
// 执行器实现已归属 internal/eval/agentkit（评估框架 internal/eval 的执行面
// 子包）；本包仅保留类型别名、常量转发、构造器转发与 core.Agent 适配胶水，
// 不再承载评估逻辑。
//
// Deprecated: 请改用 internal/eval/agentkit。
// Removed in v9.0.
package eval

import (
	agentkit "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/eval/agentkit"
)

// 组合模式常量（转发）。
const (
	CompositeAll      = agentkit.CompositeAll
	CompositeAny      = agentkit.CompositeAny
	CompositeWeighted = agentkit.CompositeWeighted
)

type (
	// Response Agent 响应。
	Response = agentkit.Response
	// ToolCall 工具调用记录。
	ToolCall = agentkit.ToolCall
	// Evaluator 评估器接口。
	Evaluator = agentkit.Evaluator
	// EvalInput 评估输入。
	EvalInput = agentkit.EvalInput
	// EvalResult 评估结果。
	EvalResult = agentkit.EvalResult
	// CriterionResult 单项判据结果。
	CriterionResult = agentkit.CriterionResult
	// EvalCase 评估用例。
	EvalCase = agentkit.EvalCase
	// EvalSuiteResult 套件结果。
	EvalSuiteResult = agentkit.EvalSuiteResult
	// CaseResult 单用例结果。
	CaseResult = agentkit.CaseResult
	// ExactMatchEvaluator 精确匹配评估器。
	ExactMatchEvaluator = agentkit.ExactMatchEvaluator
	// ContainsEvaluator 关键词包含评估器。
	ContainsEvaluator = agentkit.ContainsEvaluator
	// ToolUsageEvaluator 工具使用评估器。
	ToolUsageEvaluator = agentkit.ToolUsageEvaluator
	// CompositeMode 组合模式。
	CompositeMode = agentkit.CompositeMode
	// WeightedEvaluator 加权评估器。
	WeightedEvaluator = agentkit.WeightedEvaluator
	// CompositeEvaluator 组合评估器。
	CompositeEvaluator = agentkit.CompositeEvaluator
	// LLMEvaluator LLM 判定评估器。
	LLMEvaluator = agentkit.LLMEvaluator
	// Agent 评估执行的 Agent 窄投影。
	Agent = agentkit.Agent
	// EvalRunner 套件执行器。
	EvalRunner = agentkit.EvalRunner
)

// NewEvalRunner 构造套件执行器。
func NewEvalRunner(evaluators ...Evaluator) *EvalRunner {
	return agentkit.NewEvalRunner(evaluators...)
}

// 编译期断言：别名层与实现接口保持一致（Evaluate 签名漂移即编译失败）。
var _ Evaluator = (*ExactMatchEvaluator)(nil)
