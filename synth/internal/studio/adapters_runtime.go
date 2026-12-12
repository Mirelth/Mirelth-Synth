// adapters_runtime.go — 只读运行时面板的真实数据源适配器
//
// 四个数据源全部为仓库内既有实现，适配器只做投影与聚合，不产生任何臆造数据：
//   - events.Bus            → EventRecorder（有界环形缓冲，按 run 聚合 turn/工具调用）
//   - lifecycle.Manager     → 已验签（signed_registered）工具的签名状态与公钥指纹
//   - agent/cost.CostTracker→ Token/成本汇总与最近调用记录
//   - persist.CheckpointStore → checkpoint 只读列表与回放快照
package studio

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	agentcost "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/cost"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/events"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/persist"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/tools/lifecycle"
)

// ===== 事件总线记录器 =====

const (
	defaultRecorderCapacity = 512 // 环形缓冲事件数上限
	maxTimelineEventsPerRun = 200 // 单 run 时间线条目上限
	maxRecentCostCalls      = 20  // 成本面板最近调用条数
	defaultArgsLimit        = 256 // 工具参数展示字符上限
	maxStepContentRunes     = 400 // checkpoint 步骤内容字符上限
)

var sensitiveArgKeys = []string{
	"token", "key", "secret", "password", "passwd", "authorization",
	"credential", "api_key", "apikey", "access_key", "private_key",
}

// recordedEvent 归一化后的事件记录。
type recordedEvent struct {
	runID      string
	agent      string
	requestID  string
	turn       int // -1 表示 payload 未携带 turn
	kind       string
	tool       string
	args       string
	argsMasked bool
	failed     bool // payload 明示失败（error/is_error/success=false/status=error）
	at         time.Time
}

// EventRecorder 订阅事件总线并保留有界事件历史，供只读面板聚合。
//
// 订阅消费是异步的（与 events.Bus.PublishAsync 的投递语义一致）；
// 宿主进程无 agent 运行时发布事件时记录为空，面板据此渲染空态。
type EventRecorder struct {
	mu       sync.RWMutex
	entries  []recordedEvent
	received int
	capacity int

	bus       *events.Bus
	subID     string
	closeOnce sync.Once
}

// NewEventRecorder 订阅总线全部事件；bus 为 nil 时返回始终为空的记录器。
func NewEventRecorder(bus *events.Bus, capacity int) *EventRecorder {
	if capacity <= 0 {
		capacity = defaultRecorderCapacity
	}
	r := &EventRecorder{capacity: capacity}
	if bus == nil {
		return r
	}
	ch, id := bus.SubscribeAll()
	r.bus, r.subID = bus, id
	go r.consume(ch)
	return r
}

func (r *EventRecorder) consume(ch <-chan events.Event) {
	for ev := range ch {
		r.record(ev)
	}
}

// Close 取消订阅（幂等）。总线关闭时消费循环自行退出。
func (r *EventRecorder) Close() {
	r.closeOnce.Do(func() {
		if r.bus != nil {
			r.bus.Unsubscribe(r.subID)
		}
	})
}

// Len 当前保留的事件数（容量裁剪后）。
func (r *EventRecorder) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.entries)
}

// Received 累计接收的事件数（不受容量裁剪影响）。
func (r *EventRecorder) Received() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.received
}

func (r *EventRecorder) record(ev events.Event) {
	at := ev.Timestamp
	if at.IsZero() {
		at = time.Now()
	}
	turn, tool, requestID, args, failed := extractPayload(ev.Payload)
	maskedArgs, argsMasked := maskArgs(args, defaultArgsLimit)
	runID := ev.Source
	if requestID != "" {
		runID = ev.Source + "#" + requestID
	}
	entry := recordedEvent{
		runID: runID, agent: ev.Source, requestID: requestID, turn: turn,
		kind: eventKind(ev.Type), tool: tool, args: maskedArgs, argsMasked: argsMasked,
		failed: failed, at: at,
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, entry)
	r.received++
	if len(r.entries) > r.capacity {
		trimmed := make([]recordedEvent, r.capacity)
		copy(trimmed, r.entries[len(r.entries)-r.capacity:])
		r.entries = trimmed
	}
}

// snapshot 事件记录拷贝（写入顺序即接收顺序）。
func (r *EventRecorder) snapshot() []recordedEvent {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]recordedEvent, len(r.entries))
	copy(out, r.entries)
	return out
}

