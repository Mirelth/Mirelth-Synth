package competitors

import (
	"context"
	"encoding/json"

	synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg"
)

// BenchToolName 是基准用零操作工具的注册名。
const BenchToolName = "competitors_noop"

// mockLLM 是确定性 MockLLM：前 targetTurns-1 轮返回工具调用，
// 第 targetTurns 轮返回最终文本（无工具调用），从而精确产生 targetTurns 轮。
// 延迟为零、无随机数、无网络。
type mockLLM struct {
	targetTurns int
}

func newMockLLM(turns int) *mockLLM {
	if turns <= 0 {
		turns = 1
	}
	return &mockLLM{targetTurns: turns}
}

// Complete 实现简单补全路径（本基准的工具调用路径不走这里）。
func (m *mockLLM) Complete(_ context.Context, _ *synth.CompletionRequest) (*synth.CompletionResponse, error) {
	return &synth.CompletionResponse{
		ID:      "competitors-mock",
		Content: "done",
		Role:    "assistant",
		Usage:   synth.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2},
	}, nil
}

// Stream 实现流式补全路径（本基准使用非流式 Run，不会触发）。
func (m *mockLLM) Stream(_ context.Context, _ *synth.CompletionRequest) (<-chan synth.Chunk, error) {
	ch := make(chan synth.Chunk, 1)
	ch <- synth.Chunk{Content: "done", Done: true}
	close(ch)
	return ch, nil
}

// CallTools 按已发生的工具调用轮数决定本轮是继续调用工具还是收尾。
func (m *mockLLM) CallTools(_ context.Context, req *synth.ToolCallRequest) (*synth.ToolCallResponse, error) {
	completed := countToolCallTurns(req.Messages)
	if completed+1 >= m.targetTurns {
		return &synth.ToolCallResponse{
			Content: "done",
			Usage:   synth.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2},
		}, nil
	}
	return &synth.ToolCallResponse{
		ToolCalls: []synth.FunctionCall{{
			ID:        "call-0",
			Name:      BenchToolName,
			Arguments: "{}",
		}},
		Usage: synth.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2},
	}, nil
}

// Embeddings 返回与输入等长的空向量。
func (m *mockLLM) Embeddings(_ context.Context, texts []string) ([][]float32, error) {
	return make([][]float32, len(texts)), nil
}

// Info 返回 Mock 模型信息。
func (m *mockLLM) Info() synth.ModelInfo {
	return synth.ModelInfo{Name: "competitors-mock", Provider: "mock", MaxContext: 4096, SupportsTools: true}
}

// countToolCallTurns 统计消息序列中「assistant 发起工具调用」的次数，
// 即已完成的 ReAct 轮数。
func countToolCallTurns(messages []synth.ChatMessage) int {
	n := 0
	for _, msg := range messages {
		if msg.Role == "assistant" && len(msg.ToolCalls) > 0 {
			n++
		}
	}
	return n
}

// noopTool 是基准用的零操作工具：恒定返回 "ok"，不含 IO。
type noopTool struct{}

func (noopTool) Name() string { return BenchToolName }

func (noopTool) Description() string { return "基准用零操作工具，恒定返回 ok" }

func (noopTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (noopTool) Execute(_ context.Context, _ json.RawMessage) (*synth.ToolResult, error) {
	return synth.NewToolResult("ok"), nil
}

// newBenchToolkit 构造只含零操作工具的注册表。
func newBenchToolkit() *synth.ToolRegistry {
	registry := synth.NewToolRegistry()
	_ = registry.Register(noopTool{})
	return registry
}
