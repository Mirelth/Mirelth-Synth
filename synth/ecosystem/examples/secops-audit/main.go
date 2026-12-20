// secops-audit — 基于 Synth v8.0 公共 API 构建的单二进制内网安全巡检 Agent CLI。
//
// 展示 Synth 区别于 Python/Node 框架的四大核心优势：
//  1. 纯 Go 零 CGO 单二进制（CGO_ENABLED=0），无需 Python/Node/Docker/外部数据库；
//  2. 目录禁锢只读安全巡检工具链（资产盘点 + 脱敏密钥扫描 + 配置/代码基线检查）；
//  3. Ed25519 公钥钉扎 + wazero WASM 沙箱插件门控（INV-0 安全边界，宿主零编译零加载）；
//  4. 支持 v8.0 原生 iter.Seq2 全事件流（EventsSeq）与标准 AG-UI SSE 服务端模式（--serve-agui）。
//
// 所有核心交互均仅通过 github.com/Mirelth/Mirelth-Synth/v9/synth/pkg 公共 API 完成，
// 零 internal/* 依赖（符合 AGENTS.md §4.2 模块边界约束）。
package main

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/wasm"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg"
)

type auditOptions struct {
	TargetDir   string
	OllamaModel string
	OllamaURL   string
	FailOnHigh  bool
	JSONOutput  bool
	ServeAGUI   string
	CORSOrigins string
	Output      io.Writer
}

type auditSummary struct {
	TargetDir    string `json:"target_dir"`
	ProviderMode string `json:"provider_mode"`
	ToolCalls    int    `json:"tool_calls"`
	HighFindings int    `json:"high_findings"`
	MedFindings  int    `json:"medium_findings"`
	WASMDigest   string `json:"wasm_digest"`
	KeyFinger    string `json:"wasm_key_fingerprint"`
	Report       string `json:"report"`
}

type auditAgentBundle struct {
	Agent        *synth.CapabilityAgent
	Sandbox      *wasm.Sandbox
	ProviderMode string
	KeyFinger    string
}

func (b *auditAgentBundle) Close() {
	if b != nil && b.Sandbox != nil {
		_ = b.Sandbox.Close()
	}
}

func selectProvider(opts auditOptions) (synth.Provider, string, error) {
	if opts.OllamaModel != "" {
		baseURL := opts.OllamaURL
		if baseURL == "" {
			baseURL = "http://localhost:11434"
		}
		p, err := synth.NewOllamaProvider(synth.Config{
			BaseURL: baseURL,
			Model:   opts.OllamaModel,
		})
		if err != nil {
			return nil, "", fmt.Errorf("初始化 Ollama Provider 失败: %w", err)
		}
		return p, "ollama:" + opts.OllamaModel, nil
	}
	if apiKey := strings.TrimSpace(os.Getenv("SYNTH_LLM_API_KEY")); apiKey != "" {
		cfg := synth.ConfigFromEnv("")
		p, err := synth.NewOpenAIProvider(cfg)
		if err != nil {
			return nil, "", fmt.Errorf("初始化 OpenAI-Compatible Provider 失败: %w", err)
		}
		return p, "openai-compatible:" + cfg.Model, nil
	}
	return newOfflineAuditProvider(filepath.Base(opts.TargetDir)), "offline-deterministic", nil
}