// eventKind 事件类型 → 面板条目类型（未知类型保留原始字符串）。
func eventKind(t events.EventType) string {
	switch t {
	case events.EventTurnStart:
		return "turn.start"
	case events.EventTurnEnd:
		return "turn.end"
	case events.EventLLMCall:
		return "llm.call"
	case events.EventLLMResponse:
		return "llm.response"
	case events.EventToolCall:
		return "tool.call"
	case events.EventToolResult:
		return "tool.result"
	case events.EventAgentStart:
		return "agent.start"
	case events.EventAgentStop:
		return "agent.stop"
	case events.EventAgentError:
		return "agent.error"
	case events.EventAgentPanic:
		return "agent.panic"
	}
	return string(t)
}

// runBoundaries 标记 base 中可作为 run 起点的边界：agent 启动，或 turn 序号
// 从 0 重新开始 / 不回增（上一轮结束、新一轮开始）。真实事件流中 turn.* 不
// 携带 request_id，靠该边界把无 id 事件归属到相邻 run。
func runBoundaries(base []recordedEvent) []bool {
	out := make([]bool, len(base))
	lastTurn := -2
	for i, e := range base {
		switch e.kind {
		case "agent.start":
			out[i] = true
		case "turn.start":
			if e.turn <= lastTurn || e.turn == 0 {
				out[i] = true
			}
			lastTurn = e.turn
		}
	}
	return out
}

// groupByRun 按 run 分组并做 request_id 归并。
//
// 真实 ReAct 事件中 turn.*/llm.* 的 payload 为 map[string]int，发布侧只对
// map[string]string 注入 request_id，导致同一 run 的 turn 事件与工具事件
// 落入不同分组。适配器对每个 request key 独立按「agent.start / turn.start(0)」
// 边界切分无 request_id 事件的时间窗：窗口互不重叠（顺序多轮）时各自归并；
// 请求时间窗或切分窗重叠（并发 run）时保留兜底分组，避免凭空推断归属。
func groupByRun(entries []recordedEvent) ([]string, map[string][]recordedEvent) {
	order := make([]string, 0, 8)
	groups := make(map[string][]recordedEvent, 8)
	for _, e := range entries {
		if _, ok := groups[e.runID]; !ok {
			order = append(order, e.runID)
		}
		groups[e.runID] = append(groups[e.runID], e)
	}

	requestKeys := make(map[string][]string, 4) // agent → request run keys
	for _, key := range order {
		if i := strings.IndexByte(key, '#'); i > 0 {
			agent := key[:i]
			requestKeys[agent] = append(requestKeys[agent], key)
		}
	}

	type runWindow struct {
		key        string
		start, end int
		first      time.Time
		last       time.Time
	}
	merged := make(map[string]bool, 4)
	for agent, keys := range requestKeys {
		base, ok := groups[agent]
		if !ok || len(base) == 0 {
			continue
		}
		// 按 request 首事件时间排序，保证切分与并发判定确定性。
		sort.SliceStable(keys, func(i, j int) bool {
			return earliestEvent(groups[keys[i]]).Before(earliestEvent(groups[keys[j]]))
		})

		windows := make([]runWindow, 0, len(keys))
		bounds := runBoundaries(base)
		for _, key := range keys {
			req := groups[key]
			if len(req) == 0 {
				continue
			}
			first, last := earliestEvent(req), latestEvent(req)
			startIdx := 0
			for i, e := range base {
				if e.at.After(first) {
					break
				}
				if bounds[i] {
					startIdx = i
				}
			}
			endIdx := len(base)
			for i := startIdx; i < len(base); i++ {
				if base[i].at.After(last) && bounds[i] {
					endIdx = i
					break
				}
			}
			if startIdx < endIdx {
				windows = append(windows, runWindow{key: key, start: startIdx, end: endIdx, first: first, last: last})
			}
		}

		// 并发（请求时间窗或切分窗重叠）时不做归属推导，保留兜底 run。
		overlap := false
		for i := 0; i < len(windows) && !overlap; i++ {
			for j := i + 1; j < len(windows); j++ {
				a, b := windows[i], windows[j]
				if a.first.Before(b.last) && b.first.Before(a.last) {
					overlap = true
					break
				}
				if a.start < b.end && b.start < a.end {
					overlap = true
					break
				}
			}
		}
		if overlap {
			continue
		}

		assigned := make([]bool, len(base))
		for _, w := range windows {
			events := append([]recordedEvent{}, groups[w.key]...)
			events = append(events, base[w.start:w.end]...)
			_, suffix, _ := strings.Cut(w.key, "#")
			for i := range events {
				events[i].runID = w.key
				if events[i].requestID == "" {
					events[i].requestID = suffix
				}
			}
			sort.SliceStable(events, func(i, j int) bool { return events[i].at.Before(events[j].at) })
			groups[w.key] = events
			for i := w.start; i < w.end; i++ {
				assigned[i] = true
			}
		}

		rest := make([]recordedEvent, 0, len(base))
		for i, e := range base {
			if !assigned[i] {
				rest = append(rest, e)
			}
		}
		if len(rest) == 0 {
			delete(groups, agent)
			merged[agent] = true
		} else {
			groups[agent] = rest
		}
	}
	if len(merged) == 0 {
		return order, groups
	}
	kept := order[:0]
	for _, key := range order {
		if !merged[key] {
			kept = append(kept, key)
		}
	}
	return kept, groups
}

