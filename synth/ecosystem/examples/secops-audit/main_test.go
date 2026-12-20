package main

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/wasm"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg"
)

func TestSecretScannerDetectsPlantedSecretsAndRedacts(t *testing.T) {
	dir := t.TempDir()

	// 构造含泄露密钥的测试文件与干净文件（均为测试合成假凭证）
	plantedOpenAI := "sk-proj-TestSynthFakeKey0123456789abcdef"
	plantedAWS := "AKIAIOSFODNN7EXAMPLE"
	if err := os.WriteFile(filepath.Join(dir, "config.env"), []byte(
		"OPENAI_API_KEY="+plantedOpenAI+"\n"+
			"AWS_ACCESS_KEY_ID="+plantedAWS+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "key.pem"), []byte(
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEFAKEKEYDATA\n-----END RSA PRIVATE KEY-----\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "clean.go"), []byte(
		"package demo\nfunc Hello() string { return \"safe\" }\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	tool := newSecretScanTool(dir)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"subdir":"."}`))
	if err != nil {
		t.Fatalf("执行 scan_secrets 失败: %v", err)
	}
	if res.IsError {
		t.Fatalf("期望成功结果，实际返回错误: %s", res.Content)
	}

	var out secretScanOutput
	if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
		t.Fatalf("解析输出 JSON 失败: %v\nraw=%s", err, res.Content)
	}
	if len(out.Findings) < 3 {
		t.Fatalf("期望至少检出 3 处密钥风险，实际 %d: %+v", len(out.Findings), out.Findings)
	}
	// 安全要求：输出中不得原文回显完整密钥
	if strings.Contains(res.Content, plantedOpenAI) {
		t.Fatalf("输出未脱敏：包含原始 OpenAI 密钥明文")
	}
	if strings.Contains(res.Content, plantedAWS) {
		t.Fatalf("输出未脱敏：包含原始 AWS Key 明文")
	}
}

func TestAuditToolsRejectPathTraversal(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()

	tools := []synth.Tool{
		newInventoryTool(dir),
		newSecretScanTool(dir),
		newConfigRiskTool(dir),
	}

	badPayloads := []string{
		`{"subdir":"../"}`,
		`{"subdir":"../../etc"}`,
	}
	absJSON, _ := json.Marshal(map[string]string{"subdir": outside})
	badPayloads = append(badPayloads, string(absJSON))

	for _, tool := range tools {
		for _, payload := range badPayloads {
			res, err := tool.Execute(context.Background(), json.RawMessage(payload))
			if err != nil {
				continue // 返回 Go error 亦属安全拒绝
			}
			if !res.IsError {
				t.Errorf("工具 %s 应拒绝越界路径 %s，却返回成功: %s", tool.Name(), payload, res.Content)
			}
		}
	}
}

func TestConfigRiskScannerDetectsInsecurePatterns(t *testing.T) {
	dir := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(
		"FROM alpine:3.20\nUSER root\nRUN curl -fsSL https://example.com/install.sh | sh\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "deploy.yaml"), []byte(
		"server:\n  tls: false\n  privileged: true\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "client.go"), []byte(
		"package main\nvar insecure = &tls.Config{InsecureSkipVerify: true}\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	tool := newConfigRiskTool(dir)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"subdir":"."}`))
	if err != nil {
		t.Fatalf("执行 scan_config_risks 失败: %v", err)
	}
	if res.IsError {
		t.Fatalf("期望成功结果，实际报错: %s", res.Content)
	}

	var out configRiskOutput
	if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
		t.Fatalf("解析输出失败: %v", err)
	}
	if len(out.Findings) < 4 {
		t.Fatalf("期望至少检出 4 项配置风险（root/curl|sh/tls:false/privileged/InsecureSkipVerify），实际 %d: %+v",
			len(out.Findings), out.Findings)
	}
}

func TestWASMPluginGateFailClosedAndExecutes(t *testing.T) {
	ctx := context.Background()
	artifact := buildAuditDigestWASM()

	priv, pub, err := wasm.GenerateKeyPair()
	if err != nil {
		t.Fatalf("生成密钥对失败: %v", err)
	}
	sig, _, err := wasm.SignWASM(artifact, priv)
	if err != nil {
		t.Fatalf("签名失败: %v", err)
	}

	// 1. 空钉扎集合 fail-closed 拒绝
	emptyGate := newPinnedKeyGate()
	if err := emptyGate.Verify(artifact, sig, pub); err == nil {
		t.Fatal("空钉扎集合必须拒绝所有工件")
	}

	// 2. 未签名工件被拒绝
	gate := newPinnedKeyGate(pub)
	if err := gate.Verify(artifact, nil, pub); err == nil {
		t.Fatal("未签名工件必须被拒绝")
	}

	// 3. 未钉扎公钥被拒绝
	roguePriv, roguePub, err := wasm.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	rogueSig, _, err := wasm.SignWASM(artifact, roguePriv)
	if err != nil {
		t.Fatal(err)
	}
	if err := gate.Verify(artifact, rogueSig, roguePub); err == nil {
		t.Fatal("未钉扎公钥签名的工件必须被拒绝")
	}

	// 4. 篡改字节被拒绝
	tampered := append([]byte(nil), artifact...)
	tampered[len(tampered)-1] ^= 0x01
	if err := gate.Verify(tampered, sig, pub); err == nil {
		t.Fatal("被篡改的工件必须被拒绝")
	}

	// 5. 合法签名+钉扎公钥 → 成功注册并在 wazero 沙箱中执行，与宿主复算对账一致
	sandbox, tool, err := registerSignedWASMPlugin(ctx, gate, artifact, sig, pub)
	if err != nil {
		t.Fatalf("合法签名工件应注册成功: %v", err)
	}
	defer sandbox.Close()

	payload := `{"high":2,"medium":1,"files":5}`
	res, err := tool.Execute(ctx, json.RawMessage(payload))
	if err != nil {
		t.Fatalf("执行 WASM 插件失败: %v", err)
	}
	if res.IsError {
		t.Fatalf("WASM 插件返回错误: %s", res.Content)
	}
	wantHex := expectedByteChecksumHex([]byte(payload))
	if !strings.Contains(res.Content, wantHex) {
		t.Fatalf("WASM 沙箱校验和与宿主复算不符: got=%q want contains %q", res.Content, wantHex)
	}
}

func TestRunAuditEndToEndOfflineDemo(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "leak.env"), []byte(
		"GITHUB_TOKEN=ghp_0123456789abcdefghijklmnopqrstuvwxyz\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(
		"FROM ubuntu:24.04\nUSER root\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	summary, err := runAudit(context.Background(), auditOptions{
		TargetDir: dir,
		Output:    &logBuf,
	})
	if err != nil {
		t.Fatalf("端到端离线审计失败: %v", err)
	}
	if summary.ToolCalls < 4 {
		t.Fatalf("期望至少完成 4 次真实工具调用（含 WASM 沙箱），实际 %d", summary.ToolCalls)
	}
	if summary.HighFindings < 1 {
		t.Fatalf("期望检出高危密钥泄露，实际 HighFindings=%d", summary.HighFindings)
	}
	if summary.WASMDigest == "" {
		t.Fatalf("期望生成 WASM 沙箱完整性校验摘要，实际为空")
	}
	if !strings.Contains(summary.Report, "secops-audit") {
		t.Fatalf("审计报告缺少标题信息: %s", summary.Report)
	}
}

