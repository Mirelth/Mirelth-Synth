// Stability: Experimental — 泛型 DX（NewTypedTool / RunTyped / RunContext）为 v8 新增，
// 与 synth/pkg 的同名 API 行为一致，便于轻量入口使用。
package core

import (
	"context"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/internal/typeddx"
)

// NewTypedTool 由强类型函数构造 Tool，自动从 In 的 struct tag 生成 JSON Schema，
// 入参反序列化并按 Schema 校验，Out 序列化后作为工具结果返回。
func NewTypedTool[In, Out any](name, desc string, fn func(context.Context, In) (Out, error)) Tool {
	return typeddx.NewTypedTool(name, desc, fn)
}

// RunTyped 运行 Agent 并把最终文本解码为强类型 T，校验失败带错误信息自动重试（有上限）。
func RunTyped[T any](ctx context.Context, agent Agent, input Message) (T, error) {
	return typeddx.RunTyped[T](ctx, agent, input)
}

// RunContext 是带强类型依赖的 Agent 运行上下文，嵌入 context.Context 并承载 Deps。
type RunContext[Deps any] = typeddx.RunContext[Deps]

// NewRunContext 构造 RunContext；ctx 为 nil 时回退到 context.Background()。
func NewRunContext[Deps any](ctx context.Context, deps Deps) *RunContext[Deps] {
	return typeddx.NewRunContext(ctx, deps)
}
