package competitors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"sync"
	"time"
)

// ErrNotApproved 表示竞品臂尚未获得维护者批准，不能真实接入。
//
// 竞品框架不在 AGENTS.md §2.1 依赖白名单内，接入须走 §2.2 审批流程；
// 在此之前任何 Run 调用都以该错误失败，避免「为了跑分偷偷引入依赖」。
var ErrNotApproved = errors.New("competitor arm not approved")

// SchemaVersion 是结果 JSON 的结构版本，字段或口径发生不兼容变化时递增。
const SchemaVersion = 1

// Scenario 是框架无关的基准场景定义。
type Scenario struct {
	ConcurrentSessions int    `json:"concurrent_sessions"`
	TurnsPerSession    int    `json:"turns_per_session"`
	Prompt             string `json:"prompt"`
}

// ReferenceScenario 返回落盘参考结果使用的固定场景。
func ReferenceScenario() Scenario {
	return Scenario{
		ConcurrentSessions: 100,
		TurnsPerSession:    4,
		Prompt:             "benchmark-session",
	}
}

// Validate 校验场景参数是否可用于一组可对账的运行。
func (s Scenario) Validate() error {
	if s.ConcurrentSessions <= 0 {
		return fmt.Errorf("scenario: concurrent_sessions 必须为正，实际 %d", s.ConcurrentSessions)
	}
	if s.TurnsPerSession <= 0 {
		return fmt.Errorf("scenario: turns_per_session 必须为正，实际 %d", s.TurnsPerSession)
	}
	if s.Prompt == "" {
		return fmt.Errorf("scenario: prompt 不能为空")
	}
	return nil
}

// Metrics 是统一度量集合。字段顺序即 JSON 输出顺序。
type Metrics struct {
	ColdStartUS            int64   `json:"cold_start_us"`
	ColdStartScope         string  `json:"cold_start_scope"`
	PeakRSSBytes           int64   `json:"peak_rss_bytes"`
	RSSSource              string  `json:"rss_source"`
	ReActOverheadUSPerTurn int64   `json:"react_overhead_us_per_turn"`
	WASMInstantiateUS      int64   `json:"wasm_instantiate_us"`
	WASMInstantiateSamples int     `json:"wasm_instantiate_samples"`
	BinaryBytes            int64   `json:"binary_bytes"`
	WallTimeUS             int64   `json:"wall_time_us"`
	Sessions               int     `json:"sessions"`
	Turns                  int     `json:"turns_executed"`
	SessionsPerSecond      float64 `json:"sessions_per_second"`
}

// Result 是一个框架在给定场景下的完整结果。字段顺序即 JSON 输出顺序，
// 不含时间戳 / 主机名 / 随机 ID，保证同口径运行可 diff。
type Result struct {
	SchemaVersion int      `json:"schema_version"`
	Framework     string   `json:"framework"`
	Scenario      Scenario `json:"scenario"`
	Metrics       Metrics  `json:"metrics"`
	Notes         []string `json:"notes"`
}

// Framework 是横向对比中的一条「臂」。Synth 臂真实实现；竞品臂在批准前
// 由 UnavailableArm 占位，Run 返回 ErrNotApproved。
type Framework interface {
	Name() string
	Run(ctx context.Context, scenario Scenario) (Result, error)
}

// Run 在给定场景下运行一条臂，并校验结果结构自洽。
func Run(ctx context.Context, f Framework, scenario Scenario) (Result, error) {
	if f == nil {
		return Result{}, errors.New("competitors: framework 为 nil")
	}
	result, err := f.Run(ctx, scenario)
	if err != nil {
		return Result{}, err
	}
	if err := result.Validate(); err != nil {
		return Result{}, err
	}
	return result, nil
}