// earliestEvent / latestEvent 事件时间窗（调用方保证非空）。
func earliestEvent(events []recordedEvent) time.Time {
	t := events[0].at
	for _, e := range events[1:] {
		if e.at.Before(t) {
			t = e.at
		}
	}
	return t
}

func latestEvent(events []recordedEvent) time.Time {
	t := events[0].at
	for _, e := range events[1:] {
		if e.at.After(t) {
			t = e.at
		}
	}
	return t
}

// Timeline 聚合 turn 时间线：按 run 分组，耗时取可对账的时间差。
func (r *EventRecorder) Timeline(runID string) TurnTimeline {
	order, groups := groupByRun(r.snapshot())
	if runID != "" {
		filtered := order[:0]
		for _, key := range order {
			if key == runID {
				filtered = append(filtered, key)
			}
		}
		order = filtered
	}

	runs := make([]TurnRun, 0, len(order))
	updated := make(map[string]time.Time, len(order))
	for _, id := range order {
		evs := groups[id]
		if start := len(evs) - maxTimelineEventsPerRun; start > 0 {
			evs = evs[start:]
		}

		requestID := ""
		for _, e := range evs {
			if e.requestID != "" {
				requestID = e.requestID
				break
			}
		}
		if requestID == "" {
			if _, suffix, ok := strings.Cut(id, "#"); ok {
				requestID = suffix
			}
		}
		run := TurnRun{
			RunID:     id,
			Agent:     evs[0].agent,
			RequestID: requestID,
			StartedAt: evs[0].at.Format(time.RFC3339Nano),
			UpdatedAt: evs[len(evs)-1].at.Format(time.RFC3339Nano),
			Events:    make([]TurnEvent, 0, len(evs)),
		}
		updated[id] = evs[len(evs)-1].at

		startedAt := make(map[int]time.Time, 8)  // turn → turn.start 时间
		pendingCall := make(map[string][]int, 4) // tool → 待配对的时间线条目下标
		eventTimes := make([]time.Time, 0, len(evs))
		maxTurn := -1

		for _, e := range evs {
			te := TurnEvent{Kind: e.kind, Tool: e.tool, Detail: e.args, At: e.at.Format(time.RFC3339Nano)}
			if e.turn >= 0 {
				te.Turn = e.turn + 1 // 事件侧 turn 为 0 基，面板展示 1 基
				if e.turn > maxTurn {
					maxTurn = e.turn
				}
			}
			switch e.kind {
			case "turn.start":
				startedAt[e.turn] = e.at
			case "turn.end":
				if start, ok := startedAt[e.turn]; ok {
					te.DurationMs = e.at.Sub(start).Milliseconds()
				}
			case "tool.call":
				te.Status = "running"
				pendingCall[e.tool] = append(pendingCall[e.tool], len(run.Events))
			case "tool.result", "agent.error":
				// tool.result 成功/失败由 payload 明示；agent.error 携带 tool
				// 表示该工具执行出错（真实 ReAct 循环的失败路径）。
				status := "ok"
				if e.failed || e.kind == "agent.error" {
					status = "error"
				}
				if e.tool == "" {
					break
				}
				te.Status = status
				if queue := pendingCall[e.tool]; len(queue) > 0 {
					idx := queue[0]
					pendingCall[e.tool] = queue[1:]
					te.DurationMs = e.at.Sub(eventTimes[idx]).Milliseconds()
					run.Events[idx].Status = status
					run.Events[idx].DurationMs = te.DurationMs
				}
			}
			run.Events = append(run.Events, te)
			eventTimes = append(eventTimes, e.at)
		}
		if maxTurn >= 0 {
			run.Turns = maxTurn + 1
		}
		runs = append(runs, run)
	}

	sort.SliceStable(runs, func(i, j int) bool {
		return updated[runs[i].RunID].After(updated[runs[j].RunID])
	})
	return TurnTimeline{Source: DataSourceEvents, Runs: runs}
}

