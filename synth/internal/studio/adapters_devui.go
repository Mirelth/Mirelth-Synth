// adapters_devui.go — Studio 离线开发者面板（Playground / StateGraph & HITL /
// WASM 安全 / Eval 回归）的真实运行时适配器。
//
// 安全边界（INV-0 A1）：本文件仅通过主模块薄封装 github.com/Mirelth/Mirelth-Synth/v8/synth/wasm
// 做静态审计与验签，禁止直接 import github.com/tetratelabs/wazero。
package studio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/llm"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/persist"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/eval"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/wasm"
)

// ===== 1. Interactive Playground 真实 Agent 适配器 =====

type agentPlaygroundAdapter struct {
	provider     llm.Provider
	systemPrompt string
	seq          atomic.Uint64
}

// NewAgentPlaygroundAdapter 构造基于真实 ReActAgent 的 PlaygroundService。
// provider 为 nil 时回退至纯本地零 token 的 llm.NewDemoProvider()，确保离线环境可运行真实 ReAct 循环。
func NewAgentPlaygroundAdapter(provider llm.Provider, systemPrompt string) PlaygroundService {
	if provider == nil {
		provider = llm.NewDemoProvider()
	}
	if strings.TrimSpace(systemPrompt) == "" {
		systemPrompt = "你是 Synth Studio 本地开发助手，请简洁准确地回答问题。"
	}
	return &agentPlaygroundAdapter{
		provider:     provider,
		systemPrompt: systemPrompt,
	}
}

func (a *agentPlaygroundAdapter) Run(ctx context.Context, req PlaygroundRunRequest) (*PlaygroundRunResponse, error) {
	maxTurns := req.MaxTurns
	if maxTurns <= 0 {
		maxTurns = 4
	}
	sysPrompt := strings.TrimSpace(req.SystemPrompt)
	if sysPrompt == "" {
		sysPrompt = a.systemPrompt
	}
	opts := []agent.AgentOption{
		agent.WithMaxTurns(maxTurns),
		agent.WithTemperature(req.Temperature),
	}
	agt, err := agent.NewAgent("studio-playground", sysPrompt, a.provider, opts...)
	if err != nil {
		return nil, fmt.Errorf("studio playground 创建 Agent 失败: %w", err)
	}

	start := time.Now()
	resp, err := agt.Run(ctx, agent.UserMessage(req.Prompt))
	durMs := time.Since(start).Milliseconds()
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("studio playground Agent 返回 nil 响应")
	}

	toolCalls := make([]PlaygroundToolCall, 0, len(resp.ToolCalls))
	for _, tc := range resp.ToolCalls {
		toolCalls = append(toolCalls, PlaygroundToolCall{
			Name:   tc.Name,
			Args:   tc.Args,
			Status: "ok",
		})
	}
	modelName := req.Model
	if info := a.provider.Info(); info.Name != "" && (modelName == "" || modelName == "synth-default") {
		modelName = info.Name
	}

	runID := fmt.Sprintf("pg-run-%06d", a.seq.Add(1))
	turns := []PlaygroundTurn{
		{
			Turn:       1,
			Role:       "assistant",
			Content:    resp.Content,
			ToolCalls:  toolCalls,
			Tokens:     resp.Usage.TotalTokens,
			DurationMs: durMs,
		},
	}
	return &PlaygroundRunResponse{
		RunID:            runID,
		Model:            modelName,
		Output:           resp.Content,
		Turns:            turns,
		PromptTokens:     resp.Usage.PromptTokens,
		CompletionTokens: resp.Usage.CompletionTokens,
		TotalTokens:      resp.Usage.TotalTokens,
		TotalDurationMs:  durMs,
		Source:           "agent",
	}, nil
}

// ===== 2. StateGraph & HITL 真实运行时适配器 =====

type checkpointGraphAdapter struct {
	store      persist.CheckpointStore
	mu         sync.Mutex
	interrupts map[string]*GraphInterrupt
}

// NewCheckpointGraphAdapter 构造面向真实 CheckpointStore 的 GraphService。
// store 为 nil 时返回空的真实运行时拓扑（source="runtime"），不回退到演示数据。
func NewCheckpointGraphAdapter(store persist.CheckpointStore) GraphService {
	return &checkpointGraphAdapter{
		store:      store,
		interrupts: make(map[string]*GraphInterrupt),
	}
}

