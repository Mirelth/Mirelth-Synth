package synth

import (
	"errors"
	"fmt"
	"testing"
)

func TestCodeError_AndGetErrorCode(t *testing.T) {
	t.Parallel()
	ce := WithCode("CUSTOM_42", "boom")
	if ce.GetCode() != "CUSTOM_42" || ce.Error() != "boom" {
		t.Fatalf("unexpected CodeError: code=%q msg=%q", ce.GetCode(), ce.Error())
	}
	if got := GetErrorCode(fmt.Errorf("wrap: %w", ce)); got != "CUSTOM_42" {
		t.Fatalf("GetErrorCode(wrapped CodeError) = %q, want CUSTOM_42", got)
	}
	if got := GetErrorCode(ErrAgentStopped); got != "AGENT_001" {
		t.Fatalf("GetErrorCode(ErrAgentStopped) = %q, want AGENT_001", got)
	}
	if got := GetErrorCode(errors.New("plain")); got != "UNKNOWN" {
		t.Fatalf("GetErrorCode(plain) = %q, want UNKNOWN", got)
	}
}

func TestCoreFacadeConstructors(t *testing.T) {
	t.Parallel()
	if Version == "" {
		t.Fatal("Version must not be empty")
	}
	if NewToolRegistry() == nil {
		t.Fatal("NewToolRegistry returned nil")
	}
	if NewInMemoryStore() == nil {
		t.Fatal("NewInMemoryStore returned nil")
	}
	store, err := WithInMemory()
	if err != nil {
		t.Fatalf("WithInMemory: %v", err)
	}
	defer store.Close()
	if NewFileScopePolicy() == nil {
		t.Fatal("NewFileScopePolicy returned nil")
	}
	if msg := UserMessage("hi"); msg.Role != RoleUser || msg.Content != "hi" {
		t.Fatalf("unexpected UserMessage: %+v", msg)
	}
	if msg := SystemMessage("sys"); msg.Role != RoleSystem || msg.Content != "sys" {
		t.Fatalf("unexpected SystemMessage: %+v", msg)
	}
	if res := NewToolResult("ok"); res == nil || res.IsError {
		t.Fatalf("unexpected NewToolResult: %+v", res)
	}
	if res := NewToolErrorResult("bad"); res == nil || !res.IsError {
		t.Fatalf("unexpected NewToolErrorResult: %+v", res)
	}
}