// buildAuditAgent 组装完整的安全巡检 Agent（只读工具 + 签名 WASM 沙箱插件）。
func buildAuditAgent(ctx context.Context, opts auditOptions) (*auditAgentBundle, error) {
	absTarget, err := filepath.Abs(opts.TargetDir)
	if err != nil {
		return nil, fmt.Errorf("解析目标目录失败: %w", err)
	}
	info, err := os.Stat(absTarget)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("目标路径不是有效目录: %s", absTarget)
	}

	registry := synth.NewToolRegistry()
	for _, t := range []synth.Tool{
		newInventoryTool(absTarget),
		newSecretScanTool(absTarget),
		newConfigRiskTool(absTarget),
	} {
		if err := registry.Register(t); err != nil {
			return nil, fmt.Errorf("注册只读审计工具 %s 失败: %w", t.Name(), err)
		}
	}

	// 生成/加载签名 WASM 完整性摘要插件并过 fail-closed 公钥钉扎门
	artifact := buildAuditDigestWASM()
	priv, pub, err := wasm.GenerateKeyPair()
	if err != nil {
		return nil, fmt.Errorf("生成 WASM 插件密钥对失败: %w", err)
	}
	sig, _, err := wasm.SignWASM(artifact, priv)
	if err != nil {
		return nil, fmt.Errorf("签名 WASM 插件失败: %w", err)
	}
	gate := newPinnedKeyGate(pub)
	sandbox, wasmTool, err := registerSignedWASMPlugin(ctx, gate, artifact, sig, pub)
	if err != nil {
		return nil, err
	}
	if err := registry.Register(wasmTool); err != nil {
		_ = sandbox.Close()
		return nil, fmt.Errorf("注册 WASM 工具失败: %w", err)
	}

	provider, mode, err := selectProvider(opts)
	if err != nil {
		_ = sandbox.Close()
		return nil, err
	}
	systemPrompt := `你是企业内网 DevSecOps 安全巡检专家（secops-audit）。
请按顺序调用工具完成目标仓库的只读巡检：
1. 调用 inventory_workspace 盘点目录资产；
2. 调用 scan_secrets 检查明文密钥/私钥泄露；
3. 调用 scan_config_risks 检查 Dockerfile/YAML/Go 安全基线偏差；
4. 将高危、中危和文件统计传入 wasm_report_digest，在 wazero 沙箱中生成隔离校验摘要；
5. 综合所有真实工具输出，以清晰 Markdown 表格给出安全巡检报告与修复建议。`

	agent, err := synth.NewAgent(
		"secops-audit",
		systemPrompt,
		provider,
		synth.WithToolkit(registry),
		synth.WithMaxTurns(8),
	)
	if err != nil {
		_ = sandbox.Close()
		return nil, fmt.Errorf("创建安全巡检 Agent 失败: %w", err)
	}

	return &auditAgentBundle{
		Agent:        agent,
		Sandbox:      sandbox,
		ProviderMode: mode,
		KeyFinger:    wasm.KeyFingerprint(pub),
	}, nil
}

// runAudit 通过 v8.0 原生 iter.Seq2 全事件流（EventsSeq）执行端到端安全巡检。
func runAudit(ctx context.Context, opts auditOptions) (*auditSummary, error) {
	out := opts.Output
	if out == nil {
		out = io.Discard
	}

	bundle, err := buildAuditAgent(ctx, opts)
	if err != nil {
		return nil, err
	}
	defer bundle.Close()

	summary := &auditSummary{
		TargetDir:    opts.TargetDir,
		ProviderMode: bundle.ProviderMode,
		KeyFinger:    bundle.KeyFinger,
	}

	var reportBuf strings.Builder
	prompt := fmt.Sprintf("请对当前受控目录执行全面只读安全巡检并生成带 WASM 完整性摘要的报告。")

	for ev, evErr := range bundle.Agent.EventsSeq(ctx, synth.UserMessage(prompt)) {
		if evErr != nil {
			return nil, fmt.Errorf("巡检事件流异常: %w", evErr)
		}
		switch ev.Type {
		case synth.StreamEventToolCall:
			summary.ToolCalls++
			if !opts.JSONOutput {
				fmt.Fprintf(out, "[tool-call] %s\n", ev.Content)
			}
		case synth.StreamEventToolResult:
			extractToolTelemetry(ev.Content, summary)
		case synth.StreamEventToken:
			reportBuf.WriteString(ev.Content)
		case synth.StreamEventComplete:
			if reportBuf.Len() == 0 && ev.Content != "" {
				reportBuf.WriteString(ev.Content)
			}
		}
	}

	summary.Report = strings.TrimSpace(reportBuf.String())
	if opts.JSONOutput {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(summary)
	} else {
		fmt.Fprintf(out, "\n%s\n", summary.Report)
	}
	return summary, nil
}

