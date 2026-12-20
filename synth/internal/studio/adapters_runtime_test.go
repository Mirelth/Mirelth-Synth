package studio

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	agentcost "github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent/cost"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/events"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/llm"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/persist"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/tools/lifecycle"
)

// waitForRecorder 等待记录器消费到 n 条事件（订阅消费是异步的）。
func waitForRecorder(t *testing.T, rec *EventRecorder, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rec.Received() >= n {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("记录器仅收到 %d 条事件, want >= %d", rec.Received(), n)
}

// publishTurn 发布一轮完整的 ReAct 事件序列（turn.start → llm.call →
// tool.call → tool.result → turn.end）。
func publishTurn(t *testing.T, bus *events.Bus, source, requestID string, turn int, base time.Time) {
	t.Helper()
	seq := []struct {
		typ    events.EventType
		offset time.Duration
		pload  map[string]any
	}{
		{events.EventTurnStart, 0, map[string]any{"turn": turn, "request_id": requestID}},
		{events.EventLLMCall, 5 * time.Millisecond, map[string]any{"turn": turn, "request_id": requestID}},
		{events.EventToolCall, 10 * time.Millisecond, map[string]any{
			"turn": turn, "request_id": requestID, "tool": "read_file",
			"args": `{"path":"a.txt","api_key":"sk-secret-value"}`,
		}},
		{events.EventToolResult, 20 * time.Millisecond, map[string]any{
			"turn": turn, "request_id": requestID, "tool": "read_file",
		}},
		{events.EventTurnEnd, 30 * time.Millisecond, map[string]any{"turn": turn, "request_id": requestID}},
	}
	for _, s := range seq {
		if err := bus.PublishAsync(events.Event{
			Type:      s.typ,
			Source:    source,
			Timestamp: base.Add(s.offset),
			Payload:   s.pload,
		}); err != nil {
			t.Fatalf("发布事件失败: %v", err)
		}
	}
}

// TestEventRecorderTimeline 事件总线聚合：按 run 聚合 turn 序列，
// turn 耗时取 turn.start → turn.end 时间差，工具耗时取 call → result。
func TestEventRecorderTimeline(t *testing.T) {
	bus := events.NewBus(64)
	defer bus.Close()
	rec := NewEventRecorder(bus, 128)
	defer rec.Close()

	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	publishTurn(t, bus, "agent-a", "req-1", 0, base)
	waitForRecorder(t, rec, 5)

	tl := rec.Timeline("")
	if len(tl.Runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(tl.Runs))
	}
	run := tl.Runs[0]
	if run.RunID != "agent-a#req-1" || run.Agent != "agent-a" || run.Turns != 1 {
		t.Fatalf("run = %+v", run)
	}
	wantKinds := []string{"turn.start", "llm.call", "tool.call", "tool.result", "turn.end"}
	if len(run.Events) != len(wantKinds) {
		t.Fatalf("events = %d, want %d: %+v", len(run.Events), len(wantKinds), run.Events)
	}
	for i, kind := range wantKinds {
		if run.Events[i].Kind != kind {
			t.Errorf("events[%d].Kind = %q, want %q", i, run.Events[i].Kind, kind)
		}
	}
	if got := run.Events[4].DurationMs; got != 30 {
		t.Errorf("turn.end 耗时 = %d, want 30", got)
	}
	if got := run.Events[3].DurationMs; got != 10 {
		t.Errorf("tool.result 耗时 = %d, want 10", got)
	}

	// run 过滤
	if filtered := rec.Timeline("agent-a#req-1"); len(filtered.Runs) != 1 {
		t.Errorf("按 runID 过滤 = %d 条, want 1", len(filtered.Runs))
	}
	if filtered := rec.Timeline("no-such-run"); len(filtered.Runs) != 0 {
		t.Errorf("未知 runID 过滤 = %d 条, want 0", len(filtered.Runs))
	}
}

// TestEventRecorderToolInvocations 工具调用面板：名/脱敏参数/耗时/状态。
func TestEventRecorderToolInvocations(t *testing.T) {
	bus := events.NewBus(64)
	defer bus.Close()
	rec := NewEventRecorder(bus, 128)
	defer rec.Close()

	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	publishTurn(t, bus, "agent-a", "req-1", 0, base)
	// 第二次工具调用没有结果事件 → running
	if err := bus.PublishAsync(events.Event{
		Type: events.EventToolCall, Source: "agent-a", Timestamp: base.Add(time.Second),
		Payload: map[string]any{"turn": 1, "request_id": "req-1", "tool": "shell"},
	}); err != nil {
		t.Fatalf("发布事件失败: %v", err)
	}
	waitForRecorder(t, rec, 6)

	items := rec.Invocations("")
	if len(items) != 2 {
		t.Fatalf("invocations = %d, want 2: %+v", len(items), items)
	}
	first := items[0]
	if first.Tool != "read_file" || first.Status != "ok" || first.DurationMs != 10 {
		t.Errorf("first = %+v", first)
	}
	if !first.ArgsMasked || strings.Contains(first.Args, "sk-secret-value") || !strings.Contains(first.Args, "***") {
		t.Errorf("参数未脱敏: %+v", first)
	}
	second := items[1]
	if second.Tool != "shell" || second.Status != "running" || second.DurationMs != 0 {
		t.Errorf("second = %+v", second)
	}

	if filtered := rec.Invocations("agent-a#req-1"); len(filtered) != 2 {
		t.Errorf("按 runID 过滤 = %d, want 2", len(filtered))
	}
}