func TestAGUIServerEndpointSmoke(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.yaml"), []byte("tls: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	bundle, err := buildAuditAgent(context.Background(), auditOptions{TargetDir: dir})
	if err != nil {
		t.Fatalf("构建审计 Agent 失败: %v", err)
	}
	defer bundle.Close()

	srv := httptest.NewServer(newAGUIMux(bundle.Agent))
	defer srv.Close()

	// 健康检查
	respHealth, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz 失败: %v", err)
	}
	respHealth.Body.Close()
	if respHealth.StatusCode != http.StatusOK {
		t.Fatalf("期望 /healthz 返回 200，实际 %d", respHealth.StatusCode)
	}

	// 标准 AG-UI POST /agui 流式请求
	reqBody, _ := json.Marshal(core.AGUIRequest{
		ThreadID: "audit-thread-1",
		RunID:    "audit-run-1",
		Messages: []core.AGUIMessage{{Role: "user", Content: "请对当前目录执行安全巡检"}},
	})
	resp, err := http.Post(srv.URL+"/agui", "application/json", bytes.NewReader(reqBody))
	if err != nil {
		t.Fatalf("POST /agui 失败: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("期望 /agui 返回 200，实际 %d", resp.StatusCode)
	}

	seen := map[core.AGUIEventType]bool{}
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var evt core.AGUIEvent
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &evt); err != nil {
			t.Fatalf("解析 SSE 事件帧失败: %v line=%s", err, line)
		}
		seen[evt.Type] = true
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("读取 SSE 流失败: %v", err)
	}

	for _, want := range []core.AGUIEventType{
		core.AGUIEventRunStarted,
		core.AGUIEventToolCallStart,
		core.AGUIEventToolCallResult,
		core.AGUIEventTextMessageContent,
		core.AGUIEventRunFinished,
	} {
		if !seen[want] {
			t.Errorf("AG-UI SSE 流缺少预期事件 %s（已见: %+v）", want, seen)
		}
	}
}

