package agent

import (
	"context"
	"errors"
	"iter"
	"strings"
	"sync"
	"time"
)

// SessionHistoryStore 管理 Runner 的多轮会话消息历史。
type SessionHistoryStore interface {
	Load(ctx context.Context, sessionID string) ([]Message, error)
	Append(ctx context.Context, sessionID string, msgs ...Message) error
	Clear(ctx context.Context, sessionID string) error
}

// MemorySessionHistoryStore 基于内存的并发安全会话历史存储。
type MemorySessionHistoryStore struct {
	mu       sync.RWMutex
	sessions map[string][]Message
}

// NewMemorySessionHistoryStore 创建内存会话历史存储。
func NewMemorySessionHistoryStore() *MemorySessionHistoryStore {
	return &MemorySessionHistoryStore{
		sessions: make(map[string][]Message),
	}
}

// Load 读取指定 sessionID 的历史消息副本。
func (s *MemorySessionHistoryStore) Load(_ context.Context, sessionID string) ([]Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	msgs := s.sessions[sessionID]
	if len(msgs) == 0 {
		return nil, nil
	}
	cp := make([]Message, len(msgs))
	copy(cp, msgs)
	return cp, nil
}

// Append 追加消息到指定 sessionID。
func (s *MemorySessionHistoryStore) Append(_ context.Context, sessionID string, msgs ...Message) error {
	if len(msgs) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[sessionID] = append(s.sessions[sessionID], msgs...)
	return nil
}

// Clear 清空指定 sessionID 的历史。
func (s *MemorySessionHistoryStore) Clear(_ context.Context, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, sessionID)
	return nil
}

type multiTurnRunnerAgent interface {
	RunMessages(ctx context.Context, messages []Message) (*Response, error)
}

type sessionCloningAgent interface {
	cloneForSession(sessionID string) Agent
}

// RunnerOption 配置 Runner。
type RunnerOption func(*Runner)

// WithRunnerHistoryStore 注入自定义会话历史存储（默认 MemorySessionHistoryStore）。
func WithRunnerHistoryStore(store SessionHistoryStore) RunnerOption {
	return func(r *Runner) {
		if store != nil {
			r.store = store
		}
	}
}

// WithRunnerMaxHistory 设置传给 Agent 的最大历史消息条数（<=0 表示不截断）。
func WithRunnerMaxHistory(max int) RunnerOption {
	return func(r *Runner) {
		if max > 0 {
			r.maxHistory = max
		}
	}
}

type sessionLockEntry struct {
	mu   sync.Mutex
	refs int
}

// Runner 将「Agent 编排/推理」与「会话状态/事件流托管」解耦：
// 支持统一驱动 ReActAgent、CapabilityAgent、GraphAgent 等任意 Agent 实现，
// 按 sessionID 粒度加锁隔离，保证同会话多轮串行、跨会话并发安全。
type Runner struct {
	agent      Agent
	store      SessionHistoryStore
	maxHistory int

	locksMu      sync.Mutex
	sessionLocks map[string]*sessionLockEntry
}

// NewRunner 创建解耦后的会话执行器。
func NewRunner(a Agent, opts ...RunnerOption) *Runner {
	r := &Runner{
		agent:        a,
		store:        NewMemorySessionHistoryStore(),
		sessionLocks: make(map[string]*sessionLockEntry),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r
}

func (r *Runner) lockSession(sessionID string) func() {
	if sessionID == "" {
		sessionID = "default"
	}
	r.locksMu.Lock()
	entry, ok := r.sessionLocks[sessionID]
	if !ok {
		entry = &sessionLockEntry{}
		r.sessionLocks[sessionID] = entry
	}
	entry.refs++
	r.locksMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		r.locksMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(r.sessionLocks, sessionID)
		}
		r.locksMu.Unlock()
	}
}

func (r *Runner) agentForSession(sessionID string) Agent {
	if cloner, ok := r.agent.(sessionCloningAgent); ok {
		if cloned := cloner.cloneForSession(sessionID); cloned != nil {
			return cloned
		}
	}
	return r.agent
}