// TestMaskArgs 脱敏与截断：敏感键值置 ***，超长截断并标记脱敏。
func TestMaskArgs(t *testing.T) {
	masked, changed := maskArgs(`{"path":"a.txt","api_key":"sk-123","token":"abc"}`, 256)
	if !changed {
		t.Error("敏感键未触发脱敏标记")
	}
	for _, secret := range []string{"sk-123", "\"abc\""} {
		if strings.Contains(masked, secret) {
			t.Errorf("脱敏后仍包含 %q: %s", secret, masked)
		}
	}
	if !strings.Contains(masked, "a.txt") {
		t.Errorf("普通参数被误删: %s", masked)
	}

	long := strings.Repeat("x", 400)
	truncated, _ := maskArgs(long, 64)
	if len([]rune(truncated)) > 65 {
		t.Errorf("截断后长度 = %d runes, want <= 65", len([]rune(truncated)))
	}

	if got, changed := maskArgs("", 64); got != "" || changed {
		t.Errorf("空参数 = (%q, %v), want (\"\", false)", got, changed)
	}
}

// TestMaskArgsNested 嵌套对象/数组中的敏感键也必须脱敏。
func TestMaskArgsNested(t *testing.T) {
	masked, changed := maskArgs(`{"headers":{"Authorization":"Bearer sk-1"},"items":[{"api_key":"sk-2","path":"a"}]}`, 512)
	if !changed {
		t.Fatal("嵌套敏感键未触发脱敏标记")
	}
	for _, secret := range []string{"sk-1", "sk-2"} {
		if strings.Contains(masked, secret) {
			t.Errorf("嵌套脱敏后仍包含 %q: %s", secret, masked)
		}
	}
	if !strings.Contains(masked, "a") {
		t.Errorf("普通参数被误删: %s", masked)
	}
}

// TestMaskArgsRootArray 顶层 JSON 数组（无对象包裹）必须脱敏。
func TestMaskArgsRootArray(t *testing.T) {
	masked, changed := maskArgs(`[{"api_key":"sk-array-secret","path":"a"}]`, 512)
	if !changed {
		t.Fatal("顶层数组敏感键未触发脱敏标记")
	}
	if strings.Contains(masked, "sk-array-secret") {
		t.Errorf("顶层数组脱敏后仍包含密钥: %s", masked)
	}
	if !strings.Contains(masked, "***") || !strings.Contains(masked, "a") {
		t.Errorf("顶层数组脱敏结果不符: %s", masked)
	}
}

// TestMaskArgsRootString 顶层 JSON 字符串与非 JSON 文本同样按敏感模式脱敏。
func TestMaskArgsRootString(t *testing.T) {
	cases := []string{
		`"Bearer sk-string-secret"`,
		"Authorization: Bearer sk-string-secret",
		"api_key=sk-plain-secret path=a",
		`"sk-abcdefgh12345678"`,
	}
	for _, raw := range cases {
		masked, changed := maskArgs(raw, 512)
		if !changed {
			t.Errorf("未触发脱敏: %q", raw)
			continue
		}
		if strings.Contains(masked, "sk-string-secret") || strings.Contains(masked, "sk-plain-secret") || strings.Contains(masked, "sk-abcdefgh12345678") {
			t.Errorf("脱敏后仍包含密钥: %q -> %q", raw, masked)
		}
		if !strings.Contains(masked, "***") {
			t.Errorf("脱敏结果缺少 ***: %q", masked)
		}
	}

	if got, changed := maskArgs("echo hello", 64); changed || got != "echo hello" {
		t.Errorf("普通文本被误改: (%q, %v)", got, changed)
	}
}

// TestMaskArgsAuthSchemes Basic/Digest 凭据本体必须整体脱敏（JSON 与非 JSON）。
func TestMaskArgsAuthSchemes(t *testing.T) {
	const (
		basicToken     = "dXNlcjpwYXNz"
		digestResponse = "6629fae49393a05397450978507c4ef1"
	)
	cases := []string{
		`{"command":"curl -H 'Authorization: Basic dXNlcjpwYXNz' http://x"}`,
		`"Basic dXNlcjpwYXNz"`,
		"Authorization: Basic dXNlcjpwYXNz",
		`Authorization: Digest username="Mufasa", response="6629fae49393a05397450978507c4ef1"`,
	}
	for _, raw := range cases {
		masked, changed := maskArgs(raw, 512)
		if !changed {
			t.Errorf("未触发脱敏: %q", raw)
			continue
		}
		if strings.Contains(masked, basicToken) || strings.Contains(masked, digestResponse) {
			t.Errorf("凭据本体泄露: %q -> %q", raw, masked)
		}
		if !strings.Contains(masked, "***") {
			t.Errorf("脱敏结果缺少 ***: %q", masked)
		}
	}
}