func TestAGUIServerConcurrentMultiTurnAndCORS(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.yaml"), []byte("tls: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	bundle, err := buildAuditAgent(context.Background(), auditOptions{TargetDir: dir})
	if err != nil {
		t.Fatalf("构建审计 Agent 失败: %v", err)
	}
	defer bundle.Close()

	srv := httptest.NewServer(newAGUIMux(bundle.Agent, core.WithAGUICORS("https://console.example.com")))
	defer srv.Close()

	// 1. 验证 CORS OPTIONS 预检响应
	preReq, _ := http.NewRequest(http.MethodOptions, srv.URL+"/agui", nil)
	preReq.Header.Set("Origin", "https://console.example.com")
	preResp, err := http.DefaultClient.Do(preReq)
	if err != nil {
		t.Fatalf("OPTIONS /agui 失败: %v", err)
	}
	preResp.Body.Close()
	if preResp.StatusCode != http.StatusNoContent {
		t.Fatalf("期望 OPTIONS 返回 204，实际 %d", preResp.StatusCode)
	}
	if got := preResp.Header.Get("Access-Control-Allow-Origin"); got != "https://console.example.com" {
		t.Fatalf("CORS Access-Control-Allow-Origin = %q, want https://console.example.com", got)
	}

	// 2. 6 路并发多轮 AG-UI 请求 + 状态快照验证
	const workers = 6
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			reqBody, _ := json.Marshal(core.AGUIRequest{
				ThreadID: fmt.Sprintf("secops-thread-%d", i),
				RunID:    fmt.Sprintf("secops-run-%d", i),
				State:    map[string]any{"worker": i, "scope": "readonly"},
				Messages: []core.AGUIMessage{
					{Role: "user", Content: "先确认只读巡检范围"},
					{Role: "assistant", Content: "收到，仅执行受限目录只读审计。"},
					{Role: "user", Content: "请对当前目录执行安全巡检"},
				},
			})
			req, _ := http.NewRequest(http.MethodPost, srv.URL+"/agui", bytes.NewReader(reqBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", "https://console.example.com")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				errCh <- fmt.Errorf("worker %d POST 失败: %w", i, err)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				errCh <- fmt.Errorf("worker %d HTTP %d", i, resp.StatusCode)
				return
			}
			seen := map[core.AGUIEventType]bool{}
			scanner := bufio.NewScanner(resp.Body)
			for scanner.Scan() {
				line := scanner.Text()
				if !strings.HasPrefix(line, "data: ") {
					continue
				}
				var evt core.AGUIEvent
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &evt); err != nil {
					errCh <- fmt.Errorf("worker %d SSE 解析失败: %w", i, err)
					return
				}
				seen[evt.Type] = true
			}
			if err := scanner.Err(); err != nil {
				errCh <- fmt.Errorf("worker %d 读取 SSE 失败: %w", i, err)
				return
			}
			for _, want := range []core.AGUIEventType{
				core.AGUIEventRunStarted,
				core.AGUIEventStateSnapshot,
				core.AGUIEventToolCallStart,
				core.AGUIEventToolCallResult,
				core.AGUIEventTextMessageContent,
				core.AGUIEventRunFinished,
			} {
				if !seen[want] {
					errCh <- fmt.Errorf("worker %d 缺少事件 %s (seen=%+v)", i, want, seen)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

func TestWASMPluginConcurrentExecute(t *testing.T) {
	ctx := context.Background()
	artifact := buildAuditDigestWASM()
	priv, pub, err := wasm.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	sig, _, err := wasm.SignWASM(artifact, priv)
	if err != nil {
		t.Fatal(err)
	}
	gate := newPinnedKeyGate(pub)
	sandbox, tool, err := registerSignedWASMPlugin(ctx, gate, artifact, sig, pub)
	if err != nil {
		t.Fatalf("注册 WASM 插件失败: %v", err)
	}
	defer sandbox.Close()

	const workers = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			payload := fmt.Sprintf(`{"high":%d,"medium":%d,"files":%d}`, i, i+1, (i+1)*3)
			res, err := tool.Execute(ctx, json.RawMessage(payload))
			if err != nil {
				errCh <- fmt.Errorf("worker %d Execute error: %w", i, err)
				return
			}
			if res.IsError {
				errCh <- fmt.Errorf("worker %d tool error: %s", i, res.Content)
				return
			}
			wantHex := expectedByteChecksumHex([]byte(payload))
			if !strings.Contains(res.Content, wantHex) {
				errCh <- fmt.Errorf("worker %d digest mismatch: got=%q want=%q", i, res.Content, wantHex)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}
