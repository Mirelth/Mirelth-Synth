package main

import (
	"context"
	"fmt"
	"os"

	synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/core"
	synthllm "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/llm"
)

type noopProvider struct{}

func (noopProvider) Complete(_ context.Context, _ *synth.CompletionRequest) (*synth.CompletionResponse, error) {
	return &synth.CompletionResponse{Content: "ok"}, nil
}

func (noopProvider) Stream(_ context.Context, _ *synth.CompletionRequest) (<-chan synth.Chunk, error) {
	ch := make(chan synth.Chunk, 1)
	ch <- synth.Chunk{Content: "ok", Done: true}
	close(ch)
	return ch, nil
}

func (noopProvider) CallTools(_ context.Context, _ *synthllm.ToolCallRequest) (*synthllm.ToolCallResponse, error) {
	return &synthllm.ToolCallResponse{Content: "ok"}, nil
}

func (noopProvider) Info() synthllm.ModelInfo {
	return synthllm.ModelInfo{Name: "noop", Provider: "noop"}
}

func main() {
	ag, err := synth.NewAgent("size-check", "minimal", noopProvider{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if _, err := ag.Run(context.Background(), synth.UserMessage("ping")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
