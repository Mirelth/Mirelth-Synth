package synth

import (
	"errors"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/llm"
)

func TestErrRateLimited_ReExport(t *testing.T) {
	err := llm.ErrRateLimited
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("errors.Is(llm.ErrRateLimited, synth.ErrRateLimited) = false, want true")
	}
	if got := GetErrorCode(llm.ErrRateLimited); got != "LLM_009" {
		t.Fatalf("GetErrorCode(llm.ErrRateLimited) = %q, want LLM_009", got)
	}
	if !IsRetryable(llm.ErrRateLimited) {
		t.Fatalf("IsRetryable(llm.ErrRateLimited) = false, want true")
	}
}
