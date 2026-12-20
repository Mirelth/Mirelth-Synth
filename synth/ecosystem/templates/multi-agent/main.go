package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	core "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core"
)

type task struct {
	id        string
	title     string
	prompt    string
	sessionID string
}

type taskResult struct {
	id       string
	title    string
	duration time.Duration
	err      error
}

func main() {
	fmt.Println("=== {{.ProjectName}}: 多 Agent 协作 ===")

	cfg := core.ConfigFromEnv("")
	if cfg.APIKey == "" {
		log.Fatal("set SYNTH_LLM_API_KEY env var, e.g.: set SYNTH_LLM_API_KEY=sk-xxx")
	}
	provider, err := core.NewOpenAIProvider(cfg)
	if err != nil {
		log.Fatalf("create provider failed: %v", err)
	}

	baseAgent, err := core.NewAgent("{{.ProjectName}}", "you are a task processing assistant", provider,
		core.WithMaxTurns(5),
	)
	if err != nil {
		log.Fatalf("create agent failed: %v", err)
	}

	tasks := []task{
		{id: "task-1", title: "data collection", prompt: "collect relevant data", sessionID: "session-001"},
		{id: "task-2", title: "analysis", prompt: "analyze collected data", sessionID: "session-001"},
		{id: "task-3", title: "report generation", prompt: "generate analysis report", sessionID: "session-001"},
	}

	results := make([]taskResult, len(tasks))
	var wg sync.WaitGroup
	for i, tk := range tasks {
		wg.Add(1)
		go func(idx int, item task) {
			defer wg.Done()
			start := time.Now()
			cloned := baseAgent.CloneForSession(item.sessionID)
			_, runErr := cloned.Run(context.Background(), core.UserMessage(item.prompt))
			results[idx] = taskResult{
				id:       item.id,
				title:    item.title,
				duration: time.Since(start),
				err:      runErr,
			}
		}(i, tk)
	}
	wg.Wait()

	completed, failed := 0, 0
	for _, r := range results {
		status := "成功"
		if r.err != nil {
			status = r.err.Error()
			failed++
		} else {
			completed++
		}
		fmt.Printf("任务 [%s] %s: %s (耗时 %v)\n", r.id, r.title, status, r.duration)
	}
	fmt.Printf("\nStats: completed=%d, failed=%d\n", completed, failed)
}
