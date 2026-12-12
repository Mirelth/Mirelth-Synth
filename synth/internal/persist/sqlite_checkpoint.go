package persist

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

var checkpointMemorySeq atomic.Uint64

func uniqueCheckpointMemoryDSN() string {
	return fmt.Sprintf("file:synth_checkpoint_%d?mode=memory&cache=shared", checkpointMemorySeq.Add(1))
}

var (
	ErrCheckpointNotFound    = errors.New("checkpoint not found")
	ErrCheckpointStoreClosed = errors.New("persist: checkpoint store is closed")
)

type SQLiteCheckpointStore struct {
	mu     sync.RWMutex
	db     *sql.DB
	closed atomic.Bool
}

func NewSQLiteCheckpointStore(dsn string) (*SQLiteCheckpointStore, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open checkpoint db: %w", err)
	}

	store := &SQLiteCheckpointStore{db: db}
	if err := store.initSchema(); err != nil {
		db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}

	return store, nil
}

func InMemoryCheckpointStore() (*SQLiteCheckpointStore, error) {
	return NewSQLiteCheckpointStore(uniqueCheckpointMemoryDSN())
}

func (s *SQLiteCheckpointStore) initSchema() error {
	schema := `
	CREATE TABLE IF NOT EXISTS checkpoints (
		agent_id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		status TEXT NOT NULL,
		messages TEXT NOT NULL,
		turn_count INTEGER NOT NULL,
		metrics TEXT NOT NULL,
		plan TEXT NOT NULL DEFAULT '',
		world_state TEXT NOT NULL DEFAULT '',
		graph_state TEXT NOT NULL DEFAULT '',
		saved_at TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_checkpoints_session ON checkpoints(session_id);
	`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	// 旧库迁移：为历史 checkpoints 表补充 plan/world_state 列（已存在时忽略
	// 错误，保持幂等）。world_state 为 v6.1 state-checkpoint 协议（提案 E7–E10）
	// 新增；旧库该列为空串，WorldState 保持 nil——恢复语义向后兼容。
	_, _ = s.db.Exec("ALTER TABLE checkpoints ADD COLUMN plan TEXT NOT NULL DEFAULT ''")
	_, _ = s.db.Exec("ALTER TABLE checkpoints ADD COLUMN world_state TEXT NOT NULL DEFAULT ''")
	// v8.x 新增 graph_state（StateGraph 持久化 HITL / Time-Travel）；旧库该列为空串，
	// GraphState 保持 nil——普通 Agent 检查点语义不变。
	_, _ = s.db.Exec("ALTER TABLE checkpoints ADD COLUMN graph_state TEXT NOT NULL DEFAULT ''")
	return nil
}