// TestMaskArgsAuthSchemeBoundaries 认证正则的边界：短令牌必须脱敏，
// 普通英文短语/技术描述不得被误判为凭据。
func TestMaskArgsAuthSchemeBoundaries(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		secret string
		mask   bool
	}{
		{"短 Bearer", "Authorization: Bearer abc123", "abc123", true},
		{"裸 Bearer 无下限", "Bearer abc", "abc", true},
		{"短 Basic（user:pass）", "Authorization: Basic dTpw", "dTpw", true},
		{"Basic 长凭据", "Authorization: Basic dXNlcjpwYXNz", "dXNlcjpwYXNz", true},
		{"普通文本 basic", "basic authentication is enabled", "", false},
		{"普通文本 digest", "the digest algorithm = sha256 and file path /tmp/x", "", false},
	}
	for _, tc := range cases {
		masked, changed := maskArgs(tc.raw, 512)
		if changed != tc.mask {
			t.Errorf("%s: changed = %v, want %v (%q -> %q)", tc.name, changed, tc.mask, tc.raw, masked)
			continue
		}
		if !tc.mask {
			if masked != tc.raw {
				t.Errorf("%s: 普通文本被改写: %q -> %q", tc.name, tc.raw, masked)
			}
			continue
		}
		if strings.Contains(masked, tc.secret) {
			t.Errorf("%s: 凭据泄露: %q -> %q", tc.name, tc.raw, masked)
		}
		if !strings.Contains(masked, "***") {
			t.Errorf("%s: 缺少 ***: %q", tc.name, masked)
		}
	}
}

// TestMaskArgsAuthStructured 结构化认证脱敏的 8 个样本：
// 任意方案/引号逗号多参数/tab/大小写都要整体遮蔽，普通技术文本不得误伤。
func TestMaskArgsAuthStructured(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		mask bool
	}{
		{"裸 Digest", `digest username="a,b", realm="r", response="deadbeef"`, true},
		{"Authorization Digest 多参数", `Authorization: Digest username="a,b", nonce="n", response="deadbeef"`, true},
		{"自定义方案", "Authorization: Custom abcdef", true},
		{"Proxy-Authorization", "Proxy-Authorization: Basic dTpw", true},
		{"大小写与等号分隔", "authorization=BEARER AbC123", true},
		{"tab 分隔", "Authorization:\tBasic\tdTpw", true},
		{"反例 basic 普通文本", "basic authentication is enabled", false},
		{"反例 digest 普通文本", "digest algorithm = sha256", false},
	}
	for _, tc := range cases {
		masked, changed := maskArgs(tc.raw, 512)
		if changed != tc.mask {
			t.Errorf("%s: changed = %v, want %v (%q -> %q)", tc.name, changed, tc.mask, tc.raw, masked)
			continue
		}
		if !tc.mask {
			if masked != tc.raw {
				t.Errorf("%s: 普通文本被改写: %q -> %q", tc.name, tc.raw, masked)
			}
			continue
		}
		if masked != "***" {
			t.Errorf("%s: 输出 = %q, want 整体 ***", tc.name, masked)
		}
	}
}

// TestLifecycleSignatureService 验签面板数据源：已注册候选的签名状态与
// 公钥指纹（SHA-256 前 4 字节 hex，与 wasm.KeyFingerprint 同口径）。
func TestLifecycleSignatureService(t *testing.T) {
	priv, err := lifecycle.GenerateKeyPairEd25519()
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	pubKey := base64.StdEncoding.EncodeToString(pub)

	mgr := lifecycle.NewManager()
	if err := mgr.Enroll(lifecycle.Candidate{
		ID: "c1", Name: "calc", Domain: "math",
	}); err != nil {
		t.Fatalf("登记候选失败: %v", err)
	}
	// 公钥经 Manager.SetSignerKey 持久化（与 AutoLoop 注册段同一入口）。
	if err := mgr.SetSignerKey("c1", pubKey); err != nil {
		t.Fatalf("持久化签名公钥失败: %v", err)
	}
	if err := mgr.AttachArtifact("c1", []byte("wasm-bytes")); err != nil {
		t.Fatalf("附加工件失败: %v", err)
	}
	for _, probe := range []string{"generation", "rehearsal", "adversarial", "cosign"} {
		if err := mgr.Advance("c1", lifecycle.Evidence{Probe: probe, Pass: true, Detail: probe}); err != nil {
			t.Fatalf("推进 %s 失败: %v", probe, err)
		}
	}
	// 仅登记未注册的候选不出现在面板（只展示已验签工具）
	if err := mgr.Enroll(lifecycle.Candidate{ID: "c2", Name: "draft", Domain: "math"}); err != nil {
		t.Fatalf("登记候选失败: %v", err)
	}

	svc := NewLifecycleSignatureService(mgr)
	items, err := svc.Signatures(context.Background())
	if err != nil {
		t.Fatalf("Signatures 失败: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1: %+v", len(items), items)
	}
	it := items[0]
	if it.ToolID != "c1" || it.ToolName != "calc" || !it.Registered || it.Stage != "signed_registered" {
		t.Errorf("item = %+v", it)
	}
	if it.Algorithm != "ed25519" || it.KeyFormat != "base64-raw" {
		t.Errorf("algorithm/format = %q/%q, want ed25519/base64-raw", it.Algorithm, it.KeyFormat)
	}
	if len(it.KeyFingerprint) != 8 {
		t.Errorf("公钥指纹 = %q, want 8 个 hex 字符", it.KeyFingerprint)
	}
	if want := keyFingerprint(pub); it.KeyFingerprint != want {
		t.Errorf("指纹 = %q, want %q（对公钥原始字节取哈希）", it.KeyFingerprint, want)
	}
	if it.ArtifactSHA == "" || it.RegisteredAt == "" {
		t.Errorf("工件哈希/注册时间缺失: %+v", it)
	}
}

