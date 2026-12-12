// Package typeddx 是 synth/pkg 与 synth/pkg/core 共用的泛型 DX 实现：
// NewTypedTool / RunTyped / RunContext。
//
// 放在 pkg/internal 下，避免在公共 API 中额外暴露实现细节；两个公共入口
// （synth/pkg 与 synth/pkg/core）各自提供薄泛型包装，保证两份 API 行为一致。
package typeddx

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/llm"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/tools"
)

// maxRunTypedRetries 是 RunTyped 校验失败后的自动重试上限（不含首试）。
// 首试 + 2 次重试 = 最多 3 次 Agent 调用，避免无限重试。
const maxRunTypedRetries = 2

// ===== NewTypedTool =====

// typedTool 是基于泛型函数工具实现的 tools.Tool。
type typedTool[In, Out any] struct {
	name        string
	description string
	fn          func(context.Context, In) (Out, error)
	schema      *llm.SchemaDef
	parameters  json.RawMessage
}

// NewTypedTool 由强类型函数构造 tools.Tool：
//   - 从 In 的 struct tag 自动生成 JSON Schema（Parameters）；
//   - Execute 时把 JSON 入参反序列化为 In，并按 Schema 校验；
//   - 业务函数的 Out 序列化后作为工具结果返回（string/[]byte 直接透传）。
func NewTypedTool[In, Out any](name, desc string, fn func(context.Context, In) (Out, error)) tools.Tool {
	schema := schemaForType[In]()
	params := json.RawMessage(`{"type":"object","properties":{},"additionalProperties":true}`)
	if schema != nil {
		if raw, err := json.Marshal(schema.Schema); err == nil {
			params = raw
		}
	}
	return &typedTool[In, Out]{
		name:        name,
		description: desc,
		fn:          fn,
		schema:      schema,
		parameters:  params,
	}
}

// Name 实现 tools.Tool。
func (t *typedTool[In, Out]) Name() string { return t.name }

// Description 实现 tools.Tool。
func (t *typedTool[In, Out]) Description() string { return t.description }

// Parameters 实现 tools.Tool，返回自动生成的 JSON Schema。
func (t *typedTool[In, Out]) Parameters() json.RawMessage { return t.parameters }

// Execute 实现 tools.Tool：反序列化 → 校验 → 调用强类型函数 → 序列化输出。
func (t *typedTool[In, Out]) Execute(ctx context.Context, args json.RawMessage) (*tools.Result, error) {
	var in In
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return tools.NewErrorResult(fmt.Sprintf("tool %q: invalid arguments: %v", t.name, err)), nil
		}
	}

	if t.schema != nil {
		raw := args
		if len(raw) == 0 {
			raw = json.RawMessage("{}")
		}
		if errs := llm.ValidateAgainstSchema(raw, t.schema); len(errs) > 0 {
			return tools.NewErrorResult(fmt.Sprintf("tool %q: invalid arguments: %s", t.name, joinValidationErrors(errs))), nil
		}
	}

	if t.fn == nil {
		return tools.NewErrorResult(fmt.Sprintf("tool %q: handler is nil", t.name)), nil
	}

	out, err := t.fn(ctx, in)
	if err != nil {
		return tools.NewErrorResult(fmt.Sprintf("tool %q: %v", t.name, err)), nil
	}
	return marshalTypedResult(t.name, out)
}

// marshalTypedResult 将强类型输出转换为工具结果。
func marshalTypedResult[Out any](name string, out Out) (*tools.Result, error) {
	switch v := any(out).(type) {
	case string:
		return tools.NewResult(v), nil
	case []byte:
		return tools.NewResult(string(v)), nil
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return tools.NewErrorResult(fmt.Sprintf("tool %q: marshal output: %v", name, err)), nil
	}
	return tools.NewResult(string(raw)), nil
}

// ===== RunTyped =====

// RunTyped 运行 Agent 并把最终文本解码为强类型 T。
//
// 若 T 为 struct（或指向 struct 的指针），会经 SchemaFromStruct 生成 Schema 并校验；
// 解码或校验失败时把错误反馈给 Agent 并自动重试，最多 maxRunTypedRetries 次。
func RunTyped[T any](ctx context.Context, ag agent.Agent, input agent.Message) (T, error) {
	var zero T
	if ag == nil {
		return zero, fmt.Errorf("runtyped: agent must not be nil")
	}

	schema := schemaForType[T]()
	instruction := structuredInstruction(schema)

	var (
		lastErr   error
		lastRaw   string
		attempted int
	)
	for attempt := 0; attempt <= maxRunTypedRetries; attempt++ {
		attempted++
		msg := input
		msg.Content = composePrompt(input.Content, instruction, attempt, lastErr, lastRaw)

		resp, err := ag.Run(ctx, msg)
		if err != nil {
			return zero, fmt.Errorf("runtyped: agent run failed: %w", err)
		}
		if resp == nil {
			lastErr = fmt.Errorf("agent returned nil response")
			lastRaw = ""
			continue
		}

		raw, err := extractJSON(resp.Content)
		if err != nil {
			lastErr = err
			lastRaw = truncate(resp.Content, 2000)
			continue
		}

		if schema != nil {
			if errs := llm.ValidateAgainstSchema(raw, schema); len(errs) > 0 {
				lastErr = fmt.Errorf("schema validation failed: %s", joinValidationErrors(errs))
				lastRaw = truncate(string(raw), 2000)
				continue
			}
		}

		var out T
		if err := json.Unmarshal(raw, &out); err != nil {
			lastErr = fmt.Errorf("decode typed output: %w", err)
			lastRaw = truncate(string(raw), 2000)
			continue
		}
		return out, nil
	}

	return zero, fmt.Errorf("runtyped: failed after %d attempt(s): %w", attempted, lastErr)
}

