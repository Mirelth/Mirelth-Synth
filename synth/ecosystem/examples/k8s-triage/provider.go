package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg"
)

// plannedToolCall 是离线编排计划中的一步只读采样。
type plannedToolCall struct {
	id        string
	name      string
	arguments string
}

// selectTriageProvider 决定本次巡检使用哪个 LLM Provider：
// 测试可注入 MockLLM；设置了密钥/本地 Ollama 时用真实模型；否则使用确定性离线编排器。
func selectTriageProvider(opts triageOptions) (synth.Provider, string, error) {
	if opts.Provider != nil {
		mode := opts.ProviderMode
		if mode == "" {
			mode = "injected"
		}
		return opts.Provider, mode, nil
	}
	if opts.OllamaModel != "" {
		baseURL := opts.OllamaURL
		if baseURL == "" {
			baseURL = "http://localhost:11434"
		}
		p, err := synth.NewOllamaProvider(synth.Config{BaseURL: baseURL, Model: opts.OllamaModel})
		if err != nil {
			return nil, "", fmt.Errorf("初始化 Ollama Provider 失败: %w", err)
		}
		return p, "ollama:" + opts.OllamaModel, nil
	}
	if apiKey := strings.TrimSpace(opts.LLMAPIKey); apiKey != "" {
		cfg := synth.ConfigFromEnv("")
		p, err := synth.NewOpenAIProvider(cfg)
		if err != nil {
			return nil, "", fmt.Errorf("初始化 OpenAI-Compatible Provider 失败: %w", err)
		}
		return p, "openai-compatible:" + cfg.Model, nil
	}
	return newOfflineTriageProvider(opts.Namespace, opts.Kubectl), "offline-deterministic", nil
}

// offlineTriageProvider 是零凭据确定性编排器：
// 按固定顺序驱动真实的只读 kubectl 采样工具，最后用工具真实输出渲染报告。
// 它不访问任何网络，因此在空气隔离内网中也能完整跑通。
type offlineTriageProvider struct {
	namespace  string
	kubectlBin string
	steps      []plannedToolCall
}

var _ synth.Provider = (*offlineTriageProvider)(nil)

func newOfflineTriageProvider(namespace, kubectlBin string) *offlineTriageProvider {
	if strings.TrimSpace(kubectlBin) == "" {
		kubectlBin = "kubectl"
	}
	return &offlineTriageProvider{
		namespace:  namespace,
		kubectlBin: kubectlBin,
		steps: []plannedToolCall{
			{id: "triage-nodes", name: "scan_node_health", arguments: "{}"},
			{id: "triage-pods", name: "scan_pod_failures", arguments: "{}"},
			{id: "triage-events", name: "scan_warning_events", arguments: "{}"},
		},
	}
}

func (p *offlineTriageProvider) Info() synth.ModelInfo {
	return synth.ModelInfo{
		Name:              "k8s-triage-offline-orchestrator",
		Provider:          "offline-deterministic",
		MaxContext:        32768,
		SupportsTools:     true,
		SupportsStreaming: true,
	}
}

// ready 判断本轮工具轮次是否全部完成。
// 只有全部完成后才允许渲染报告：ReAct 每轮都会先调 Stream 再调 CallTools，
// 若未完成就输出报告，流式文本会在 main 侧被累加成多份互相矛盾的报告。
func (p *offlineTriageProvider) ready(msgs []synth.ChatMessage) bool {
	return countToolMessagesAfterLastUser(msgs) >= len(p.steps)
}

func (p *offlineTriageProvider) Complete(_ context.Context, req *synth.CompletionRequest) (*synth.CompletionResponse, error) {
	if !p.ready(req.Messages) {
		return &synth.CompletionResponse{Content: "", Role: "assistant"}, nil
	}
	return &synth.CompletionResponse{
		Content: p.render(snapshotFromMessages(req.Messages)),
		Role:    "assistant",
	}, nil
}

func (p *offlineTriageProvider) Stream(_ context.Context, req *synth.CompletionRequest) (<-chan synth.Chunk, error) {
	ch := make(chan synth.Chunk, 2)
	if p.ready(req.Messages) {
		ch <- synth.Chunk{Content: p.render(snapshotFromMessages(req.Messages))}
	}
	ch <- synth.Chunk{Done: true}
	close(ch)
	return ch, nil
}

func (p *offlineTriageProvider) CallTools(_ context.Context, req *synth.ToolCallRequest) (*synth.ToolCallResponse, error) {
	completed := countToolMessagesAfterLastUser(req.Messages)
	if completed >= len(p.steps) {
		return &synth.ToolCallResponse{Content: p.render(snapshotFromMessages(req.Messages))}, nil
	}
	step := p.steps[completed]
	return &synth.ToolCallResponse{
		ToolCalls: []synth.FunctionCall{{
			ID:        step.id,
			Name:      step.name,
			Arguments: step.arguments,
		}},
	}, nil
}

func (p *offlineTriageProvider) render(snap triageSnapshot) string {
	return renderTriageMarkdown(snap, p.namespace, p.kubectlBin)
}

// countToolMessagesAfterLastUser 统计本轮（最近一条 user 消息之后）的工具结果数量。
// 工具结果消息本身不回填 ToolCallID，因此按顺序推进计划是唯一可靠的方式。
func countToolMessagesAfterLastUser(msgs []synth.ChatMessage) int {
	start := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			start = i
			break
		}
	}
	count := 0
	for _, m := range msgs[start:] {
		if m.Role == "tool" {
			count++
		}
	}
	return count
}

// snapshotFromMessages 只取本轮工具产物，避免历史轮次污染报告。
func snapshotFromMessages(msgs []synth.ChatMessage) triageSnapshot {
	start := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			start = i
			break
		}
	}
	contents := make([]string, 0, len(msgs)-start)
	for _, m := range msgs[start:] {
		if m.Role == "tool" {
			contents = append(contents, m.Content)
		}
	}
	return snapshotFromOutputs(contents)
}

// snapshotFromOutputs 按工具输出中的 source 字段归集采样结果。
func snapshotFromOutputs(contents []string) triageSnapshot {
	var snap triageSnapshot
	for _, content := range contents {
		var probe struct {
			Source string `json:"source"`
		}
		if err := json.Unmarshal([]byte(content), &probe); err != nil {
			continue
		}
		switch probe.Source {
		case "nodes":
			_ = json.Unmarshal([]byte(content), &snap.Nodes)
		case "pods":
			_ = json.Unmarshal([]byte(content), &snap.Pods)
		case "events":
			_ = json.Unmarshal([]byte(content), &snap.Events)
		}
	}
	return snap
}