// TestSignatureMetadata 算法/格式/指纹全部来自密钥材料解析，
// 无法识别时留空，不硬编码算法名。
func TestSignatureMetadata(t *testing.T) {
	priv, err := lifecycle.GenerateKeyPairEd25519()
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatalf("编码公钥失败: %v", err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成 ECDSA 密钥失败: %v", err)
	}
	ecDER, err := x509.MarshalPKIXPublicKey(&ecPriv.PublicKey)
	if err != nil {
		t.Fatalf("编码 ECDSA 公钥失败: %v", err)
	}
	ecPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: ecDER}))

	cases := []struct {
		name      string
		key       string
		algorithm string
		format    string
		fp        string
	}{
		{name: "pem-ed25519", key: pemKey, algorithm: "ed25519", format: "pem", fp: keyFingerprint(pub)},
		{name: "pem-ecdsa", key: ecPEM, algorithm: "ecdsa-p256", format: "pem", fp: keyFingerprint(ecDER)},
		{name: "base64-raw-ed25519", key: base64.StdEncoding.EncodeToString(pub), algorithm: "ed25519", format: "base64-raw", fp: keyFingerprint(pub)},
		{name: "unparsed", key: "not a key!", algorithm: "", format: "unparsed", fp: keyFingerprint([]byte("not a key!"))},
		{name: "empty", key: "", algorithm: "", format: "", fp: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			algorithm, format, fp := signatureMetadata(tc.key)
			if algorithm != tc.algorithm || format != tc.format || fp != tc.fp {
				t.Errorf("signatureMetadata(%q) = (%q, %q, %q), want (%q, %q, %q)",
					tc.key, algorithm, format, fp, tc.algorithm, tc.format, tc.fp)
			}
		})
	}
}

// TestCostService Token/成本数据源：聚合模型维度与最近调用。
func TestCostService(t *testing.T) {
	tracker := agentcost.NewCostTracker(map[string]llm.ModelPricing{
		"gpt-x": {Model: "gpt-x", PromptPricePer1M: 1, CompletionPricePer1M: 2},
	}, nil)
	for i := 0; i < 2; i++ {
		if err := tracker.Record("gpt-x", "sess-1", "agent-a", llm.Usage{
			PromptTokens: 1_000_000, CompletionTokens: 1_000_000, TotalTokens: 2_000_000,
		}); err != nil {
			t.Fatalf("Record 失败: %v", err)
		}
	}

	svc := NewCostService(tracker)
	report, err := svc.Report(context.Background())
	if err != nil {
		t.Fatalf("Report 失败: %v", err)
	}
	if report.TotalTokens != 4_000_000 || report.Calls != 2 {
		t.Errorf("totals = %+v", report)
	}
	if report.TotalCostUSD <= 0 {
		t.Errorf("成本 = %v, want > 0", report.TotalCostUSD)
	}
	if len(report.Models) != 1 || report.Models[0].Model != "gpt-x" || report.Models[0].Calls != 2 {
		t.Errorf("models = %+v", report.Models)
	}
	if len(report.Recent) != 2 || report.Recent[0].SessionID != "sess-1" {
		t.Errorf("recent = %+v", report.Recent)
	}
}

// fakeCheckpointStore 内存版 CheckpointStore（只读面板测试用）。
type fakeCheckpointStore struct {
	states     map[string]*persist.AgentState
	listCalls  []string
	loadCalled bool
}

func (f *fakeCheckpointStore) Save(context.Context, *persist.AgentState) error { return nil }

func (f *fakeCheckpointStore) Load(_ context.Context, agentID string) (*persist.AgentState, error) {
	f.loadCalled = true
	state, ok := f.states[agentID]
	if !ok {
		return nil, persist.ErrCheckpointNotFound
	}
	return state, nil
}

func (f *fakeCheckpointStore) List(_ context.Context, sessionID string) ([]*persist.AgentState, error) {
	f.listCalls = append(f.listCalls, sessionID)
	var out []*persist.AgentState
	for _, state := range f.states {
		if state.SessionID == sessionID {
			out = append(out, state)
		}
	}
	return out, nil
}

func (f *fakeCheckpointStore) Delete(context.Context, string) error { return nil }

// TestCheckpointService session 过滤、摘要映射与只读详情（含脱敏工具参数）。
func TestCheckpointService(t *testing.T) {
	store := &fakeCheckpointStore{states: map[string]*persist.AgentState{
		"agent-a": {
			AgentID: "agent-a", SessionID: "sess-1", Status: "running", TurnCount: 2,
			Messages: []persist.CheckpointMessage{
				{Role: "user", Content: "读取 a.txt"},
				{Role: "assistant", ToolCalls: []persist.CheckpointToolCall{{
					ID: "call-1", Name: "read_file", Args: `{"path":"a.txt","api_key":"sk-123"}`,
				}}},
			},
			Metrics: persist.CheckpointMetrics{TotalTurns: 2, TotalTools: 1, Duration: "1.2s", ToolLatency: "10ms"},
			SavedAt: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC),
		},
	}}
	svc := NewCheckpointService(store)

	// 空 session 不查库（store 的 List 需要 session 维度，空值语义不明确）
	empty, err := svc.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List 空 session 失败: %v", err)
	}
	if len(empty) != 0 || len(store.listCalls) != 0 {
		t.Errorf("空 session 触发了查询: items=%d calls=%v", len(empty), store.listCalls)
	}

	items, err := svc.List(context.Background(), "sess-1")
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if len(items) != 1 || items[0].AgentID != "agent-a" || items[0].TurnCount != 2 || items[0].TotalTools != 1 {
		t.Fatalf("items = %+v", items)
	}

	detail, err := svc.Get(context.Background(), "agent-a")
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	if detail == nil || detail.Status != "running" || detail.Duration != "1.2s" || detail.ToolLatency != "10ms" {
		t.Fatalf("detail = %+v", detail)
	}
	if len(detail.Steps) != 2 {
		t.Fatalf("steps = %d, want 2: %+v", len(detail.Steps), detail.Steps)
	}
	toolStep := detail.Steps[1]
	if toolStep.Tool != "read_file" || !toolStep.ArgsMasked || strings.Contains(toolStep.Args, "sk-123") {
		t.Errorf("工具步骤未脱敏: %+v", toolStep)
	}

	missing, err := svc.Get(context.Background(), "missing")
	if err != nil || missing != nil {
		t.Errorf("未命中 = (%+v, %v), want (nil, nil)", missing, err)
	}
}

