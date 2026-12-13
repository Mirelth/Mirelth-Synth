package main

import (
	"context"
	"fmt"
	"iter"
	"os"

	"google.golang.org/adk/agent"
	"google.golang.org/adk/agent/llmagent"
	"google.golang.org/adk/model"
	"google.golang.org/adk/runner"
	"google.golang.org/adk/session"
	"google.golang.org/genai"
)

type noopLLM struct{}

func (noopLLM) Name() string { return "noop" }
func (noopLLM) GenerateContent(_ context.Context, _ *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		yield(&model.LLMResponse{Content: genai.NewContentFromText("ok", genai.RoleModel), TurnComplete: true}, nil)
	}
}

func main() {
	ag, err := llmagent.New(llmagent.Config{Name: "size", Description: "size", Model: noopLLM{}})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	r, err := runner.New(runner.Config{AppName: "size", Agent: ag, SessionService: session.InMemoryService(), AutoCreateSession: true})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for range r.Run(context.Background(), "u", "s", genai.NewContentFromText("hi", genai.RoleUser), agent.RunConfig{}) {
	}
}
