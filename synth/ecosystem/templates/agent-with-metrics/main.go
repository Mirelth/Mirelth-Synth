// {{.ProjectName}} — Agent with metrics template
// 展示如何为 Agent 接入指标采集，并使用标准库 net/http 暴露 /metrics 端点。
//
// 前置条件：
//
//	set SYNTH_LLM_API_KEY=sk-xxx
//
// 跑法：
//
//	cd {{.ProjectName}}
//	go mod tidy
//	go run .
//	# 另开终端：
//	curl http://localhost:9090/metrics
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"sync/atomic"
	"time"

	core "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core"
)

type simpleMetrics struct {
	llmCalls         atomic.Int64
	toolCalls        atomic.Int64
	turns            atomic.Int64
	promptTokens     atomic.Int64
	completionTokens atomic.Int64
	activeAgents     atomic.Int64
}

func (m *simpleMetrics) RecordLLMCall(_ time.Duration, _ error) { m.llmCalls.Add(1) }
func (m *simpleMetrics) RecordToolCall(_ time.Duration, _ error) {
	m.toolCalls.Add(1)
}
func (m *simpleMetrics) RecordTurn(_ time.Duration) { m.turns.Add(1) }
func (m *simpleMetrics) RecordTokenUsage(_ string, prompt, completion int) {
	m.promptTokens.Add(int64(prompt))
	m.completionTokens.Add(int64(completion))
}
func (m *simpleMetrics) IncActiveAgents() { m.activeAgents.Add(1) }
func (m *simpleMetrics) DecActiveAgents() { m.activeAgents.Add(-1) }

func (m *simpleMetrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "synth_llm_calls_total %d\nsynth_tool_calls_total %d\nsynth_turns_total %d\nsynth_prompt_tokens_total %d\nsynth_completion_tokens_total %d\nsynth_active_agents %d\n",
		m.llmCalls.Load(), m.toolCalls.Load(), m.turns.Load(),
		m.promptTokens.Load(), m.completionTokens.Load(), m.activeAgents.Load())
}

func main() {
	cfg := core.ConfigFromEnv("")
	if cfg.APIKey == "" {
		log.Fatal("set SYNTH_LLM_API_KEY env var")
	}
	provider, err := core.NewOpenAIProvider(cfg)
	if err != nil {
		log.Fatalf("create provider failed: %v", err)
	}

	m := &simpleMetrics{}
	mux := http.NewServeMux()
	mux.Handle("/metrics", m)
	go func() {
		if err := http.ListenAndServe(":9090", mux); err != nil {
			log.Printf("metrics server: %v", err)
		}
	}()
	fmt.Println("📊 Metrics 端点: http://localhost:9090/metrics")

	agt, err := core.NewAgent("{{.ProjectName}}", "you are a helpful assistant", provider,
		core.WithMaxTurns(10),
		core.WithMetrics(m),
	)
	if err != nil {
		log.Fatalf("create agent failed: %v", err)
	}

	questions := []string{"你好", "今天天气如何？", "再见"}
	for _, q := range questions {
		fmt.Printf("\nQ: %s\n", q)
		resp, err := agt.Run(context.Background(), core.UserMessage(q))
		if err != nil {
			log.Printf("call failed: %v", err)
			continue
		}
		fmt.Printf("A: %s\n", resp.Content)
	}

	fmt.Println("\nMetrics endpoint: curl http://localhost:9090/metrics")
	fmt.Println("Press Enter to exit...")
	_, _ = fmt.Scanln()
}
