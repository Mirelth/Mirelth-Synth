// Stability: Experimental — Runner 将 Agent 编排/推理与会话历史/流式执行生命周期解耦。
package synth

import (
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent"
)

// SessionHistoryStore 管理 Runner 多轮会话消息历史。
type SessionHistoryStore = agent.SessionHistoryStore

// MemorySessionHistoryStore 基于内存的并发安全会话历史存储。
type MemorySessionHistoryStore = agent.MemorySessionHistoryStore

// SQLiteSessionHistoryStore 基于 SQLite 的并发安全会话历史存储。
type SQLiteSessionHistoryStore = agent.SQLiteSessionHistoryStore

// RunnerOption 配置 Runner。
type RunnerOption = agent.RunnerOption

// Runner 将 Agent 推理/图编排与会话状态/事件流托管解耦。
type Runner = agent.Runner

var (
	// NewMemorySessionHistoryStore 创建内存会话历史存储。
	NewMemorySessionHistoryStore = agent.NewMemorySessionHistoryStore
	// NewSQLiteSessionHistoryStore 创建 SQLite 会话历史存储（支持 ":memory:" 与文件路径）。
	NewSQLiteSessionHistoryStore = agent.NewSQLiteSessionHistoryStore
	// NewRunner 创建会话执行器。
	NewRunner = agent.NewRunner
	// WithRunnerHistoryStore 注入自定义会话历史存储。
	WithRunnerHistoryStore = agent.WithRunnerHistoryStore
	// WithRunnerMaxHistory 设置最大历史消息条数。
	WithRunnerMaxHistory = agent.WithRunnerMaxHistory
)
