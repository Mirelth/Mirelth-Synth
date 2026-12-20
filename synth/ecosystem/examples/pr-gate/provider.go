package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg"
)

// gateCheckToolNames 映射检查项到 Agent 工具名。
var gateCheckToolNames = map[string]string{
	"vet":        "run_go_vet",
	"test":       "run_go_test",
	"rules":      "scan_code_rules",
	"compliance": "check_compliance",
}

// supportedChecks 是允许启用的检查项（默认全部启用）。
var supportedChecks = []string{"vet", "test", "rules", "compliance"}

// parseChecks 解析 --checks 列表，去重并校验。
func parseChecks(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return append([]string(nil), supportedChecks...), nil
	}
	seen := make(map[string]bool, len(supportedChecks))
	out := make([]string, 0, len(supportedChecks))
	for _, part := range strings.Split(raw, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" {
			continue
		}
		if _, ok := gateCheckToolNames[name]; !ok {
			return nil, fmt.Errorf("未知检查项 %q（允许: %s）", part, joinChecks(supportedChecks))
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("至少需要启用一个检查项（允许: %s）", joinChecks(supportedChecks))
	}
	return out, nil
}

func truncateText(content string, limit int) string {
	if len(content) <= limit {
		return content
	}
	return content[:limit] + "…"
}

// checksFromContents 将工具输出 JSON 还原为检查结果，并归集执行错误。
func checksFromContents(contents []string) ([]checkResult, []string) {
	checks := make([]checkResult, 0, len(contents))
	var errs []string
	for _, content := range contents {
		var res checkResult
		if err := json.Unmarshal([]byte(content), &res); err != nil || res.Name == "" {
			errs = append(errs, "工具输出无法解析: "+truncateText(content, 200))
			continue
		}
		checks = append(checks, res)
		if res.Error != "" {
			errs = append(errs, res.Name+": "+res.Error)
		}
	}
	return checks, errs
}

// plannedToolCall 是离线编排计划中的一步检查。
type plannedToolCall struct {
	id        string
	name      string
	arguments string
}

// planSteps 按启用的检查项生成确定性执行计划。
func planSteps(checks []string) []plannedToolCall {
	steps := make([]plannedToolCall, 0, len(checks))
	for _, name := range checks {
		steps = append(steps, plannedToolCall{
			id:        "gate-" + name,
			name:      gateCheckToolNames[name],
			arguments: "{}",
		})
	}
	return steps
}

// selectGateProvider 决定门禁编排使用的 Provider：
// 测试可注入 MockLLM；配置密钥/Ollama 时用真实模型；否则使用确定性离线编排器。
func selectGateProvider(opts gateOptions, env *gateEnv, checks []string) (synth.Provider, string, error) {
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
	if key := strings.TrimSpace(opts.LLMAPIKey); key != "" {
		cfg := synth.ConfigFromEnv("")
		p, err := synth.NewOpenAIProvider(cfg)
		if err != nil {
			return nil, "", fmt.Errorf("初始化 OpenAI-Compatible Provider 失败: %w", err)
		}
		return p, "openai-compatible:" + cfg.Model, nil
	}
	return newOfflineGateProvider(env.dir, env.policy.Version, env.policy.FailOn, checks), "offline-deterministic", nil
}

// offlineGateProvider 是零凭据确定性编排器：按顺序驱动真实检查工具，最后渲染判定。
// 不访问网络，也不调用任何外部服务。
type offlineGateProvider struct {
	targetDir     string
	policyVersion int
	failOn        string
	steps         []plannedToolCall
}

var _ synth.Provider = (*offlineGateProvider)(nil)

func newOfflineGateProvider(targetDir string, policyVersion int, failOn string, checks []string) *offlineGateProvider {
	return &offlineGateProvider{
		targetDir:     targetDir,
		policyVersion: policyVersion,
		failOn:        failOn,
		steps:         planSteps(checks),
	}
}

func (p *offlineGateProvider) Info() synth.ModelInfo {
	return synth.ModelInfo{
		Name:              "pr-gate-offline-orchestrator",
		Provider:          "offline-deterministic",
		MaxContext:        32768,
		SupportsTools:     true,
		SupportsStreaming: true,
	}
}

// ready 判断本轮工具轮次是否全部完成。
// 只有全部完成后才允许渲染报告：ReAct 每轮都会先调 Stream 再调 CallTools，
// 若未完成就输出报告，流式文本会在 main 侧被累加成多份互相矛盾的报告。
func (p *offlineGateProvider) ready(msgs []synth.ChatMessage) bool {
	return countToolMessagesAfterLastUser(msgs) >= len(p.steps)
}

func (p *offlineGateProvider) Complete(_ context.Context, req *synth.CompletionRequest) (*synth.CompletionResponse, error) {
	if !p.ready(req.Messages) {
		return &synth.CompletionResponse{Content: "", Role: "assistant"}, nil
	}
	return &synth.CompletionResponse{Content: p.renderFromMessages(req.Messages), Role: "assistant"}, nil
}

func (p *offlineGateProvider) Stream(_ context.Context, req *synth.CompletionRequest) (<-chan synth.Chunk, error) {
	ch := make(chan synth.Chunk, 2)
	if p.ready(req.Messages) {
		ch <- synth.Chunk{Content: p.renderFromMessages(req.Messages)}
	}
	ch <- synth.Chunk{Done: true}
	close(ch)
	return ch, nil
}

func (p *offlineGateProvider) CallTools(_ context.Context, req *synth.ToolCallRequest) (*synth.ToolCallResponse, error) {
	completed := countToolMessagesAfterLastUser(req.Messages)
	if completed >= len(p.steps) {
		return &synth.ToolCallResponse{Content: p.renderFromMessages(req.Messages)}, nil
	}
	step := p.steps[completed]
	return &synth.ToolCallResponse{
		ToolCalls: []synth.FunctionCall{{ID: step.id, Name: step.name, Arguments: step.arguments}},
	}, nil
}

func (p *offlineGateProvider) renderFromMessages(msgs []synth.ChatMessage) string {
	checks, errs := checksFromContents(toolContentsAfterLastUser(msgs))
	return renderGateMarkdown(p.targetDir, p.policyVersion, p.failOn, checks, errs)
}

// countToolMessagesAfterLastUser 统计本轮工具结果数量（工具消息不回填 ToolCallID）。
func countToolMessagesAfterLastUser(msgs []synth.ChatMessage) int {
	return len(toolContentsAfterLastUser(msgs))
}

func toolContentsAfterLastUser(msgs []synth.ChatMessage) []string {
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
	return contents
}