func (g *checkpointGraphAdapter) Topology(_ context.Context) (*GraphTopology, error) {
	status := "idle"
	if g.store != nil {
		status = "active"
	}
	nodes := []GraphNode{
		{ID: "entry", Label: "Entry", Kind: "start", Status: "completed", X: 80, Y: 120},
		{ID: "agent", Label: "Agent / StateGraph", Kind: "agent", Status: status, X: 260, Y: 120},
		{ID: "hitl", Label: "HITL Gate", Kind: "hitl", Status: "idle", X: 460, Y: 120},
		{ID: "end", Label: "Complete", Kind: "end", Status: "idle", X: 640, Y: 120},
	}
	edges := []GraphEdge{
		{From: "entry", To: "agent"},
		{From: "agent", To: "hitl", Label: "interrupt"},
		{From: "agent", To: "end", Label: "done"},
		{From: "hitl", To: "end", Label: "resume"},
	}
	return &GraphTopology{
		GraphID: "runtime-stategraph",
		Name:    "Synth Runtime StateGraph",
		Nodes:   nodes,
		Edges:   edges,
		Forks:   []CheckpointFork{},
		Source:  "runtime",
	}, nil
}

func (g *checkpointGraphAdapter) Interrupts(_ context.Context) ([]GraphInterrupt, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]GraphInterrupt, 0, len(g.interrupts))
	for _, item := range g.interrupts {
		out = append(out, *item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (g *checkpointGraphAdapter) Resume(_ context.Context, req GraphResumeRequest) (*GraphInterrupt, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	item, ok := g.interrupts[req.InterruptID]
	if !ok {
		return nil, ErrInterruptNotFound
	}
	if item.Status != "pending" {
		return nil, ErrInterruptResolved
	}
	if req.Decision == "approve" {
		item.Status = "approved"
	} else {
		item.Status = "rejected"
	}
	item.Comment = req.Comment
	item.ResolvedAt = time.Now().UTC().Format(time.RFC3339)
	cp := *item
	return &cp, nil
}

// ===== 3. WASM 安全与 Ed25519 验签本地目录适配器 =====

type localWasmPluginAdapter struct {
	dir string
}

// NewLocalWasmPluginAdapter 扫描指定本地目录中的 *.wasm 工件，
// 通过 synth/wasm 做静态导入导出审计与可选旁路签名校验（<name>.wasm.sig + <name>.wasm.pub）。
func NewLocalWasmPluginAdapter(dir string) WasmPluginService {
	return &localWasmPluginAdapter{dir: strings.TrimSpace(dir)}
}

func (w *localWasmPluginAdapter) Plugins(_ context.Context) (*WasmPluginsReport, error) {
	report := &WasmPluginsReport{
		Source:  "runtime",
		INV0:    defaultINV0Summary(),
		Plugins: []WasmPluginInfo{},
	}
	if w.dir == "" {
		return report, nil
	}
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return report, nil
		}
		return nil, fmt.Errorf("studio wasm 读取目录 %s 失败: %w", w.dir, err)
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".wasm") {
			continue
		}
		fullPath := filepath.Join(w.dir, entry.Name())
		data, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(data)
		info := WasmPluginInfo{
			ID:             strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())),
			Name:           entry.Name(),
			Version:        "local",
			Stage:          "staged",
			Algorithm:      "Ed25519",
			ArtifactSHA256: hex.EncodeToString(sum[:]),
			SandboxRuntime: "wazero",
			Capabilities:   []string{},
		}
		if fi, statErr := entry.Info(); statErr == nil {
			info.RegisteredAt = fi.ModTime().UTC().Format(time.RFC3339)
		}
		if modInfo, inspectErr := wasm.InspectWASM(data); inspectErr == nil {
			if modInfo.HasMemory {
				info.Capabilities = append(info.Capabilities, "memory")
			}
			if modInfo.HasAlloc {
				info.Capabilities = append(info.Capabilities, "alloc")
			}
			if len(modInfo.Imports) == 0 {
				info.Capabilities = append(info.Capabilities, "zero-imports")
			}
		} else {
			info.Stage = "rejected"
			report.Plugins = append(report.Plugins, info)
			continue
		}

		// 若存在旁路签名与公钥，执行 fail-closed Ed25519 验签。
		sigBytes, sigErr := os.ReadFile(fullPath + ".sig")
		pubBytes, pubErr := os.ReadFile(fullPath + ".pub")
		if sigErr == nil && pubErr == nil {
			info.KeyFingerprint = wasm.KeyFingerprint(pubBytes)
			if verifyErr := wasm.VerifySignature(data, sigBytes, pubBytes); verifyErr == nil {
				info.SignatureValid = true
				info.Stage = "signed_registered"
			} else {
				info.SignatureValid = false
				info.Stage = "rejected"
			}
		}
		report.Plugins = append(report.Plugins, info)
	}
	return report, nil
}

