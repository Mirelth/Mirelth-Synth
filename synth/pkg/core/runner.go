package core

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent"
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
	NewMemorySessionHistoryStore = agent.NewMemorySessionHistoryStore
	NewSQLiteSessionHistoryStore = agent.NewSQLiteSessionHistoryStore
	NewRunner                    = agent.NewRunner
	WithRunnerHistoryStore       = agent.WithRunnerHistoryStore
	WithRunnerMaxHistory         = agent.WithRunnerMaxHistory
)