// Invocations 聚合工具调用：duration 取 tool.call → 结果事件，
// 未收到结果的调用标 running（不猜测结果）。
func (r *EventRecorder) Invocations(runID string) []ToolInvocation {
	order, groups := groupByRun(r.snapshot())
	if runID != "" {
		key := order[:0]
		for _, id := range order {
			if id == runID {
				key = append(key, id)
			}
		}
		order = key
	}
	type slot struct {
		inv ToolInvocation
		at  time.Time
	}
	slots := make([]*slot, 0, 8)
	pending := make(map[string][]*slot, 4)
	for _, id := range order {
		for _, e := range groups[id] {
			key := e.runID + "|" + e.tool
			switch e.kind {
			case "tool.call":
				s := &slot{
					inv: ToolInvocation{
						RunID: e.runID, Turn: e.turn + 1, Tool: e.tool, Args: e.args,
						ArgsMasked: e.argsMasked, Status: "running",
						At: e.at.Format(time.RFC3339Nano),
					},
					at: e.at,
				}
				slots = append(slots, s)
				pending[key] = append(pending[key], s)
			case "tool.result", "agent.error":
				if e.tool == "" {
					continue
				}
				if queue := pending[key]; len(queue) > 0 {
					s := queue[0]
					pending[key] = queue[1:]
					s.inv.DurationMs = e.at.Sub(s.at).Milliseconds()
					if e.failed || e.kind == "agent.error" {
						s.inv.Status = "error"
					} else {
						s.inv.Status = "ok"
					}
				}
			}
		}
	}
	out := make([]ToolInvocation, 0, len(slots))
	for _, s := range slots {
		out = append(out, s.inv)
	}
	return out
}

// NewEventTimelineService 用事件总线记录器适配 ReAct 时间线面板。
func NewEventTimelineService(rec *EventRecorder) TurnTimelineService {
	return &eventTimelineService{rec: rec}
}

type eventTimelineService struct{ rec *EventRecorder }

func (s *eventTimelineService) Timeline(_ context.Context, runID string) (TurnTimeline, error) {
	if s == nil || s.rec == nil {
		return TurnTimeline{Source: DataSourceEvents, Runs: []TurnRun{}}, nil
	}
	return s.rec.Timeline(runID), nil
}

// NewEventToolTraceService 用事件总线记录器适配工具调用面板。
func NewEventToolTraceService(rec *EventRecorder) ToolTraceService {
	return &eventToolTraceService{rec: rec}
}

type eventToolTraceService struct{ rec *EventRecorder }

func (s *eventToolTraceService) Invocations(_ context.Context, runID string) ([]ToolInvocation, error) {
	if s == nil || s.rec == nil {
		return []ToolInvocation{}, nil
	}
	return s.rec.Invocations(runID), nil
}

// ===== 事件 payload 解析与参数脱敏 =====

// extractPayload 从事件 payload 提取 turn / tool / request_id / args / 失败标记。
// payload 形态不固定（map 或结构体），统一经 JSON 归一化为 map 后读取。
func extractPayload(payload any) (turn int, tool, requestID, args string, failed bool) {
	turn = -1
	if payload == nil {
		return
	}
	m := map[string]any{}
	switch v := payload.(type) {
	case map[string]any:
		m = v
	case map[string]string:
		for k, s := range v {
			m[k] = s
		}
	default:
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		if err := json.Unmarshal(b, &m); err != nil {
			return
		}
	}

	if v, ok := m["turn"]; ok {
		turn = toInt(v, -1)
	}
	tool = firstString(m, "tool", "tool_name")
	requestID = firstString(m, "request_id")
	for _, key := range []string{"args", "arguments", "input", "params"} {
		if v, ok := m[key]; ok {
			args = toStringValue(v)
			break
		}
	}
	if args == "" {
		// 失败事件把错误信息作为详情展示（仍经脱敏/截断）。
		args = firstString(m, "error")
	}
	failed = payloadFailed(m)
	return
}

