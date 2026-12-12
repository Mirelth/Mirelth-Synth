// Package live 为常驻运行时（长活）兼容入口。
//
// v8.0 Batch 6 收敛：常驻运行时实现（自唤醒 / 闲时自调度 / 崩溃自愈 / soak
// 压缩口径）统一归属 internal/agent/realtime/live——实时流式会话与常驻生命
// 两种运行时形态同属 realtime 运行时族，实现只保留一份。本包仅保留类型别名
// 与构造器转发，不再承载任何逻辑。
//
// Deprecated: 请改用 internal/agent/realtime/live。
// Removed in v9.0.
package live

import (
	"time"

	livelong "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/realtime/live"
)

// 唤醒来源常量（转发）。
const (
	WakeTimer    = livelong.WakeTimer
	WakeFile     = livelong.WakeFile
	WakeWebhook  = livelong.WakeWebhook
	WakeManual   = livelong.WakeManual
	WakeIdleTick = livelong.WakeIdleTick
)

// soak 判据常量（转发）：崩溃注入下限、自愈点估计下限、Wilson 95% 下界与 z 值。
const (
	SoakMinInjections = livelong.SoakMinInjections
	SoakMinHealRate   = livelong.SoakMinHealRate
	SoakMinWilsonLB   = livelong.SoakMinWilsonLB
	WilsonZ95         = livelong.WilsonZ95
)

type (
	// WakeSource 自唤醒来源。
	WakeSource = livelong.WakeSource
	// WakeEvent 一次唤醒。
	WakeEvent = livelong.WakeEvent
	// TaskSpec 常驻实例承接的任务规格。
	TaskSpec = livelong.TaskSpec
	// TaskOutcome 任务结果。
	TaskOutcome = livelong.TaskOutcome
	// Budget 资源预算。
	Budget = livelong.Budget
	// Runner 常驻实例的执行面。
	Runner = livelong.Runner
	// RunnerFunc 函数适配器。
	RunnerFunc = livelong.RunnerFunc
	// IdleJob 闲时自调度作业。
	IdleJob = livelong.IdleJob
	// RuntimeStats 运行时可观测快照。
	RuntimeStats = livelong.RuntimeStats
	// Runtime 常驻运行时。
	Runtime = livelong.Runtime
	// WakeChannel 唤醒事件出口。
	WakeChannel = livelong.WakeChannel
	// Clock 时钟抽象。
	Clock = livelong.Clock
	// RealClock 真实时钟。
	RealClock = livelong.RealClock
	// Waker 多唤醒源聚合器。
	Waker = livelong.Waker
	// ChaosRunner 崩溃注入包装。
	ChaosRunner = livelong.ChaosRunner
	// SoakSample 资源遥测采样。
	SoakSample = livelong.SoakSample
	// SoakConfig soak 配置。
	SoakConfig = livelong.SoakConfig
	// TimeSegment 时间分段累计。
	TimeSegment = livelong.TimeSegment
	// SoakState soak 持久化状态。
	SoakState = livelong.SoakState
	// SoakVerdict soak 判据结论。
	SoakVerdict = livelong.SoakVerdict
	// SoakReport soak 报告。
	SoakReport = livelong.SoakReport
	// Soak 压缩口径 soak harness。
	Soak = livelong.Soak
)

// NewRuntime 构造常驻运行时。
func NewRuntime(runner Runner, waker *Waker, clock Clock, budget *Budget) *Runtime {
	return livelong.NewRuntime(runner, waker, clock, budget)
}

// NewWaker 构造聚合唤醒器。
func NewWaker(clock Clock, interval time.Duration) *Waker {
	return livelong.NewWaker(clock, interval)
}

// NewChaosRunner 包装 Runner，按臂注入崩溃。
func NewChaosRunner(inner Runner) *ChaosRunner { return livelong.NewChaosRunner(inner) }

// NewSoak 构造 soak harness。
func NewSoak(rt *Runtime, chaos *ChaosRunner, clock Clock, cfg SoakConfig) *Soak {
	return livelong.NewSoak(rt, chaos, clock, cfg)
}

// WriteSoakReport 写出 soak 报告。
func WriteSoakReport(path string, rep SoakReport) error {
	return livelong.WriteSoakReport(path, rep)
}

// WilsonLowerBound Wilson 单侧下界。
func WilsonLowerBound(k, n int64, z float64) float64 { return livelong.WilsonLowerBound(k, n, z) }
