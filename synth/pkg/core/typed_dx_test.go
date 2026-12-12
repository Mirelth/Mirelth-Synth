package core_test

import (
	"context"
	"encoding/json"
	"testing"

	core "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/core"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/testutil"
)

type coreTdxArgs struct {
	Query string `json:"query"`
	TopK  int    `json:"top_k,omitempty"`
}

type coreTdxOut struct {
	Answer string `json:"answer"`
}

// TestCoreNewTypedTool 验证轻量 core 包导出 NewTypedTool 且行为一致。
func TestCoreNewTypedTool(t *testing.T) {
	tool := core.NewTypedTool("search", "检索",
		func(_ context.Context, in coreTdxArgs) (coreTdxOut, error) {
			return coreTdxOut{Answer: in.Query}, nil
		})

	var schema struct {
		Type       string                    `json:"type"`
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(tool.Parameters(), &schema); err != nil {
		t.Fatalf("Parameters() 不是合法 JSON: %v", err)
	}
	if schema.Properties["query"]["type"] != "string" {
		t.Errorf("query.type = %v, want string", schema.Properties["query"]["type"])
	}

	res, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"synth"}`))
	if err != nil || res.IsError {
		t.Fatalf("Execute = (%+v, %v)", res, err)
	}
	var out coreTdxOut
	if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
		t.Fatalf("输出不是合法 JSON: %v", err)
	}
	if out.Answer != "synth" {
		t.Errorf("Answer = %q, want synth", out.Answer)
	}
}

// TestCoreRunTyped 验证轻量 core 包导出 RunTyped。
func TestCoreRunTyped(t *testing.T) {
	mock := testutil.NewMockProvider(`{"answer":"42"}`)
	ag, err := core.NewAgent("core-bot", "回答助手", mock, core.WithMaxTurns(2))
	if err != nil {
		t.Fatalf("NewAgent: %v", err)
	}

	got, err := core.RunTyped[coreTdxOut](context.Background(), ag, core.UserMessage("答案？"))
	if err != nil {
		t.Fatalf("RunTyped: %v", err)
	}
	if got.Answer != "42" {
		t.Errorf("Answer = %q, want 42", got.Answer)
	}
}

// TestCoreRunContext 验证轻量 core 包导出 RunContext。
func TestCoreRunContext(t *testing.T) {
	type deps struct{ Tenant string }
	rc := core.NewRunContext(context.Background(), deps{Tenant: "acme"})
	if rc.Deps.Tenant != "acme" {
		t.Errorf("Deps.Tenant = %q, want acme", rc.Deps.Tenant)
	}
	if rc.Err() != nil {
		t.Errorf("Err() = %v, want nil", rc.Err())
	}
}

// TestCoreTypedToolValidationError 验证 core 侧同样返回错误结果。
func TestCoreTypedToolValidationError(t *testing.T) {
	tool := core.NewTypedTool("echo", "回显",
		func(_ context.Context, in coreTdxArgs) (coreTdxOut, error) {
			return coreTdxOut{}, nil
		})
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"top_k":3}`))
	if err != nil {
		t.Fatalf("Execute transport error: %v", err)
	}
	if !res.IsError {
		t.Errorf("缺少必填 query 应返回错误结果, got %+v", res)
	}
}