// TestEventRecorderBoundedBuffer 记录器容量上限：超出后保留最新事件。
func TestEventRecorderBoundedBuffer(t *testing.T) {
	bus := events.NewBus(64)
	defer bus.Close()
	rec := NewEventRecorder(bus, 2)
	defer rec.Close()

	for i := 0; i < 5; i++ {
		if err := bus.PublishAsync(events.Event{
			Type: events.EventTurnStart, Source: "agent-a", Timestamp: time.Now(),
			Payload: map[string]any{"turn": i},
		}); err != nil {
			t.Fatalf("发布事件失败: %v", err)
		}
	}
	waitForRecorder(t, rec, 5)
	if rec.Len() != 2 {
		t.Errorf("Len = %d, want 2（容量裁剪）", rec.Len())
	}
}

// TestEd25519SignerFingerprintMatchesWasmSigning 生命周期侧 Ed25519 签名器
// 与面板指纹口径一致性冒烟（同一公钥 → 同一指纹；签名为 SHA-256 摘要签名，
// 与 synth/wasm SignWASM 同口径）。
func TestEd25519SignerFingerprintMatchesWasmSigning(t *testing.T) {
	priv, err := lifecycle.GenerateKeyPairEd25519()
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	want := keyFingerprint(pub)
	algorithm, format, fp := signatureMetadata(base64.StdEncoding.EncodeToString(pub))
	if algorithm != "ed25519" || format != "base64-raw" || fp != want || len(fp) != 8 {
		t.Fatalf("signatureMetadata = (%q, %q, %q), want (ed25519, base64-raw, %q)", algorithm, format, fp, want)
	}

	sum := sha256.Sum256([]byte("artifact"))
	sig := ed25519.Sign(priv, sum[:])
	if !ed25519.Verify(pub, sum[:], sig) {
		t.Fatal("Ed25519 签名校验失败")
	}
}

// publishRealisticTurn 复刻真实 ReAct 循环的 payload 形态：
// turn.*/llm.* 为 map[string]int（发布侧不注入 request_id），
// tool.* 为 map[string]string（发布侧注入 request_id）。
func publishRealisticTurn(t *testing.T, bus *events.Bus, source, requestID string, turn int, base time.Time, fail bool) {
	t.Helper()
	publish := func(typ events.EventType, offset time.Duration, payload any) {
		t.Helper()
		if err := bus.PublishAsync(events.Event{
			Type: typ, Source: source, Timestamp: base.Add(offset), Payload: payload,
		}); err != nil {
			t.Fatalf("发布事件失败: %v", err)
		}
	}
	publish(events.EventTurnStart, 0, map[string]int{"turn": turn})
	publish(events.EventLLMCall, 5*time.Millisecond, map[string]int{"turn": turn})
	publish(events.EventToolCall, 10*time.Millisecond, map[string]string{
		"tool": "read_file", "turn": strconv.Itoa(turn), "request_id": requestID,
	})
	if fail {
		publish(events.EventAgentError, 20*time.Millisecond, map[string]string{
			"tool": "read_file", "error": "boom", "request_id": requestID,
		})
	} else {
		publish(events.EventToolResult, 20*time.Millisecond, map[string]string{
			"tool": "read_file", "request_id": requestID,
		})
	}
	publish(events.EventTurnEnd, 30*time.Millisecond, map[string]int{"turn": turn})
}

// TestEventRecorderRealReactEventShape 真实事件流中 turn 事件缺 request_id，
// 必须与该 agent 唯一的 request run 合并，而不是拆成两个 run。
func TestEventRecorderRealReactEventShape(t *testing.T) {
	bus := events.NewBus(64)
	defer bus.Close()
	rec := NewEventRecorder(bus, 128)
	defer rec.Close()

	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	publishRealisticTurn(t, bus, "agent-a", "req-1", 0, base, false)
	waitForRecorder(t, rec, 5)

	tl := rec.Timeline("")
	if len(tl.Runs) != 1 {
		t.Fatalf("runs = %d, want 1（turn 与 tool 事件应合并）: %+v", len(tl.Runs), tl.Runs)
	}
	run := tl.Runs[0]
	if run.RunID != "agent-a#req-1" || run.RequestID != "req-1" || run.Turns != 1 {
		t.Fatalf("run = %+v", run)
	}
	if len(run.Events) != 5 {
		t.Fatalf("events = %d, want 5: %+v", len(run.Events), run.Events)
	}
	if got := run.Events[1].Kind; got != "llm.call" {
		t.Errorf("events[1].Kind = %q, want llm.call（按时间合并）", got)
	}
	if got := run.Events[3].DurationMs; got != 10 {
		t.Errorf("工具耗时 = %d, want 10", got)
	}
	if got := run.Events[2].Status; got != "ok" {
		t.Errorf("tool.call 状态 = %q, want ok", got)
	}

	items := rec.Invocations("")
	if len(items) != 1 || items[0].Status != "ok" || items[0].DurationMs != 10 {
		t.Fatalf("invocations = %+v", items)
	}
	if filtered := rec.Timeline("agent-a#req-1"); len(filtered.Runs) != 1 || len(filtered.Runs[0].Events) != 5 {
		t.Errorf("按 request run 过滤 = %+v", filtered.Runs)
	}
}

