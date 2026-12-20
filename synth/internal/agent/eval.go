package agent

import (
	"context"
	agentkit "github.com/Mirelth/Mirelth-Synth/v9/synth/internal/eval/agentkit"
)

// Evaluator 评估器接口
type Evaluator = agentkit.Evaluator

// EvalInput 评估输入
type EvalInput = agentkit.EvalInput

// EvalResult 评估结果
type EvalResult = agentkit.EvalResult

// CriterionResult 标准评估结果
type CriterionResult = agentkit.CriterionResult

// EvalCase 评估用例
type EvalCase = agentkit.EvalCase

// EvalSuiteResult 评估套件结果
type EvalSuiteResult = agentkit.EvalSuiteResult

// CaseResult 用例结果
type CaseResult = agentkit.CaseResult

// ExactMatchEvaluator 精确匹配评估器
type ExactMatchEvaluator = agentkit.ExactMatchEvaluator

// ContainsEvaluator 包含关键词评估器
type ContainsEvaluator = agentkit.ContainsEvaluator

// ToolUsageEvaluator tool使用评估器
type ToolUsageEvaluator = agentkit.ToolUsageEvaluator

// CompositeMode 组合模式
type CompositeMode = agentkit.CompositeMode

// WeightedEvaluator 加权评估器
type WeightedEvaluator = agentkit.WeightedEvaluator

// CompositeEvaluator 组合评估器
type CompositeEvaluator = agentkit.CompositeEvaluator

// LLMEvaluator LLM 评估器
type LLMEvaluator = agentkit.LLMEvaluator

// 组合模式常量
const (
	CompositeAll      = agentkit.CompositeAll
	CompositeAny      = agentkit.CompositeAny
	CompositeWeighted = agentkit.CompositeWeighted
)

// evalAgentAdapter 将 agent.Agent 适配为 agentkit.Agent 接口
type evalAgentAdapter struct {
	a Agent
}

func (w *evalAgentAdapter) Run(ctx context.Context, input string) (*agentkit.Response, error) {
	msg := UserMessage(input)
	resp, err := w.a.Run(ctx, msg)
	if err != nil {
		return nil, err
	}

	// 转换 ToolCalls
	var toolCalls []agentkit.ToolCall
	for _, tc := range resp.ToolCalls {
		toolCalls = append(toolCalls, agentkit.ToolCall{
			Name: tc.Name,
			Args: tc.Args,
		})
	}

	return &agentkit.Response{
		Content:   resp.Content,
		ToolCalls: toolCalls,
	}, nil
}

// EvalRunner 评估运行器
type EvalRunner struct {
	evaluators []Evaluator
}

// NewEvalRunner 创建评估运行器
func NewEvalRunner(evaluators ...Evaluator) *EvalRunner {
	return &EvalRunner{
		evaluators: evaluators,
	}
}

// RunSuite 运行评估套件
func (r *EvalRunner) RunSuite(ctx context.Context, agent Agent, cases []EvalCase) (*EvalSuiteResult, error) {
	// 使用适配器将 agent.Agent 转换为 agentkit.Agent
	adapter := &evalAgentAdapter{a: agent}

	// 创建 agentkit.EvalRunner 并委托执行
	runner := agentkit.NewEvalRunner(r.evaluators...)
	return runner.RunSuite(ctx, adapter, cases)
}
