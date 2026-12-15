package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

var errSQLiteSessionStoreClosed = errors.New("runner: sqlite session history store is closed")

// SQLiteSessionHistoryStore 基于 SQLite 的并发安全会话历史存储，
// 支持 ":memory:" 内存模式与本地文件路径持久化。
type SQLiteSessionHistoryStore struct {
	mu     sync.RWMutex
	db     *sql.DB
	closed atomic.Bool
}

// NewSQLiteSessionHistoryStore 创建 SQLite 会话历史存储。
// dsn 支持 ":memory:"（空串默认等价于 ":memory:"）或本地 SQLite 文件路径。
func NewSQLiteSessionHistoryStore(dsn string) (*SQLiteSessionHistoryStore, error) {
	isMemory := false
	if dsn == "" || dsn == ":memory:" {
		dsn = ":memory:"
		isMemory = true
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("runner: open sqlite session history store: %w", err)
	}

	// 内存数据库使用单连接，避免连接池重建导致表结构丢失；
	// 文件数据库同样限制单写连接并启用 WAL / busy_timeout 以避免 SQLITE_BUSY。
	db.SetMaxOpenConns(1)
	if !isMemory {
		_, _ = db.Exec("PRAGMA journal_mode=WAL;")
		_, _ = db.Exec("PRAGMA busy_timeout=5000;")
	}

	store := &SQLiteSessionHistoryStore{db: db}
	if err := store.initSchema(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("runner: init sqlite session history schema: %w", err)
	}
	return store, nil
}

func (s *SQLiteSessionHistoryStore) initSchema() error {
	const schema = `
CREATE TABLE IF NOT EXISTS session_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	payload TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_session_history_sid_id ON session_history(session_id, id);
`
	_, err := s.db.Exec(schema)
	return err
}

// Load 读取指定 sessionID 的历史消息列表（按写入顺序）。
func (s *SQLiteSessionHistoryStore) Load(ctx context.Context, sessionID string) ([]Message, error) {
	if s.closed.Load() {
		return nil, errSQLiteSessionStoreClosed
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed.Load() {
		return nil, errSQLiteSessionStoreClosed
	}

	rows, err := s.db.QueryContext(
		ctx,
		"SELECT payload FROM session_history WHERE session_id = ? ORDER BY id ASC",
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("runner: load sqlite session history: %w", err)
	}
	defer rows.Close()

	var msgs []Message
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, fmt.Errorf("runner: scan sqlite session history: %w", err)
		}
		var msg Message
		if err := json.Unmarshal([]byte(payload), &msg); err != nil {
			return nil, fmt.Errorf("runner: unmarshal sqlite session history: %w", err)
		}
		msgs = append(msgs, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("runner: iterate sqlite session history: %w", err)
	}
	return msgs, nil
}

// Append 追加消息到指定 sessionID。
func (s *SQLiteSessionHistoryStore) Append(ctx context.Context, sessionID string, msgs ...Message) error {
	if len(msgs) == 0 {
		return nil
	}
	if s.closed.Load() {
		return errSQLiteSessionStoreClosed
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return errSQLiteSessionStoreClosed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("runner: begin sqlite session history tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	stmt, err := tx.PrepareContext(ctx, "INSERT INTO session_history (session_id, payload, created_at) VALUES (?, ?, ?)")
	if err != nil {
		return fmt.Errorf("runner: prepare sqlite session history insert: %w", err)
	}
	defer stmt.Close()

	now := time.Now().UnixNano()
	for _, msg := range msgs {
		data, err := json.Marshal(msg)
		if err != nil {
			return fmt.Errorf("runner: marshal sqlite session history: %w", err)
		}
		if _, err := stmt.ExecContext(ctx, sessionID, string(data), now); err != nil {
			return fmt.Errorf("runner: insert sqlite session history: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("runner: commit sqlite session history tx: %w", err)
	}
	return nil
}

// Clear 清空指定 sessionID 的历史记录。
func (s *SQLiteSessionHistoryStore) Clear(ctx context.Context, sessionID string) error {
	if s.closed.Load() {
		return errSQLiteSessionStoreClosed
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return errSQLiteSessionStoreClosed
	}

	if _, err := s.db.ExecContext(ctx, "DELETE FROM session_history WHERE session_id = ?", sessionID); err != nil {
		return fmt.Errorf("runner: clear sqlite session history: %w", err)
	}
	return nil
}

// Close 关闭底层 SQLite 数据库连接。
func (s *SQLiteSessionHistoryStore) Close() error {
	if s.closed.Swap(true) {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close()
}