// TestEventRecorderToolFailure 失败路径：真实 ReAct 循环用 agent.error
// 携带 tool 表示工具失败，面板必须标 error 而不是 running/ok。
func TestEventRecorderToolFailure(t *testing.T) {
	bus := events.NewBus(64)
	defer bus.Close()
	rec := NewEventRecorder(bus, 128)
	defer rec.Close()

	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	publishRealisticTurn(t, bus, "agent-a", "req-1", 0, base, true)
	// 明示 is_error 的 tool.result 也按失败处理
	if err := bus.PublishAsync(events.Event{
		Type: events.EventToolCall, Source: "agent-a", Timestamp: base.Add(time.Second),
		Payload: map[string]any{"tool": "shell", "turn": 1, "request_id": "req-1"},
	}); err != nil {
		t.Fatalf("发布事件失败: %v", err)
	}
	if err := bus.PublishAsync(events.Event{
		Type: events.EventToolResult, Source: "agent-a", Timestamp: base.Add(1100 * time.Millisecond),
		Payload: map[string]any{"tool": "shell", "request_id": "req-1", "is_error": true},
	}); err != nil {
		t.Fatalf("发布事件失败: %v", err)
	}
	waitForRecorder(t, rec, 7)

	items := rec.Invocations("")
	if len(items) != 2 {
		t.Fatalf("invocations = %d, want 2: %+v", len(items), items)
	}
	for _, it := range items {
		if it.Status != "error" {
			t.Errorf("工具 %s 状态 = %q, want error", it.Tool, it.Status)
		}
		want := int64(10)
		if it.Tool == "shell" {
			want = 100
		}
		if it.DurationMs != want {
			t.Errorf("工具 %s 耗时 = %d, want %d", it.Tool, it.DurationMs, want)
		}
	}

	tl := rec.Timeline("")
	if len(tl.Runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(tl.Runs))
	}
	var errorEvents int
	for _, ev := range tl.Runs[0].Events {
		if ev.Status == "error" {
			errorEvents++
		}
	}
	if errorEvents < 2 {
		t.Errorf("error 时间线条目 = %d, want >= 2: %+v", errorEvents, tl.Runs[0].Events)
	}
}

// TestEventRecorderConcurrentRequests 并发（请求时间窗重叠）时保留兜底 run：
// turn/llm 事件无法仅凭事件流可靠归属，不得强行并入任一 request run。
func TestEventRecorderConcurrentRequests(t *testing.T) {
	bus := events.NewBus(64)
	defer bus.Close()
	rec := NewEventRecorder(bus, 128)
	defer rec.Close()

	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	// run A（req-1）与 run B（req-2）交错执行；turn 事件不带 request_id。
	seq := []struct {
		typ     events.EventType
		offset  time.Duration
		payload any
	}{
		{events.EventTurnStart, 0, map[string]int{"turn": 0}},
		{events.EventTurnStart, 5 * time.Millisecond, map[string]int{"turn": 0}},
		{events.EventToolCall, 10 * time.Millisecond, map[string]any{"tool": "read_file", "turn": 0, "request_id": "req-1"}},
		{events.EventToolCall, 15 * time.Millisecond, map[string]any{"tool": "shell", "turn": 0, "request_id": "req-2"}},
		{events.EventToolResult, 20 * time.Millisecond, map[string]any{"tool": "read_file", "request_id": "req-1"}},
		{events.EventToolResult, 25 * time.Millisecond, map[string]any{"tool": "shell", "request_id": "req-2"}},
		{events.EventTurnEnd, 30 * time.Millisecond, map[string]int{"turn": 0}},
		{events.EventTurnEnd, 35 * time.Millisecond, map[string]int{"turn": 0}},
	}
	for _, s := range seq {
		if err := bus.PublishAsync(events.Event{
			Type: s.typ, Source: "agent-a", Timestamp: base.Add(s.offset), Payload: s.payload,
		}); err != nil {
			t.Fatalf("发布事件失败: %v", err)
		}
	}
	waitForRecorder(t, rec, len(seq))

	tl := rec.Timeline("")
	if len(tl.Runs) != 3 {
		t.Fatalf("runs = %d, want 3（兜底 + 两个 request run）: %+v", len(tl.Runs), tl.Runs)
	}
	keys := make(map[string]TurnRun)
	for _, run := range tl.Runs {
		keys[run.RunID] = run
	}
	for _, want := range []string{"agent-a", "agent-a#req-1", "agent-a#req-2"} {
		if _, ok := keys[want]; !ok {
			t.Errorf("缺少 run %q: %+v", want, keys)
		}
	}
	if got := len(keys["agent-a#req-1"].Events); got != 2 {
		t.Errorf("req-1 事件 = %d, want 2（仅工具事件）", got)
	}
	if got := len(keys["agent-a#req-2"].Events); got != 2 {
		t.Errorf("req-2 事件 = %d, want 2（仅工具事件）", got)
	}
}

