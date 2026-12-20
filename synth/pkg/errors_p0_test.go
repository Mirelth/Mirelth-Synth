package synth

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/llm"
)

func TestErrRateLimited_ReExport(t *testing.T) {
	wrapped := fmt.Errorf("rate limited: %w", llm.ErrRateLimited)
	if !errors.Is(wrapped, ErrRateLimited) {
		t.Fatalf("errors.Is(wrapped llm.ErrRateLimited, synth.ErrRateLimited) = false, want true")
	}
	if got := GetErrorCode(llm.ErrRateLimited); got != "LLM_009" {
		t.Fatalf("GetErrorCode(llm.ErrRateLimited) = %q, want LLM_009", got)
	}
}