func extractToolTelemetry(content string, summary *auditSummary) {
	if strings.Contains(content, "wasm-audit-digest:") {
		summary.WASMDigest = strings.TrimSpace(content)
		return
	}
	var scan struct {
		Findings []auditFinding `json:"findings"`
	}
	if err := json.Unmarshal([]byte(content), &scan); err == nil && len(scan.Findings) > 0 {
		for _, f := range scan.Findings {
			switch f.Severity {
			case "high":
				summary.HighFindings++
			case "medium":
				summary.MedFindings++
			}
		}
	}
}

// newAGUIMux 将安全巡检 Agent 暴露为标准 AG-UI SSE HTTP 服务。
func newAGUIMux(agent *synth.CapabilityAgent, opts ...core.AGUIOption) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"secops-audit","synth_version":"` + synth.Version + `"}`))
	})
	mux.Handle("/agui", core.NewAGUIHandler(agent, opts...))
	return mux
}

func parseCORSOrigins(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	origins := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}
	return origins
}

func main() {
	var opts auditOptions
	flag.StringVar(&opts.TargetDir, "dir", ".", "待巡检的目标目录（只读禁锢边界）")
	flag.StringVar(&opts.OllamaModel, "ollama-model", "", "可选：指定本地 Ollama 模型名称")
	flag.StringVar(&opts.OllamaURL, "ollama-url", "http://localhost:11434", "可选：本地 Ollama 服务地址")
	flag.BoolVar(&opts.FailOnHigh, "fail-on-high", false, "CI 门禁模式：若存在高危风险则返回退出码 2")
	flag.BoolVar(&opts.JSONOutput, "json", false, "以结构化 JSON 输出巡检摘要与报告")
	flag.StringVar(&opts.ServeAGUI, "serve-agui", "", "启动标准 AG-UI SSE HTTP 服务监听地址（例如 :8090）")
	flag.StringVar(&opts.CORSOrigins, "cors-origin", "", "可选：AG-UI 服务端允许的 CORS Origin（逗号分隔，例如 http://localhost:3000）")
	flag.Parse()
	opts.Output = os.Stdout

	ctx := context.Background()

	if opts.ServeAGUI != "" {
		bundle, err := buildAuditAgent(ctx, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "secops-audit 初始化失败: %v\n", err)
			os.Exit(1)
		}
		defer bundle.Close()

		var aguiOpts []core.AGUIOption
		if origins := parseCORSOrigins(opts.CORSOrigins); len(origins) > 0 {
			aguiOpts = append(aguiOpts, core.WithAGUICORS(origins...))
		}

		srv := &http.Server{
			Addr:              opts.ServeAGUI,
			Handler:           newAGUIMux(bundle.Agent, aguiOpts...),
			ReadHeaderTimeout: 10 * time.Second,
		}
		fmt.Printf("secops-audit (Synth %s) AG-UI SSE 服务监听于 http://%s/agui （模式: %s, WASM 密钥指纹: %s）\n",
			synth.Version, opts.ServeAGUI, bundle.ProviderMode, bundle.KeyFinger)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "AG-UI 服务异常退出: %v\n", err)
			os.Exit(1)
		}
		return
	}

	summary, err := runAudit(ctx, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "secops-audit 巡检失败: %v\n", err)
		os.Exit(1)
	}
	if opts.FailOnHigh && summary.HighFindings > 0 {
		fmt.Fprintf(os.Stderr, "secops-audit 门禁拦截：检出 %d 项高危风险\n", summary.HighFindings)
		os.Exit(2)
	}
}