func (r *Runner) trimHistory(msgs []Message) []Message {
	if r.maxHistory <= 0 || len(msgs) <= r.maxHistory {
		return msgs
	}
	return msgs[len(msgs)-r.maxHistory:]
}

// Run 在指定 sessionID 下同步执行一次对话，并在成功后自动持久化本轮 user/assistant 消息。
func (r *Runner) Run(ctx context.Context, sessionID string, input Message) (*Response, error) {
	if r.agent == nil {
		return nil, errors.New("runner: agent 不能为空")
	}
	unlock := r.lockSession(sessionID)
	defer unlock()

	history, err := r.store.Load(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	turnMessages := append(r.trimHistory(history), input)

	execAgent := r.agentForSession(sessionID)
	var resp *Response
	if mt, ok := execAgent.(multiTurnRunnerAgent); ok {
		resp, err = mt.RunMessages(ctx, turnMessages)
	} else {
		resp, err = execAgent.Run(ctx, input)
	}
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("runner: agent 返回 nil response")
	}

	assistantMsg := Message{
		Role:      RoleAssistant,
		Content:   resp.Content,
		ToolCalls: resp.ToolCalls,
		Metadata:  Metadata{SessionID: sessionID, Timestamp: time.Now()},
	}
	if err := r.store.Append(ctx, sessionID, input, assistantMsg); err != nil {
		return nil, err
	}
	return resp, nil
}

// EventsSeq 在指定 sessionID 下以 Go 1.23+ 迭代器流式执行：
// 完成时自动回写完整回复到会话历史；若调用方提前 break 或出错，则取消执行且不写入残缺回复。
func (r *Runner) EventsSeq(ctx context.Context, sessionID string, input Message) iter.Seq2[StreamEvent, error] {
	return func(yield func(StreamEvent, error) bool) {
		if r.agent == nil {
			yield(StreamEvent{}, errors.New("runner: agent 不能为空"))
			return
		}
		unlock := r.lockSession(sessionID)
		defer unlock()

		history, err := r.store.Load(ctx, sessionID)
		if err != nil {
			yield(StreamEvent{}, err)
			return
		}
		turnMessages := append(r.trimHistory(history), input)

		execAgent := r.agentForSession(sessionID)
		var seq iter.Seq2[StreamEvent, error]
		if _, ok := execAgent.(multiTurnStreamAgent); ok {
			seq = agentEventsSeqMessages(ctx, execAgent, turnMessages)
		} else {
			seq = agentEventsSeq(ctx, execAgent, input)
		}

		var buf strings.Builder
		completed := false
		for ev, evErr := range seq {
			if evErr != nil {
				yield(ev, evErr)
				return
			}
			if ev.Type == StreamEventToken {
				buf.WriteString(ev.Content)
			}
			if ev.Type == StreamEventComplete {
				completed = true
				if buf.Len() == 0 && ev.Content != "" {
					buf.WriteString(ev.Content)
				}
			}
			if !yield(ev, nil) {
				// 调用方提前 break，不写入残缺回复
				return
			}
		}

		if completed {
			assistantMsg := Message{
				Role:     RoleAssistant,
				Content:  buf.String(),
				Metadata: Metadata{SessionID: sessionID, Timestamp: time.Now()},
			}
			if err := r.store.Append(ctx, sessionID, input, assistantMsg); err != nil {
				yield(StreamEvent{}, err)
			}
		}
	}
}

// History 返回指定会话的持久化消息快照。
func (r *Runner) History(ctx context.Context, sessionID string) ([]Message, error) {
	return r.store.Load(ctx, sessionID)
}

// ResetSession 清空指定会话的历史。
func (r *Runner) ResetSession(ctx context.Context, sessionID string) error {
	unlock := r.lockSession(sessionID)
	defer unlock()
	return r.store.Clear(ctx, sessionID)
}