// TestEventRecorderSequentialRequestRuns 顺序多轮且每轮都带 request_id：
// 每个 request key 独立按 turn 边界切分，2 个 run 各 5 条事件。
func TestEventRecorderSequentialRequestRuns(t *testing.T) {
	bus := events.NewBus(64)
	defer bus.Close()
	rec := NewEventRecorder(bus, 128)
	defer rec.Close()

	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	publishRealisticTurn(t, bus, "agent-a", "req-1", 0, base, false)
	publishRealisticTurn(t, bus, "agent-a", "req-2", 0, base.Add(time.Second), false)
	waitForRecorder(t, rec, 10)

	tl := rec.Timeline("")
	if len(tl.Runs) != 2 {
		t.Fatalf("runs = %d, want 2: %+v", len(tl.Runs), tl.Runs)
	}
	byID := make(map[string]TurnRun, len(tl.Runs))
	for _, run := range tl.Runs {
		byID[run.RunID] = run
	}
	for _, want := range []struct {
		id  string
		req string
	}{
		{"agent-a#req-1", "req-1"},
		{"agent-a#req-2", "req-2"},
	} {
		run, ok := byID[want.id]
		if !ok {
			t.Fatalf("缺少 run %q: %+v", want.id, byID)
		}
		if len(run.Events) != 5 {
			t.Fatalf("%s events = %d, want 5: %+v", want.id, len(run.Events), run.Events)
		}
		if run.RequestID != want.req || run.Turns != 1 {
			t.Errorf("%s run = %+v", want.id, run)
		}
		if run.Events[0].Kind != "turn.start" || run.Events[4].Kind != "turn.end" {
			t.Errorf("%s 事件顺序不符: %+v", want.id, run.Events)
		}
	}
}

// autoLoopEchoGenerator AutoLoop 测试生成器：确定性 echo 工件与 3 条规格用例。
type autoLoopEchoGenerator struct{}

func (autoLoopEchoGenerator) Generate(_ context.Context, _ lifecycle.Candidate) ([]byte, []lifecycle.SpecCase, error) {
	return []byte("echo-wasm-bytes"), []lifecycle.SpecCase{
		{Name: "case-1", Input: "hello", Expected: "hello"},
		{Name: "case-2", Input: "world", Expected: "world"},
		{Name: "case-3", Input: "闭环", Expected: "闭环"},
	}, nil
}

// autoLoopEchoExecutor 沙箱执行器替身：原样回显，用于彩排通过。
type autoLoopEchoExecutor struct{}

func (autoLoopEchoExecutor) Run(_ context.Context, _ []byte, _, input string) (string, error) {
	return input, nil
}

// TestLifecycleSignatureServiceFromAutoLoop 真实 AutoLoop + TrustChain 注册路径：
// 签名公钥由 AutoLoop 回写 Manager 持久化，适配器据此解析出算法与指纹，
// 不经过 Enroll 直接塞字段的捷径。
func TestLifecycleSignatureServiceFromAutoLoop(t *testing.T) {
	mgr := lifecycle.NewManager()
	if err := mgr.Enroll(lifecycle.Candidate{ID: "c1", Name: "echo", Domain: "io"}); err != nil {
		t.Fatalf("登记候选失败: %v", err)
	}

	priv, err := lifecycle.GenerateKeyPairEd25519()
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	pubKey := base64.StdEncoding.EncodeToString(pub)
	verify := func(payload []byte, sigB64, keyPEM string) error {
		if keyPEM != pubKey {
			return fmt.Errorf("签名钥未钉扎")
		}
		sig, err := base64.StdEncoding.DecodeString(sigB64)
		if err != nil {
			return err
		}
		h := sha256.Sum256(payload)
		if !ed25519.Verify(pub, h[:], sig) {
			return fmt.Errorf("签名不匹配")
		}
		return nil
	}
	tc, err := lifecycle.NewTrustChain([]string{pubKey}, verify)
	if err != nil {
		t.Fatalf("构造信任链失败: %v", err)
	}

	loop := &lifecycle.AutoLoop{
		Manager:      mgr,
		Executor:     autoLoopEchoExecutor{},
		Function:     "tool_execute",
		Generator:    autoLoopEchoGenerator{},
		Signer:       &lifecycle.Ed25519Signer{Priv: priv},
		SignerKeyPEM: pubKey,
		Trust:        tc,
	}
	res, err := loop.RunCandidate(context.Background(), "c1")
	if err != nil {
		t.Fatalf("RunCandidate 失败: %v", err)
	}
	if res.Errored() || !res.Registered {
		t.Fatalf("闭环未完成注册: %+v", res)
	}

	// 真实注册路径必须把公钥持久化到 Manager（Get 不再返回空）。
	cand, ok := mgr.Get("c1")
	if !ok {
		t.Fatal("注册后候选丢失")
	}
	if cand.SignerKeyPEM != pubKey {
		t.Fatalf("Manager 未持久化签名公钥: %q", cand.SignerKeyPEM)
	}

	items, err := NewLifecycleSignatureService(mgr).Signatures(context.Background())
	if err != nil {
		t.Fatalf("Signatures 失败: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1: %+v", len(items), items)
	}
	it := items[0]
	if it.Algorithm != "ed25519" || it.KeyFormat != "base64-raw" {
		t.Errorf("algorithm/format = %q/%q, want ed25519/base64-raw", it.Algorithm, it.KeyFormat)
	}
	if want := keyFingerprint(pub); it.KeyFingerprint != want {
		t.Errorf("公钥指纹 = %q, want %q", it.KeyFingerprint, want)
	}
	if it.ArtifactSHA == "" || it.RegisteredAt == "" || !it.Registered {
		t.Errorf("注册元数据缺失: %+v", it)
	}
}