// composePrompt 在原始输入上追加结构化输出指令（首试）或纠错反馈（重试）。
func composePrompt(base, instruction string, attempt int, lastErr error, lastRaw string) string {
	var b strings.Builder
	b.WriteString(base)
	if instruction != "" {
		b.WriteString("\n\n")
		b.WriteString(instruction)
	}
	if attempt > 0 && lastErr != nil {
		b.WriteString("\n\n上一次输出不符合要求：")
		b.WriteString(lastErr.Error())
		if lastRaw != "" {
			b.WriteString("\n上次输出：\n")
			b.WriteString(lastRaw)
		}
		b.WriteString("\n请修正并只输出符合要求的 JSON。")
	}
	return b.String()
}

// structuredInstruction 生成结构化输出指令。
func structuredInstruction(schema *llm.SchemaDef) string {
	if schema == nil {
		return "请只输出合法 JSON，不要输出解释或 Markdown 代码块。"
	}
	raw, err := json.Marshal(schema.Schema)
	if err != nil {
		return "请只输出合法 JSON，不要输出解释或 Markdown 代码块。"
	}
	return "你是一个结构化输出助手。请只输出一个符合以下 JSON Schema 的 JSON 值，" +
		"不要输出解释或 Markdown 代码块。\nSchema:\n" + string(raw)
}

// extractJSON 从 Agent 文本输出中提取 JSON 值：支持纯 JSON、Markdown 代码块与前后夹杂说明。
func extractJSON(content string) (json.RawMessage, error) {
	s := strings.TrimSpace(content)
	if s == "" {
		return nil, fmt.Errorf("response is empty")
	}

	// 去掉 ``` / ```json 代码块围栏
	if strings.HasPrefix(s, "```") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		} else {
			s = strings.TrimPrefix(s, "```")
		}
		if j := strings.LastIndex(s, "```"); j >= 0 {
			s = s[:j]
		}
		s = strings.TrimSpace(s)
	}

	if json.Valid([]byte(s)) {
		return json.RawMessage(s), nil
	}

	start := strings.IndexAny(s, "{[")
	if start < 0 {
		return nil, fmt.Errorf("response does not contain JSON")
	}
	end := strings.LastIndexAny(s, "}]")
	if end < start {
		return nil, fmt.Errorf("response contains an incomplete JSON value")
	}
	candidate := strings.TrimSpace(s[start : end+1])
	if !json.Valid([]byte(candidate)) {
		return nil, fmt.Errorf("response does not contain valid JSON")
	}
	return json.RawMessage(candidate), nil
}

// joinValidationErrors 汇总校验错误信息（带路径）。
func joinValidationErrors(errs []llm.ValidationError) string {
	parts := make([]string, 0, len(errs))
	for _, e := range errs {
		parts = append(parts, e.Error())
	}
	return strings.Join(parts, "; ")
}

// truncate 截断过长文本，避免错误反馈提示词爆炸。
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "...(truncated)"
}

// ===== 类型 Schema 推导 =====

// schemaForType 为泛型类型参数生成 JSON Schema。
// 仅 struct（或 *struct）可生成有意义的 Schema；标量/切片/interface 返回 nil，
// 此时 RunTyped 只做 JSON 解码，NewTypedTool 使用宽松的 object Schema。
func schemaForType[T any]() *llm.SchemaDef {
	var zero T
	t := reflect.TypeOf(zero)
	if t == nil {
		return nil
	}
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	return llm.SchemaFromStruct(zero)
}

// ===== RunContext =====

// RunContext 是带强类型依赖的 Agent 运行上下文。
//
// 它嵌入 context.Context，因此可直接作为 ctx 传入 Agent/Tool；
// Deps 承载业务依赖（数据库、配置、租户信息等），便于单元测试注入替身。
type RunContext[Deps any] struct {
	context.Context
	Deps Deps
}

// NewRunContext 构造 RunContext；ctx 为 nil 时回退到 context.Background()。
func NewRunContext[Deps any](ctx context.Context, deps Deps) *RunContext[Deps] {
	if ctx == nil {
		ctx = context.Background()
	}
	return &RunContext[Deps]{Context: ctx, Deps: deps}
}
