// Stability: Stable — 核心错误码与 sentinel 错误。
package synth

import (
	"errors"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/llm"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/memory"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/tools"
)

// CodeError 是带错误码的错误类型，用于结构化错误返回。
type CodeError struct {
	Code    string
	Message string
}

// GetCode 返回结构化错误码，使 GetErrorCode 的 errors.As 路径可命中。
func (e *CodeError) GetCode() string {
	return e.Code
}

// Error 返回 CodeError 的消息内容。
func (e *CodeError) Error() string {
	return e.Message
}

// WithCode 创建带错误码的错误实例。
func WithCode(code, message string) *CodeError {
	return &CodeError{Code: code, Message: message}
}

var (
	ErrAgentStopped     = agent.ErrAgentStopped
	ErrAgentRunning     = errors.New("agent is already running")
	ErrMaxTurnsExceeded = agent.ErrMaxTurnsExceeded
	ErrNoToolkit        = agent.ErrNoToolkit

	ErrToolNotFound  = tools.ErrToolNotFound
	ErrToolExecution = tools.ErrToolExecution
	ErrConfirmDenied = tools.ErrConfirmDenied
	ErrInvalidConfig = tools.ErrInvalidConfig

	ErrLLMCallFailed       = llm.ErrLLMCallFailed
	ErrNotSupported        = llm.ErrNotSupported
	ErrCircuitOpen         = llm.ErrCircuitOpen
	ErrAPIKeyRequired      = llm.ErrAPIKeyRequired
	ErrEmptyResponse       = llm.ErrEmptyResponse
	ErrResponseParseFailed = llm.ErrResponseParseFailed
	ErrRetriesExhausted    = llm.ErrRetriesExhausted
	ErrFallbackFailed      = llm.ErrFallbackFailed
	ErrRateLimited         = llm.ErrRateLimited

	ErrEpisodeNotFound   = memory.ErrEpisodeNotFound
	ErrInvalidImportance = memory.ErrInvalidImportance
	ErrEmptyEpisodeID    = memory.ErrEmptyEpisodeID
	ErrEmptySessionID    = memory.ErrEmptySessionID
	ErrEmptyRole         = memory.ErrEmptyRole
	ErrEmptyContent      = memory.ErrEmptyContent
	ErrDimensionMismatch = memory.ErrDimensionMismatch
	ErrVectorNotFound    = memory.ErrVectorNotFound

	ErrInputBlocked  = agent.ErrInputBlocked
	ErrOutputBlocked = agent.ErrOutputBlocked
)

var errorCodeMapping = map[error]string{
	ErrAgentStopped:        "AGENT_001",
	ErrAgentRunning:        "AGENT_002",
	ErrMaxTurnsExceeded:    "AGENT_003",
	ErrNoToolkit:           "AGENT_004",
	ErrToolNotFound:        "TOOL_001",
	ErrToolExecution:       "TOOL_002",
	ErrInvalidConfig:       "TOOL_003",
	ErrConfirmDenied:       "TOOL_004",
	ErrLLMCallFailed:       "LLM_001",
	ErrNotSupported:        "LLM_002",
	ErrCircuitOpen:         "LLM_003",
	ErrAPIKeyRequired:      "LLM_004",
	ErrEmptyResponse:       "LLM_005",
	ErrResponseParseFailed: "LLM_006",
	ErrRetriesExhausted:    "LLM_007",
	ErrFallbackFailed:      "LLM_008",
	ErrRateLimited:         "LLM_009",
	ErrEpisodeNotFound:     "MEM_001",
	ErrInvalidImportance:   "MEM_002",
	ErrEmptyEpisodeID:      "MEM_003",
	ErrEmptySessionID:      "MEM_004",
	ErrEmptyRole:           "MEM_005",
	ErrEmptyContent:        "MEM_006",
	ErrDimensionMismatch:   "MEM_007",
	ErrVectorNotFound:      "MEM_008",
	ErrInputBlocked:        "GRD_001",
	ErrOutputBlocked:       "GRD_002",
}

// GetErrorCode 从错误中提取结构化错误码，支持 CodeError 与 sentinel 错误。
func GetErrorCode(err error) string {
	type coded interface{ GetCode() string }
	var c coded
	if errors.As(err, &c) {
		return c.GetCode()
	}
	for sentinel, code := range errorCodeMapping {
		if errors.Is(err, sentinel) {
			return code
		}
	}
	return "UNKNOWN"
}