// payloadFailed 读取 payload 中明示的失败信号；未携带时按成功语义处理
// （真实 ReAct 循环仅在工具成功时发布 tool.result）。
func payloadFailed(m map[string]any) bool {
	if v, ok := m["error"]; ok {
		if s, isStr := v.(string); !isStr || s != "" {
			return true
		}
	}
	for _, key := range []string{"is_error", "isError", "ok"} {
		if b, ok := m[key].(bool); ok {
			if key == "ok" && !b {
				return true
			}
			if key != "ok" && b {
				return true
			}
		}
	}
	if b, ok := m["success"].(bool); ok && !b {
		return true
	}
	if s, ok := m["status"].(string); ok {
		switch strings.ToLower(s) {
		case "error", "failed", "failure":
			return true
		}
	}
	return false
}

func toInt(v any, fallback int) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	case string:
		if i, err := strconv.Atoi(n); err == nil {
			return i
		}
	}
	return fallback
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}

func toStringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// maskArgs 脱敏并截断工具参数：敏感键值替换为 ***，超长内容按 rune 截断。
// 返回 (展示文本, 是否发生脱敏/截断)。
func maskArgs(raw string, limit int) (string, bool) {
	if raw == "" {
		return "", false
	}
	if limit <= 0 {
		limit = defaultArgsLimit
	}
	masked := false
	out := raw
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err == nil {
		if nv, changed := maskValue(v); changed {
			if b, err := json.Marshal(nv); err == nil {
				out = string(b)
				masked = true
			}
		}
	} else if s, changed := maskSensitiveString(raw); changed {
		out, masked = s, true
	}
	if runes := []rune(out); len(runes) > limit {
		out = string(runes[:limit]) + "…"
		masked = true
	}
	return out, masked
}

// maskValue 递归脱敏任意 JSON 节点（对象/数组/根字符串）。
// 敏感键值替换为 ***；字符串节点再按 Bearer/键值/裸密钥模式脱敏。
func maskValue(v any) (any, bool) {
	switch node := v.(type) {
	case map[string]any:
		changed := false
		for k, child := range node {
			if isSensitiveArgKey(k) {
				node[k] = "***"
				changed = true
				continue
			}
			if nv, ok := maskValue(child); ok {
				node[k] = nv
				changed = true
			}
		}
		return node, changed
	case []any:
		changed := false
		for i, child := range node {
			if nv, ok := maskValue(child); ok {
				node[i] = nv
				changed = true
			}
		}
		return node, changed
	case string:
		if s, ok := maskSensitiveString(node); ok {
			return s, true
		}
		return node, false
	}
	return v, false
}

