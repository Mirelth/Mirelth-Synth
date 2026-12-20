package synth_test

import (
	"errors"
	"testing"

	synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg"
)

func TestVersion(t *testing.T) {
	t.Parallel()
	if synth.Version == "" {
		t.Fatal("Version should not be empty")
	}
}

func TestCoreErrorSentinels(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err  error
		code string
	}{
		{synth.ErrAgentStopped, "AGENT_001"},
		{synth.ErrAgentRunning, "AGENT_002"},
		{synth.ErrMaxTurnsExceeded, "AGENT_003"},
		{synth.ErrNoToolkit, "AGENT_004"},
		{synth.ErrToolNotFound, "TOOL_001"},
		{synth.ErrToolExecution, "TOOL_002"},
		{synth.ErrInvalidConfig, "TOOL_003"},
		{synth.ErrConfirmDenied, "TOOL_004"},
		{synth.ErrLLMCallFailed, "LLM_001"},
		{synth.ErrNotSupported, "LLM_002"},
		{synth.ErrCircuitOpen, "LLM_003"},
		{synth.ErrAPIKeyRequired, "LLM_004"},
		{synth.ErrEmptyResponse, "LLM_005"},
		{synth.ErrResponseParseFailed, "LLM_006"},
		{synth.ErrRetriesExhausted, "LLM_007"},
		{synth.ErrFallbackFailed, "LLM_008"},
		{synth.ErrRateLimited, "LLM_009"},
		{synth.ErrEpisodeNotFound, "MEM_001"},
		{synth.ErrInvalidImportance, "MEM_002"},
		{synth.ErrEmptyEpisodeID, "MEM_003"},
		{synth.ErrEmptySessionID, "MEM_004"},
		{synth.ErrEmptyRole, "MEM_005"},
		{synth.ErrEmptyContent, "MEM_006"},
		{synth.ErrDimensionMismatch, "MEM_007"},
		{synth.ErrVectorNotFound, "MEM_008"},
		{synth.ErrInputBlocked, "GRD_001"},
		{synth.ErrOutputBlocked, "GRD_002"},
	}
	for _, tc := range cases {
		if tc.err == nil {
			t.Fatalf("sentinel for %s is nil", tc.code)
		}
		if got := synth.GetErrorCode(tc.err); got != tc.code {
			t.Errorf("GetErrorCode(%v) = %q, want %q", tc.err, got, tc.code)
		}
	}
	if got := synth.GetErrorCode(errors.New("unmapped")); got != "UNKNOWN" {
		t.Errorf("unmapped error code = %q, want UNKNOWN", got)
	}
}
