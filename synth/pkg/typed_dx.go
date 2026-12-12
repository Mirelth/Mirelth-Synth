// Stability: Experimental — 泛型 DX（NewTypedTool / RunTyped / RunContext）为 v8 新增，
// 签名可能随使用反馈微调；底层 Tool / Agent 契约保持 Stable。
package synth

import (
	"context"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/internal/typeddx"
)

// NewTypedTool 由强类型函数构造 Tool，消除手写 JSON Schema 与 map[string]any 样板代码。
//
// In 为 struct 时，字段 json / jsonschema tag 会经 SchemaFromStruct 自动生成 Parameters；
// Execute 将入参反序列化为 In 并按 Schema 校验，业务函数的 Out 序列化后作为结果返回
// （Out 为 string / []byte 时直接透传）。
func NewTypedTool[In, Out any](name, desc string, fn func(context.Context, In) (Out, error)) Tool {
	return typeddx.NewTypedTool(name, desc, fn)
}

// RunTyped 运行 Agent 并把最终文本解码为强类型 T。
//
// T 为 struct（或 *struct）时按 SchemaFromStruct 生成 Schema 并校验；
// JSON 解码或 Schema 校验失败会把错误反馈给 Agent 并自动重试，重试次数有上限。
func RunTyped[T any](ctx context.Context, agent Agent, input Message) (T, error) {
	return typeddx.RunTyped[T](ctx, agent, input)
}

// RunContext 是带强类型依赖的 Agent 运行上下文。
// 嵌入 context.Context，可直接作为 ctx 传入 Agent / Tool；Deps 承载业务依赖，
// 便于单元测试注入替身与业务解耦。
type RunContext[Deps any] = typeddx.RunContext[Deps]

// NewRunContext 构造 RunContext；ctx 为 nil 时回退到 context.Background()。
func NewRunContext[Deps any](ctx context.Context, deps Deps) *RunContext[Deps] {
	return typeddx.NewRunContext(ctx, deps)
}
