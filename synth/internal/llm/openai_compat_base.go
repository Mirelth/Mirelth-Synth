package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/jsonutil"
)

// ===== OpenAI 兼容协议共享底座（流式工具调用 / Reasoning / Usage / Responses API） =====

type openaiStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type openaiUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details,omitempty"`
}

func usageFromOpenAI(u openaiUsage) Usage {
	out := Usage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
	}
	if u.PromptTokensDetails != nil {
		out.CachedPromptTokens = u.PromptTokensDetails.CachedTokens
	}
	if u.CompletionTokensDetails != nil {
		out.ReasoningTokens = u.CompletionTokensDetails.ReasoningTokens
	}
	return out
}

func convertOpenAITools(tools []ToolDefinition) []openaiTool {
	if len(tools) == 0 {
		return nil
	}
	out := make([]openaiTool, len(tools))
	for i, t := range tools {
		var paramsRaw json.RawMessage
		if t.Function.Parameters != nil {
			if b, err := json.Marshal(t.Function.Parameters); err == nil {
				paramsRaw = b
			}
		}
		typ := t.Type
		if typ == "" {
			typ = "function"
		}
		out[i] = openaiTool{
			Type: typ,
			Function: openaiToolFunction{
				Name:        t.Function.Name,
				Description: t.Function.Description,
				Parameters:  paramsRaw,
			},
		}
	}
	return out
}

// streamOpenAISSE 解析 OpenAI 兼容 SSE 流（统一支撑 OpenAI / Azure / Mistral / DeepSeek / Qwen）。
// 支持逐 token 文本、reasoning_content 增量、tool_calls 参数增量以及尾帧 usage（含 cached/reasoning tokens）。
func streamOpenAISSE(ctx context.Context, resp *http.Response, providerLabel string) <-chan Chunk {
	ch := make(chan Chunk, 32)
	const streamBackpressureTimeout = 5 * time.Second
	const maxDroppedChunks = 10

	go func() {
		defer close(ch)
		defer resp.Body.Close()

		droppedChunks := 0
		sendWithBackpressure := func(chunk Chunk) bool {
			timer := time.NewTimer(streamBackpressureTimeout)
			select {
			case ch <- chunk:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				droppedChunks = 0
				return true
			case <-ctx.Done():
				timer.Stop()
				return false
			case <-timer.C:
				droppedChunks++
				if droppedChunks >= maxDroppedChunks {
					slog.Warn("LLM 流式背压超时，消费者可能已停止读取",
						"provider", providerLabel, "dropped", droppedChunks, "timeout", streamBackpressureTimeout)
					return false
				}
				return true
			}
		}

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
		for scanner.Scan() {
			select {
			case <-ctx.Done():
				return
			default:
			}

			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			data := strings.TrimPrefix(line, "data: ")
			if data == "[DONE]" {
				select {
				case ch <- Chunk{Done: true}:
				case <-ctx.Done():
				}
				return
			}

			var sseResp openaiChatResponse
			if err := jsonutil.DecodeString(data, &sseResp); err != nil {
				continue
			}
			if sseResp.Error != nil {
				_ = sendChunk(ctx, ch, Chunk{Error: sseResp.Error.Message, Done: true})
				return
			}

			var chunk Chunk
			hasUsage := sseResp.Usage.TotalTokens > 0 || sseResp.Usage.PromptTokens > 0 || sseResp.Usage.CompletionTokens > 0
			if hasUsage {
				u := usageFromOpenAI(sseResp.Usage)
				chunk.Usage = &u
			}

			if len(sseResp.Choices) == 0 {
				if chunk.Usage != nil {
					if !sendWithBackpressure(chunk) {
						return
					}
				}
				continue
			}

			c0 := sseResp.Choices[0]
			chunk.Content = c0.Delta.Content
			chunk.ReasoningDelta = c0.Delta.ReasoningContent
			chunk.FinishReason = c0.FinishReason
			if len(c0.Delta.ToolCalls) > 0 {
				chunk.ToolCallDeltas = make([]ToolCallDelta, len(c0.Delta.ToolCalls))
				for i, tc := range c0.Delta.ToolCalls {
					chunk.ToolCallDeltas[i] = ToolCallDelta{
						Index:          tc.Index,
						ID:             tc.ID,
						Name:           tc.Function.Name,
						ArgumentsDelta: tc.Function.Arguments,
					}
				}
			}
			if c0.FinishReason == "stop" {
				chunk.Done = true
				if chunk.Usage == nil {
					u := usageFromOpenAI(sseResp.Usage)
					chunk.Usage = &u
				}
			}

			if !sendWithBackpressure(chunk) {
				return
			}
			if chunk.Done {
				return
			}
		}

		if err := scanner.Err(); err != nil {
			slog.Warn("LLM 流式读取错误", "provider", providerLabel, "error", err)
		}
		select {
		case ch <- Chunk{Done: true}:
		case <-ctx.Done():
		}
	}()

	return ch
}

// ===== OpenAI Responses API (/v1/responses) 支持 =====

