// Stability: Experimental — v3.0.0 新增前沿能力，API 可能随使用场景演进而调整。
// v8.0：经 v7.2 A/B 实证反向显著（-47.8pp, p=0.001）的 EnhancedPlanner 族已从公共面移除，
// 保留核心 Planner / LLMPlanner / ManagedPlan 与规划护栏原语。
package synth

import (
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/planning"
)

// Planner 定义任务规划和分解接口
type Planner = planning.Planner

// SubTask 表示一个子任务
type SubTask = planning.SubTask

// Plan 表示执行计划
type Plan = planning.Plan

// TaskStatus 任务状态
type TaskStatus = planning.TaskStatus

// LLMPlanner 使用 LLM 进行任务规划
type LLMPlanner = planning.LLMPlanner

const (
	// TaskPending 任务等待中
	TaskPending = planning.TaskPending
	// TaskRunning 任务运行中
	TaskRunning = planning.TaskRunning
	// TaskCompleted 任务已完成
	TaskCompleted = planning.TaskCompleted
	// TaskFailed 任务失败
	TaskFailed = planning.TaskFailed
)

var (
	// NewLLMPlanner 创建 LLMPlanner 实例
	NewLLMPlanner = planning.NewLLMPlanner
	// NewManagedPlan 创建受管计划（状态机驱动：pending→active→blocked→completed/failed）
	NewManagedPlan = planning.NewManagedPlan
)

// ManagedPlan 受管计划（状态机 + 转换审计）
type ManagedPlan = planning.ManagedPlan

// PlanState 计划状态
type PlanState = planning.PlanState

const (
	// PlanStatePending 计划待启动
	PlanStatePending = planning.PlanStatePending
	// PlanStateActive 计划执行中
	PlanStateActive = planning.PlanStateActive
	// PlanStateBlocked 计划阻塞（可恢复）
	PlanStateBlocked = planning.PlanStateBlocked
	// PlanStateCompleted 计划完成
	PlanStateCompleted = planning.PlanStateCompleted
	// PlanStateFailed 计划失败
	PlanStateFailed = planning.PlanStateFailed
)

// ===== v7.6 规划护栏（D6：turns 预算 + 递归深度守门）=====

// PlannerGuard 规划护栏（线程安全）：turns 预算 + 递归深度双重守门。
// 超限即熔断——停止规划、退回直接执行。
type PlannerGuard = planning.PlannerGuard

// PlannerBudget 规划护栏阈值配置（默认值即护栏值：20% / 2 层）。
type PlannerBudget = planning.PlannerBudget

// ErrPlanBudgetExceeded 规划 turns 预算耗尽的哨兵错误（errors.Is 可识别）。
// 调用方收到它时应停止规划并退回直接执行。
var ErrPlanBudgetExceeded = planning.ErrPlanBudgetExceeded

// ErrPlanDepthExceeded 递归分解深度超限的哨兵错误（errors.Is 可识别）。
// 调用方收到它时应把该子任务当作原子任务直接执行。
var ErrPlanDepthExceeded = planning.ErrPlanDepthExceeded

var (
	// WithPlannerTurnRatio 设置规划 turns 占比上限（如 0.1 = 10%）。
	WithPlannerTurnRatio = planning.WithPlannerTurnRatio
	// WithMaxPlanDepth 设置递归分解最大层数（如 1 = 只允许一层分解）。
	WithMaxPlanDepth = planning.WithMaxDecomposeDepth
	// DefaultPlannerBudget 返回护栏默认值（20% / 2 层）。
	DefaultPlannerBudget = planning.DefaultPlannerBudget
)