var (
	// 凭据上下文：Authorization / Proxy-Authorization 后接方案与令牌。
	// Basic/Negotiate/NTLM 只在上下文内匹配，避免把普通英文短语误判为凭据。
	authContextPattern = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization\s*[:=]\s*)(?:bearer|basic|negotiate|ntlm)\s+[A-Za-z0-9._~+/=-]+`)
	// Digest 凭据为逗号分隔的参数形态，同样锚定到 Authorization 上下文，
	// 避免把「digest algorithm = sha256 ...」这类普通文本吞掉。
	digestContextPattern = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization\s*[:=]\s*)digest\s+[\w-]+\s*=\s*[^,\n]+(?:\s*,\s*[\w-]+\s*=\s*[^,\n]+)*`)
	// 裸 Bearer：不设长度下限（Bearer abc 也必须整体脱敏）。
	bareBearerPattern = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+`)
	// 裸 Basic：仅当令牌可解析为 base64(user:pass) 时按凭据脱敏，
	// 从而保留「Basic dTpw」覆盖而不误伤「basic authentication is enabled」。
	bareBasicPattern = regexp.MustCompile(`(?i)\bbasic\s+([A-Za-z0-9+/=]+)`)
	// 敏感键值对（token=xxx / api_key: "xxx"）；键名含敏感词即命中。
	secretKVPattern = regexp.MustCompile(`(?i)\b([A-Za-z0-9_.-]*(?:token|key|secret|password|passwd|authorization|credential)[A-Za-z0-9_.-]*)\s*[:=]\s*("[^"]*"|'[^']*'|[^\s,;&]+)`)
	// 常见密钥前缀的裸令牌（sk-… / ghp_… / AKIA… / xox?-…）。
	bareSecretPattern = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{8,}|gh[pousr]_[A-Za-z0-9]{8,}|AKIA[0-9A-Z]{12,}|xox[baprs]-[A-Za-z0-9-]{8,})`)
)

// maskSensitiveString 对纯文本/根字符串按敏感模式脱敏（非 JSON 参数同样覆盖）。
func maskSensitiveString(s string) (string, bool) {
	out := s
	changed := false
	// 先处理认证上下文（保留 Authorization 键名，值与凭据整体替换），
	// 避免 secretKVPattern 只吃掉「Authorization: Basic」而把凭据留在后面。
	if digestContextPattern.MatchString(out) {
		out = digestContextPattern.ReplaceAllString(out, "$1***")
		changed = true
	}
	if authContextPattern.MatchString(out) {
		out = authContextPattern.ReplaceAllString(out, "$1***")
		changed = true
	}
	if bareBearerPattern.MatchString(out) {
		out = bareBearerPattern.ReplaceAllString(out, "***")
		changed = true
	}
	if masked, ok := maskBareBasic(out); ok {
		out, changed = masked, true
	}
	if secretKVPattern.MatchString(out) {
		out = secretKVPattern.ReplaceAllString(out, "$1=***")
		changed = true
	}
	if bareSecretPattern.MatchString(out) {
		out = bareSecretPattern.ReplaceAllString(out, "***")
		changed = true
	}
	return out, changed
}

// maskBareBasic 仅替换可验证为 base64(user:pass) 的裸 Basic 凭据。
func maskBareBasic(s string) (string, bool) {
	changed := false
	out := bareBasicPattern.ReplaceAllStringFunc(s, func(m string) string {
		sub := bareBasicPattern.FindStringSubmatch(m)
		if len(sub) < 2 || !isBasicCredential(sub[1]) {
			return m
		}
		changed = true
		return "***"
	})
	return out, changed
}

// isBasicCredential Basic 令牌必须是 base64 且解码后含 user:pass 冒号。
func isBasicCredential(token string) bool {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		raw, err := enc.DecodeString(token)
		if err == nil && strings.Contains(string(raw), ":") {
			return true
		}
	}
	return false
}

func isSensitiveArgKey(key string) bool {
	lower := strings.ToLower(key)
	for _, s := range sensitiveArgKeys {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// truncateRunes 按 rune 截断长文本。
func truncateRunes(s string, limit int) string {
	runes := []rune(s)
	if limit <= 0 || len(runes) <= limit {
		return s
	}
	return string(runes[:limit]) + "…"
}

// ===== 工具生命周期注册表（WASM 验签状态） =====

type lifecycleSignatureService struct{ mgr *lifecycle.Manager }

// NewLifecycleSignatureService 用生命周期注册表适配验签状态面板：
// 只列出 signed_registered（签名验证通过并注册）的候选。
//
// 注册表保存签名者公钥（SignerKeyPEM 字段；AutoLoop 注册段经
// Manager.SetSignerKey 回写，实际形态由组装根决定：PKIX PEM 或
// base64(raw pubkey)），不保存算法名。面板的算法/格式/指纹
// 由密钥material 解析得出，无法解析时留空（前端显示「—」），不做猜测。
func NewLifecycleSignatureService(mgr *lifecycle.Manager) SignatureService {
	return &lifecycleSignatureService{mgr: mgr}
}

func (s *lifecycleSignatureService) Signatures(_ context.Context) ([]WasmSignatureStatus, error) {
	if s == nil || s.mgr == nil {
		return []WasmSignatureStatus{}, nil
	}
	ids := s.mgr.ListRegistered()
	out := make([]WasmSignatureStatus, 0, len(ids))
	for _, id := range ids {
		c, ok := s.mgr.Get(id)
		if !ok {
			continue
		}
		algorithm, format, fingerprint := signatureMetadata(c.SignerKeyPEM)
		status := WasmSignatureStatus{
			ToolID:         c.ID,
			ToolName:       c.Name,
			Stage:          string(c.Stage),
			Registered:     c.Stage == lifecycle.StageRegistered,
			Algorithm:      algorithm,
			KeyFormat:      format,
			KeyFingerprint: fingerprint,
			ArtifactSHA:    c.ArtifactSHA,
		}
		if !c.RegisteredAt.IsZero() {
			status.RegisteredAt = c.RegisteredAt.UTC().Format(time.RFC3339)
		}
		out = append(out, status)
	}
	return out, nil
}

// signatureMetadata 从注册表保存的签名者公钥解析算法、格式与指纹。
//
// 解析口径（全部来自密钥material，不依赖注册表外信息）：
//   - PKIX PEM：x509 解析出公钥类型（ed25519 / ecdsa-p256 / rsa-2048 等），
//     指纹优先取公钥原始字节（ed25519 为 32 字节 raw，与 wasm.KeyFingerprint
//     同口径），无法取 raw 时退回 DER；
//   - base64(raw pubkey)：仓库内 lifecycle.Ed25519Signer 的约定形态，
//     32 字节（ed25519.PublicKeySize）识别为 ed25519；
//   - 其余无法识别：算法留空，指纹仍按原始字节计算，保证可对账。
func signatureMetadata(signerKey string) (algorithm, format, fingerprint string) {
	key := strings.TrimSpace(signerKey)
	if key == "" {
		return "", "", ""
	}
	if block, _ := pem.Decode([]byte(key)); block != nil {
		if pub, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
			return algorithmOfPublicKey(pub), "pem", keyFingerprint(pubKeyBytes(pub, block.Bytes))
		}
		return "", "pem", keyFingerprint(block.Bytes)
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		raw, err := enc.DecodeString(key)
		if err != nil {
			continue
		}
		switch {
		case len(raw) == ed25519.PublicKeySize:
			// 仓库内 lifecycle.Ed25519Signer 的约定形态：base64(raw ed25519 pubkey)。
			return "ed25519", "base64-raw", keyFingerprint(raw)
		case len(raw) == 33 || len(raw) == 65:
			// 压缩/非压缩 EC 点：曲线未知，算法留空。
			return "", "base64-raw", keyFingerprint(raw)
		}
		return "", "unparsed", keyFingerprint([]byte(key))
	}
	return "", "unparsed", keyFingerprint([]byte(key))
}

// algorithmOfPublicKey 公钥类型 → 算法标识。
func algorithmOfPublicKey(pub any) string {
	switch k := pub.(type) {
	case ed25519.PublicKey:
		return "ed25519"
	case *ecdsa.PublicKey:
		if k.Curve != nil {
			return "ecdsa-" + strings.ReplaceAll(strings.ToLower(k.Curve.Params().Name), "-", "")
		}
		return "ecdsa"
	case *rsa.PublicKey:
		return "rsa-" + strconv.Itoa(k.N.BitLen())
	}
	return ""
}

// pubKeyBytes 优先返回公钥原始编码（与 wasm.KeyFingerprint 的 raw pubkey 口径对齐）；
// 无法编码时退回 DER。
func pubKeyBytes(pub any, fallback []byte) []byte {
	if k, ok := pub.(ed25519.PublicKey); ok {
		return k
	}
	if der, err := x509.MarshalPKIXPublicKey(pub); err == nil {
		return der
	}
	return fallback
}

// keyFingerprint 公钥指纹（SHA-256 前 4 字节 hex，8 个字符），
// 与 synth/wasm KeyFingerprint 同口径（对公钥字节做 SHA-256）。
func keyFingerprint(publicKey []byte) string {
	sum := sha256.Sum256(publicKey)
	return hex.EncodeToString(sum[:4])
}

// ===== 成本追踪器（Token / 成本） =====

// CostTracker 成本追踪器窄接口（*agentcost.CostTracker 自动满足）。
type CostTracker interface {
	Summary() *agentcost.CostSummary
	Records() []agentcost.CostRecord
}

type costService struct{ tracker CostTracker }

// NewCostService 用 agent 成本追踪器适配 Token/成本面板。
func NewCostService(tracker CostTracker) TokenCostService {
	return &costService{tracker: tracker}
}

func (s *costService) Report(_ context.Context) (*TokenCostReport, error) {
	report := &TokenCostReport{Source: DataSourceCostTracker, Models: []TokenCostEntry{}, Recent: []TokenCostCall{}}
	if s == nil || s.tracker == nil {
		return report, nil
	}
	if sum := s.tracker.Summary(); sum != nil {
		report.TotalCostUSD = sum.TotalCostUSD
		report.TotalTokens = sum.TotalTokens
		report.PromptTokens = sum.TotalPromptTokens
		report.CompletionTokens = sum.TotalCompTokens
		report.Calls = sum.CallCount
		for model, mc := range sum.ByModel {
			if mc == nil {
				continue
			}
			report.Models = append(report.Models, TokenCostEntry{
				Model: model, Calls: mc.Calls, Tokens: mc.Tokens, CostUSD: mc.CostUSD,
			})
		}
		sort.Slice(report.Models, func(i, j int) bool { return report.Models[i].Model < report.Models[j].Model })
	}

	records := s.tracker.Records()
	for i := len(records) - 1; i >= 0 && len(report.Recent) < maxRecentCostCalls; i-- {
		r := records[i]
		report.Recent = append(report.Recent, TokenCostCall{
			Model: r.Model, Agent: r.AgentName, SessionID: r.SessionID,
			PromptTokens: r.PromptTokens, CompletionTokens: r.CompletionTokens,
			TotalTokens: r.TotalTokens, CostUSD: r.CostUSD,
			At: r.Timestamp.UTC().Format(time.RFC3339),
		})
	}
	return report, nil
}

// ===== Checkpoint 只读回放 =====

type checkpointService struct{ store persist.CheckpointStore }

// NewCheckpointService 用 checkpoint store 适配只读回放面板。
func NewCheckpointService(store persist.CheckpointStore) CheckpointService {
	return &checkpointService{store: store}
}

func (s *checkpointService) List(ctx context.Context, sessionID string) ([]CheckpointSummary, error) {
	if s == nil || s.store == nil {
		return []CheckpointSummary{}, nil
	}
	// CheckpointStore.List 以 session 为查询维度，空 session 语义不明确
	//（可能退化为全表扫描），因此空值直接返回空态。
	if strings.TrimSpace(sessionID) == "" {
		return []CheckpointSummary{}, nil
	}
	states, err := s.store.List(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]CheckpointSummary, 0, len(states))
	for _, state := range states {
		if state == nil {
			continue
		}
		out = append(out, CheckpointSummary{
			AgentID:    state.AgentID,
			SessionID:  state.SessionID,
			Status:     state.Status,
			TurnCount:  state.TurnCount,
			TotalTools: state.Metrics.TotalTools,
			SavedAt:    formatTimeOrEmpty(state.SavedAt),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SavedAt > out[j].SavedAt })
	return out, nil
}

func (s *checkpointService) Get(ctx context.Context, agentID string) (*CheckpointDetail, error) {
	if s == nil || s.store == nil {
		return nil, nil
	}
	state, err := s.store.Load(ctx, agentID)
	if err != nil {
		if errors.Is(err, persist.ErrCheckpointNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if state == nil {
		return nil, nil
	}

	steps := make([]CheckpointStep, 0, len(state.Messages))
	for _, msg := range state.Messages {
		if strings.TrimSpace(msg.Content) != "" || len(msg.ToolCalls) == 0 {
			steps = append(steps, CheckpointStep{
				Role:    msg.Role,
				Content: truncateRunes(msg.Content, maxStepContentRunes),
			})
		}
		for _, tc := range msg.ToolCalls {
			args, argsMasked := maskArgs(tc.Args, defaultArgsLimit)
			steps = append(steps, CheckpointStep{
				Role: "tool_call", Tool: tc.Name, Args: args, ArgsMasked: argsMasked,
			})
		}
	}

	detail := &CheckpointDetail{
		Source:      DataSourceCheckpointStore,
		AgentID:     state.AgentID,
		SessionID:   state.SessionID,
		Status:      state.Status,
		TurnCount:   state.TurnCount,
		SavedAt:     formatTimeOrEmpty(state.SavedAt),
		Duration:    state.Metrics.Duration,
		LLMLatency:  state.Metrics.LLMLatency,
		ToolLatency: state.Metrics.ToolLatency,
		Steps:       steps,
	}
	if state.Plan != nil && len(state.Plan.Completed) > 0 {
		detail.PlanCompleted = append([]string(nil), state.Plan.Completed...)
	}
	return detail, nil
}

func formatTimeOrEmpty(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