// Validate 校验结果的结构与场景自洽，不校验机器相关的数值大小。
func (r Result) Validate() error {
	if r.SchemaVersion != SchemaVersion {
		return fmt.Errorf("result: schema_version=%d，期望 %d", r.SchemaVersion, SchemaVersion)
	}
	if r.Framework == "" {
		return errors.New("result: framework 不能为空")
	}
	if err := r.Scenario.Validate(); err != nil {
		return err
	}
	wantSessions := r.Scenario.ConcurrentSessions
	if r.Metrics.Sessions != wantSessions {
		return fmt.Errorf("result: sessions=%d，期望 %d", r.Metrics.Sessions, wantSessions)
	}
	wantTurns := wantSessions * r.Scenario.TurnsPerSession
	if r.Metrics.Turns != wantTurns {
		return fmt.Errorf("result: turns_executed=%d，期望 %d", r.Metrics.Turns, wantTurns)
	}
	if r.Metrics.ColdStartUS < 0 || r.Metrics.WallTimeUS <= 0 {
		return errors.New("result: 冷启动/墙钟耗时必须非负且墙钟为正")
	}
	if r.Metrics.BinaryBytes <= 0 {
		return errors.New("result: binary_bytes 必须为正")
	}
	if r.Metrics.RSSSource == "" {
		return errors.New("result: rss_source 不能为空")
	}
	return nil
}

// MarshalResult 以固定字段顺序、两空格缩进序列化结果，并追加换行。
func MarshalResult(r Result) ([]byte, error) {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal result: %w", err)
	}
	return append(b, '\n'), nil
}

// WriteResult 将结果写入 path（供显式生成参考结果时使用）。
func WriteResult(path string, r Result) error {
	b, err := MarshalResult(r)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("write result %s: %w", path, err)
	}
	return nil
}

// ReadResult 读取并校验结果 JSON。
func ReadResult(path string) (Result, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Result{}, fmt.Errorf("read result %s: %w", path, err)
	}
	var r Result
	if err := json.Unmarshal(b, &r); err != nil {
		return Result{}, fmt.Errorf("decode result %s: %w", path, err)
	}
	if err := r.Validate(); err != nil {
		return Result{}, err
	}
	return r, nil
}

// Registry 持有可运行的臂集合。
type Registry struct {
	mu   sync.RWMutex
	arms map[string]Framework
}

// NewRegistry 创建空注册表。
func NewRegistry() *Registry {
	return &Registry{arms: make(map[string]Framework)}
}

// Register 注册一条臂；同名覆盖，空名拒绝。
func (r *Registry) Register(f Framework) error {
	if f == nil {
		return errors.New("competitors: 不能注册 nil framework")
	}
	name := f.Name()
	if name == "" {
		return errors.New("competitors: framework 名称不能为空")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.arms[name] = f
	return nil
}

// Lookup 按名称查找臂。
func (r *Registry) Lookup(name string) (Framework, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	f, ok := r.arms[name]
	return f, ok
}

// Names 返回按字典序排序的臂名称，保证确定性。
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.arms))
	for name := range r.arms {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Builtin 返回内置注册表：Synth 臂可运行，Eino / ADK-Go / Genkit 为占位臂。
func Builtin() *Registry {
	reg := NewRegistry()
	_ = reg.Register(NewSynthFramework())
	for _, spec := range AdapterSpecs() {
		_ = reg.Register(NewUnavailableArm(spec))
	}
	return reg
}

// roundTo2 将派生比率固定到两位小数，避免浮点尾数污染 diff。
func roundTo2(v float64) float64 {
	if v == 0 {
		return 0
	}
	return math.Round(v*100) / 100
}

// SessionsPerSecond 由墙钟与会话数派生，0 会话时返回 0。
func SessionsPerSecond(wall time.Duration, sessions int) float64 {
	if sessions <= 0 || wall <= 0 {
		return 0
	}
	return roundTo2(float64(sessions) / wall.Seconds())
}

func sessionsPerSecond(wall time.Duration, sessions int) float64 {
	return SessionsPerSecond(wall, sessions)
}