// publishRequestlessTurn 发布一轮没有工具事件、且 turn 事件无 request_id 的 run。
func publishRequestlessTurn(t *testing.T, bus *events.Bus, source string, turn int, base time.Time) {
	t.Helper()
	for _, seq := range []struct {
		typ    events.EventType
		offset time.Duration
	}{
		{events.EventTurnStart, 0},
		{events.EventTurnEnd, 10 * time.Millisecond},
	} {
		if err := bus.PublishAsync(events.Event{
			Type: seq.typ, Source: source, Timestamp: base.Add(seq.offset),
			Payload: map[string]int{"turn": turn},
		}); err != nil {
			t.Fatalf("发布事件失败: %v", err)
		}
	}
}

// TestEventRecorderSequentialRuns 顺序两轮：上一轮无工具事件（turn 事件无
// request_id）不得并入下一轮 request run，按 turn.start(0) 边界切分。
func TestEventRecorderSequentialRuns(t *testing.T) {
	bus := events.NewBus(64)
	defer bus.Close()
	rec := NewEventRecorder(bus, 128)
	defer rec.Close()

	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	// 第一轮：无工具事件、无 request_id
	publishRequestlessTurn(t, bus, "agent-x", 0, base)
	// 第二轮：turn 事件无 request_id，工具事件带 request_id
	if err := bus.PublishAsync(events.Event{
		Type: events.EventTurnStart, Source: "agent-x", Timestamp: base.Add(20 * time.Millisecond),
		Payload: map[string]int{"turn": 0},
	}); err != nil {
		t.Fatalf("发布事件失败: %v", err)
	}
	if err := bus.PublishAsync(events.Event{
		Type: events.EventLLMCall, Source: "agent-x", Timestamp: base.Add(25 * time.Millisecond),
		Payload: map[string]int{"turn": 0},
	}); err != nil {
		t.Fatalf("发布事件失败: %v", err)
	}
	if err := bus.PublishAsync(events.Event{
		Type: events.EventToolCall, Source: "agent-x", Timestamp: base.Add(30 * time.Millisecond),
		Payload: map[string]any{"tool": "read_file", "turn": 0, "request_id": "req-2"},
	}); err != nil {
		t.Fatalf("发布事件失败: %v", err)
	}
	if err := bus.PublishAsync(events.Event{
		Type: events.EventToolResult, Source: "agent-x", Timestamp: base.Add(40 * time.Millisecond),
		Payload: map[string]any{"tool": "read_file", "request_id": "req-2"},
	}); err != nil {
		t.Fatalf("发布事件失败: %v", err)
	}
	if err := bus.PublishAsync(events.Event{
		Type: events.EventTurnEnd, Source: "agent-x", Timestamp: base.Add(50 * time.Millisecond),
		Payload: map[string]int{"turn": 0},
	}); err != nil {
		t.Fatalf("发布事件失败: %v", err)
	}
	waitForRecorder(t, rec, 7)

	tl := rec.Timeline("")
	if len(tl.Runs) != 2 {
		t.Fatalf("runs = %d, want 2（上一轮与新一轮必须分离）: %+v", len(tl.Runs), tl.Runs)
	}
	byID := make(map[string]TurnRun, len(tl.Runs))
	for _, run := range tl.Runs {
		byID[run.RunID] = run
	}
	first, ok := byID["agent-x"]
	if !ok {
		t.Fatalf("缺少上一轮 run agent-x: %+v", byID)
	}
	if len(first.Events) != 2 || first.Events[0].Kind != "turn.start" || first.Events[1].Kind != "turn.end" {
		t.Errorf("上一轮事件被错配: %+v", first.Events)
	}
	if first.RequestID != "" || first.Turns != 1 {
		t.Errorf("上一轮 run = %+v", first)
	}
	second, ok := byID["agent-x#req-2"]
	if !ok {
		t.Fatalf("缺少新一轮 run agent-x#req-2: %+v", byID)
	}
	if len(second.Events) != 5 {
		t.Fatalf("新一轮 events = %d, want 5: %+v", len(second.Events), second.Events)
	}
	for i, want := range []string{"turn.start", "llm.call", "tool.call", "tool.result", "turn.end"} {
		if second.Events[i].Kind != want {
			t.Errorf("events[%d].Kind = %q, want %q", i, second.Events[i].Kind, want)
		}
	}
	if second.RequestID != "req-2" || second.Turns != 1 {
		t.Errorf("新一轮 run = %+v", second)
	}

	items := rec.Invocations("")
	if len(items) != 1 || items[0].RunID != "agent-x#req-2" || items[0].Status != "ok" {
		t.Errorf("invocations = %+v", items)
	}
}