type openaiResponsesRequest struct {
	Model           string                   `json:"model"`
	Instructions    string                   `json:"instructions,omitempty"`
	Input           []map[string]any         `json:"input"`
	Tools           []map[string]any         `json:"tools,omitempty"`
	Temperature     *float64                 `json:"temperature,omitempty"`
	MaxOutputTokens int                      `json:"max_output_tokens,omitempty"`
	Reasoning       *openaiResponsesReason   `json:"reasoning,omitempty"`
}

type openaiResponsesReason struct {
	Effort string `json:"effort,omitempty"`
}

type openaiResponsesOutputItem struct {
	Type    string `json:"type"`
	Role    string `json:"role,omitempty"`
	CallID  string `json:"call_id,omitempty"`
	Name    string `json:"name,omitempty"`
	Args    string `json:"arguments,omitempty"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text,omitempty"`
	} `json:"content,omitempty"`
	Summary []struct {
		Type string `json:"type"`
		Text string `json:"text,omitempty"`
	} `json:"summary,omitempty"`
}

type openaiResponsesResponse struct {
	ID     string                      `json:"id"`
	Model  string                      `json:"model"`
	Output []openaiResponsesOutputItem `json:"output"`
	Usage  struct {
		InputTokens        int `json:"input_tokens"`
		OutputTokens       int `json:"output_tokens"`
		TotalTokens        int `json:"total_tokens"`
		InputTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"input_tokens_details,omitempty"`
		OutputTokensDetails *struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"output_tokens_details,omitempty"`
	} `json:"usage"`
	Error *APIError `json:"error,omitempty"`
}

func buildResponsesInput(msgs []ChatMessage) (string, []map[string]any) {
	var sysParts []string
	var input []map[string]any
	for _, m := range msgs {
		if m.Role == "system" {
			if m.Content != "" {
				sysParts = append(sysParts, m.Content)
			}
			continue
		}
		if m.Role == "tool" {
			input = append(input, map[string]any{
				"type":    "function_call_output",
				"call_id": m.ToolCallID,
				"output":  m.Content,
			})
			continue
		}
		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			if m.Content != "" {
				input = append(input, map[string]any{
					"role":    "assistant",
					"content": m.Content,
				})
			}
			for _, tc := range m.ToolCalls {
				input = append(input, map[string]any{
					"type":      "function_call",
					"call_id":   tc.ID,
					"name":      tc.Name,
					"arguments": tc.Arguments,
				})
			}
			continue
		}
		input = append(input, map[string]any{
			"role":    m.Role,
			"content": m.Content,
		})
	}
	return strings.Join(sysParts, "\n"), input
}

func callOpenAIResponsesAPI(
	ctx context.Context,
	base *BaseProvider,
	baseURL, apiKey, model string,
	msgs []ChatMessage,
	tools []ToolDefinition,
	temp *float64,
	maxTokens int,
	thinking *ThinkingConfig,
) (*ToolCallResponse, error) {
	instructions, input := buildResponsesInput(msgs)
	reqBody := openaiResponsesRequest{
		Model:           model,
		Instructions:    instructions,
		Input:           input,
		Temperature:     temp,
		MaxOutputTokens: maxTokens,
	}
	if thinking != nil && thinking.Effort != "" {
		reqBody.Reasoning = &openaiResponsesReason{Effort: thinking.Effort}
	}
	if len(tools) > 0 {
		reqBody.Tools = make([]map[string]any, len(tools))
		for i, t := range tools {
			reqBody.Tools[i] = map[string]any{
				"type":        "function",
				"name":        t.Function.Name,
				"description": t.Function.Description,
				"parameters":  t.Function.Parameters,
			}
		}
	}

	raw, err := base.DoRequest(ctx, baseURL, "/responses", "Bearer "+apiKey, reqBody, "openai")
	if err != nil {
		return nil, err
	}

	var resp openaiResponsesResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResponseParseFailed, err)
	}
	if resp.Error != nil {
		return nil, resp.Error
	}

	out := &ToolCallResponse{
		Usage: Usage{
			PromptTokens:     resp.Usage.InputTokens,
			CompletionTokens: resp.Usage.OutputTokens,
			TotalTokens:      resp.Usage.TotalTokens,
		},
	}
	if resp.Usage.InputTokensDetails != nil {
		out.Usage.CachedPromptTokens = resp.Usage.InputTokensDetails.CachedTokens
	}
	if resp.Usage.OutputTokensDetails != nil {
		out.Usage.ReasoningTokens = resp.Usage.OutputTokensDetails.ReasoningTokens
	}

	var textParts []string
	var reasonParts []string
	for _, item := range resp.Output {
		switch item.Type {
		case "message":
			for _, c := range item.Content {
				if c.Text != "" {
					textParts = append(textParts, c.Text)
				}
			}
		case "reasoning":
			for _, s := range item.Summary {
				if s.Text != "" {
					reasonParts = append(reasonParts, s.Text)
				}
			}
		case "function_call":
			out.ToolCalls = append(out.ToolCalls, FunctionCall{
				ID:        item.CallID,
				Name:      item.Name,
				Arguments: item.Args,
			})
		}
	}
	out.Content = strings.TrimSpace(strings.Join(textParts, ""))
	out.ReasoningContent = strings.Join(reasonParts, "")
	return out, nil
}