func (s *SQLiteCheckpointStore) Save(ctx context.Context, state *AgentState) error {
	if s.closed.Load() {
		return ErrCheckpointStoreClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	messagesJSON, err := json.Marshal(state.Messages)
	if err != nil {
		return fmt.Errorf("marshal messages: %w", err)
	}

	metricsJSON, err := json.Marshal(state.Metrics)
	if err != nil {
		return fmt.Errorf("marshal metrics: %w", err)
	}

	planJSON := "null"
	if state.Plan != nil {
		b, err := json.Marshal(state.Plan)
		if err != nil {
			return fmt.Errorf("marshal plan: %w", err)
		}
		planJSON = string(b)
	}

	worldStateJSON := ""
	if len(state.WorldState) > 0 {
		worldStateJSON = string(state.WorldState)
	}

	graphStateJSON := ""
	if len(state.GraphState) > 0 {
		graphStateJSON = string(state.GraphState)
	}

	query := `
	INSERT OR REPLACE INTO checkpoints (agent_id, session_id, status, messages, turn_count, metrics, plan, world_state, graph_state, saved_at)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	_, err = s.db.ExecContext(ctx, query,
		state.AgentID,
		state.SessionID,
		state.Status,
		string(messagesJSON),
		state.TurnCount,
		string(metricsJSON),
		string(planJSON),
		worldStateJSON,
		graphStateJSON,
		state.SavedAt.Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("save checkpoint: %w", err)
	}

	return nil
}

func (s *SQLiteCheckpointStore) Load(ctx context.Context, agentID string) (*AgentState, error) {
	if s.closed.Load() {
		return nil, ErrCheckpointStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT agent_id, session_id, status, messages, turn_count, metrics, plan, world_state, graph_state, saved_at FROM checkpoints WHERE agent_id = ?`
	row := s.db.QueryRowContext(ctx, query, agentID)

	var state AgentState
	var messagesJSON, metricsJSON, planJSON, worldStateJSON, graphStateJSON, savedAt string

	err := row.Scan(&state.AgentID, &state.SessionID, &state.Status, &messagesJSON, &state.TurnCount, &metricsJSON, &planJSON, &worldStateJSON, &graphStateJSON, &savedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("%w: %s", ErrCheckpointNotFound, agentID)
		}
		return nil, fmt.Errorf("load checkpoint: %w", err)
	}

	if err := json.Unmarshal([]byte(messagesJSON), &state.Messages); err != nil {
		return nil, fmt.Errorf("unmarshal messages: %w", err)
	}
	if err := json.Unmarshal([]byte(metricsJSON), &state.Metrics); err != nil {
		return nil, fmt.Errorf("unmarshal metrics: %w", err)
	}
	// 旧 checkpoint 的 plan 列为空串，保持 Plan=nil（向后兼容）
	if planJSON != "" && planJSON != "null" {
		if err := json.Unmarshal([]byte(planJSON), &state.Plan); err != nil {
			return nil, fmt.Errorf("unmarshal plan: %w", err)
		}
	}
	// world_state 列为空串（旧库/无世界模型）时保持 WorldState=nil（向后兼容）
	if worldStateJSON != "" {
		state.WorldState = json.RawMessage(worldStateJSON)
	}
	// graph_state 为空串（旧库/普通 Agent 检查点）时保持 GraphState=nil。
	if graphStateJSON != "" {
		state.GraphState = json.RawMessage(graphStateJSON)
	}

	if t, err := timeParse(savedAt); err != nil {
		slog.Warn("解析保存时间失败", "error", err, "saved_at", savedAt)
	} else {
		state.SavedAt = t
	}
	return &state, nil
}

func (s *SQLiteCheckpointStore) List(ctx context.Context, sessionID string) ([]*AgentState, error) {
	if s.closed.Load() {
		return nil, ErrCheckpointStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT agent_id, session_id, status, messages, turn_count, metrics, plan, world_state, graph_state, saved_at FROM checkpoints WHERE session_id = ? ORDER BY saved_at DESC`
	rows, err := s.db.QueryContext(ctx, query, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list checkpoints: %w", err)
	}
	defer rows.Close()

	var results []*AgentState
	for rows.Next() {
		var state AgentState
		var messagesJSON, metricsJSON, planJSON, worldStateJSON, graphStateJSON, savedAt string

		if err := rows.Scan(&state.AgentID, &state.SessionID, &state.Status, &messagesJSON, &state.TurnCount, &metricsJSON, &planJSON, &worldStateJSON, &graphStateJSON, &savedAt); err != nil {
			return nil, fmt.Errorf("scan checkpoint: %w", err)
		}

		if err := json.Unmarshal([]byte(messagesJSON), &state.Messages); err != nil {
			return nil, fmt.Errorf("unmarshal messages: %w", err)
		}
		if err := json.Unmarshal([]byte(metricsJSON), &state.Metrics); err != nil {
			return nil, fmt.Errorf("unmarshal metrics: %w", err)
		}
		if planJSON != "" && planJSON != "null" {
			if err := json.Unmarshal([]byte(planJSON), &state.Plan); err != nil {
				return nil, fmt.Errorf("unmarshal plan: %w", err)
			}
		}
		if worldStateJSON != "" {
			state.WorldState = json.RawMessage(worldStateJSON)
		}
		if graphStateJSON != "" {
			state.GraphState = json.RawMessage(graphStateJSON)
		}
		if t, err := timeParse(savedAt); err != nil {
			slog.Warn("解析保存时间失败", "error", err, "saved_at", savedAt)
		} else {
			state.SavedAt = t
		}

		results = append(results, &state)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate checkpoints: %w", err)
	}
	return results, nil
}

func (s *SQLiteCheckpointStore) Delete(ctx context.Context, agentID string) error {
	if s.closed.Load() {
		return ErrCheckpointStoreClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.ExecContext(ctx, "DELETE FROM checkpoints WHERE agent_id = ?", agentID)
	if err != nil {
		return fmt.Errorf("delete checkpoint: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("%w: %s", ErrCheckpointNotFound, agentID)
	}

	return nil
}

func (s *SQLiteCheckpointStore) Close() error {
	if s.closed.Swap(true) {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func timeParse(s string) (time.Time, error) {
	return time.Parse(time.RFC3339, s)
}