// ===== 4. Eval 回归报告本地目录适配器 =====

type dirEvalAdapter struct {
	dir string
}

// NewDirEvalAdapter 扫描本地目录中的 *.json 评测报告（兼容 EvalRunSummary 与 pkg/eval.Report）。
func NewDirEvalAdapter(dir string) EvalService {
	return &dirEvalAdapter{dir: strings.TrimSpace(dir)}
}

func (e *dirEvalAdapter) Runs(_ context.Context) ([]EvalRunSummary, error) {
	if e.dir == "" {
		return []EvalRunSummary{}, nil
	}
	entries, err := os.ReadDir(e.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []EvalRunSummary{}, nil
		}
		return nil, fmt.Errorf("studio eval 读取目录 %s 失败: %w", e.dir, err)
	}

	runs := make([]EvalRunSummary, 0)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		fullPath := filepath.Join(e.dir, entry.Name())
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		summary, ok := parseEvalRunSummary(entry.Name(), raw)
		if !ok {
			continue
		}
		if summary.CreatedAt == "" {
			if fi, statErr := entry.Info(); statErr == nil {
				summary.CreatedAt = fi.ModTime().UTC().Format(time.RFC3339)
			}
		}
		runs = append(runs, summary)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].CreatedAt > runs[j].CreatedAt })
	return runs, nil
}

func parseEvalRunSummary(fileName string, raw []byte) (EvalRunSummary, bool) {
	var summary EvalRunSummary
	if err := json.Unmarshal(raw, &summary); err == nil && summary.Total > 0 && summary.SetName != "" {
		if summary.RunID == "" {
			summary.RunID = strings.TrimSuffix(fileName, filepath.Ext(fileName))
		}
		if summary.GraderBreakdown == nil {
			summary.GraderBreakdown = buildGraderBreakdown(summary.Cases)
		}
		return summary, true
	}

	var report eval.Report
	if err := json.Unmarshal(raw, &report); err != nil || report.Total <= 0 || report.SetName == "" {
		return EvalRunSummary{}, false
	}
	return EvalRunSummary{
		RunID:           strings.TrimSuffix(fileName, filepath.Ext(fileName)),
		SetName:         report.SetName,
		Total:           report.Total,
		Passed:          report.Passed,
		Failed:          report.Failed,
		PassRate:        report.PassRate,
		AvgScore:        report.AvgScore,
		DurationMs:      report.Duration.Milliseconds(),
		Regression:      report.Regression,
		GraderBreakdown: buildGraderBreakdown(report.Cases),
		Cases:           report.Cases,
	}, true
}

func buildGraderBreakdown(cases []eval.CaseReport) []EvalGraderStat {
	type agg struct {
		total  int
		passed int
		score  float64
	}
	byGrader := make(map[string]*agg)
	for _, c := range cases {
		for _, g := range c.Grades {
			st, ok := byGrader[g.Grader]
			if !ok {
				st = &agg{}
				byGrader[g.Grader] = st
			}
			st.total++
			if g.Passed {
				st.passed++
			}
			st.score += g.Score
		}
	}
	names := make([]string, 0, len(byGrader))
	for name := range byGrader {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]EvalGraderStat, 0, len(names))
	for _, name := range names {
		st := byGrader[name]
		out = append(out, EvalGraderStat{
			Grader:   name,
			Total:    st.total,
			Passed:   st.passed,
			PassRate: float64(st.passed) / float64(st.total),
			AvgScore: st.score / float64(st.total),
		})
	}
	return out
}
