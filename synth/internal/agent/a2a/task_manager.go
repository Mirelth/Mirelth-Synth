package a2a

import (
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"
)

// TaskFilter 任务过滤条件
type TaskFilter struct {
	States []TaskState
	Limit  int
}

// TaskManager 任务管理器接口
type TaskManager interface {
	Create(task *Task) (*Task, error)
	Get(taskID string) (*Task, error)
	Update(taskID string, state TaskState, status *TaskStatus) error
	AddArtifact(taskID string, artifact Artifact) error
	Cancel(taskID string) error
	Subscribe(taskID string) chan *TaskEvent
	Unsubscribe(taskID string, ch chan *TaskEvent)
	List(filter TaskFilter) []*Task
	Cleanup()
}

// TaskManagerImpl 任务管理器实现
type TaskManagerImpl struct {
	tasks       map[string]*Task
	subscribers map[string]map[chan *TaskEvent]struct{}
	store       TaskStore // 可选持久化后端；非 nil 时写透落盘且启动恢复
	mu          sync.RWMutex
	logger      *slog.Logger
}

func NewTaskManager() *TaskManagerImpl {
	return &TaskManagerImpl{
		tasks:       make(map[string]*Task),
		subscribers: make(map[string]map[chan *TaskEvent]struct{}),
		logger:      slog.Default(),
	}
}

// NewTaskManagerWithStore 创建带持久化恢复能力的任务管理器。
// 启动时自动从 store.LoadAll 恢复历史任务，后续 Create/Update/AddArtifact 同步写透落盘。
func NewTaskManagerWithStore(store TaskStore) (*TaskManagerImpl, error) {
	tm := NewTaskManager()
	tm.store = store
	if store != nil {
		loaded, err := store.LoadAll()
		if err != nil {
			return nil, fmt.Errorf("load persisted a2a tasks: %w", err)
		}
		for _, task := range loaded {
			if task != nil && task.ID != "" {
				tm.tasks[task.ID] = deepCopyTask(task)
			}
		}
	}
	return tm, nil
}

func (tm *TaskManagerImpl) Create(task *Task) (*Task, error) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if _, exists := tm.tasks[task.ID]; exists {
		return nil, fmt.Errorf("%w: %s", ErrTaskConflict, task.ID)
	}

	now := time.Now()
	task.CreatedAt = now
	task.UpdatedAt = now

	stored := deepCopyTask(task)
	if tm.store != nil {
		if err := tm.store.Save(stored); err != nil {
			return nil, fmt.Errorf("persist created task %s: %w", task.ID, err)
		}
	}
	tm.tasks[task.ID] = stored
	// 返回深拷贝：避免调用方持有的引用与内部存储实例共享，
	// 与 Update/AddArtifact 等锁内写操作并发时构成数据竞争（-race 实测发现）。
	return deepCopyTask(stored), nil
}

func (tm *TaskManagerImpl) Get(taskID string) (*Task, error) {
	tm.mu.RLock()
	defer tm.mu.RUnlock()

	task, exists := tm.tasks[taskID]
	if !exists {
		return nil, fmt.Errorf("%w: %s", ErrTaskNotFound, taskID)
	}
	return deepCopyTask(task), nil
}

func (tm *TaskManagerImpl) Update(taskID string, state TaskState, status *TaskStatus) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	task, exists := tm.tasks[taskID]
	if !exists {
		return fmt.Errorf("%w: %s", ErrTaskNotFound, taskID)
	}

	if !IsValidTransition(task.State, state) {
		return fmt.Errorf("%w: %s -> %s", ErrTaskConflict, task.State, state)
	}

	prevState := task.State
	prevUpdated := task.UpdatedAt
	prevStatus := task.Status

	task.State = state
	task.UpdatedAt = time.Now()
	if status != nil {
		task.Status = status
	}
	if tm.store != nil {
		if err := tm.store.Save(deepCopyTask(task)); err != nil {
			task.State = prevState
			task.UpdatedAt = prevUpdated
			task.Status = prevStatus
			return fmt.Errorf("persist updated task %s: %w", taskID, err)
		}
	}

	tm.publishEventLocked(taskID, &TaskEvent{
		Type:      EventStateChange,
		TaskID:    taskID,
		Timestamp: time.Now(),
		State:     &state,
	})

	return nil
}

func (tm *TaskManagerImpl) AddArtifact(taskID string, artifact Artifact) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	task, exists := tm.tasks[taskID]
	if !exists {
		return fmt.Errorf("%w: %s", ErrTaskNotFound, taskID)
	}

	prevArtifacts := task.Artifacts
	prevUpdated := task.UpdatedAt
	task.Artifacts = append(task.Artifacts, artifact)
	task.UpdatedAt = time.Now()
	if tm.store != nil {
		if err := tm.store.Save(deepCopyTask(task)); err != nil {
			task.Artifacts = prevArtifacts
			task.UpdatedAt = prevUpdated
			return fmt.Errorf("persist artifact for task %s: %w", taskID, err)
		}
	}

	tm.publishEventLocked(taskID, &TaskEvent{
		Type:      EventArtifact,
		TaskID:    taskID,
		Timestamp: time.Now(),
		Artifact:  &artifact,
	})

	return nil
}

func (tm *TaskManagerImpl) Cancel(taskID string) error {
	return tm.Update(taskID, TaskCanceled, nil)
}

func (tm *TaskManagerImpl) Subscribe(taskID string) chan *TaskEvent {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	ch := make(chan *TaskEvent, 64)
	if tm.subscribers[taskID] == nil {
		tm.subscribers[taskID] = make(map[chan *TaskEvent]struct{})
	}
	tm.subscribers[taskID][ch] = struct{}{}
	return ch
}

func (tm *TaskManagerImpl) Unsubscribe(taskID string, ch chan *TaskEvent) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if subs, ok := tm.subscribers[taskID]; ok {
		if _, exists := subs[ch]; exists {
			delete(subs, ch)
			close(ch) // 关闭通道以通知消费者不再接收事件
		}
		if len(subs) == 0 {
			delete(tm.subscribers, taskID)
		}
	}
}

func (tm *TaskManagerImpl) List(filter TaskFilter) []*Task {
	tm.mu.RLock()
	defer tm.mu.RUnlock()

	var result []*Task
	for _, task := range tm.tasks {
		if len(filter.States) > 0 {
			matched := false
			for _, s := range filter.States {
				if task.State == s {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		result = append(result, deepCopyTask(task))
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})

	if filter.Limit > 0 && len(result) > filter.Limit {
		result = result[:filter.Limit]
	}
	return result
}

func (tm *TaskManagerImpl) Cleanup() {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	// 关闭所有订阅通道，防止消费者 goroutine 泄漏
	for _, subs := range tm.subscribers {
		for ch := range subs {
			close(ch)
		}
	}
	tm.tasks = make(map[string]*Task)
	tm.subscribers = make(map[string]map[chan *TaskEvent]struct{})
}

func (tm *TaskManagerImpl) publishEventLocked(taskID string, event *TaskEvent) {
	subs, ok := tm.subscribers[taskID]
	if !ok {
		return
	}
	for ch := range subs {
		select {
		case ch <- event:
		case <-time.After(100 * time.Millisecond):
			// 超时后丢弃事件，避免发布者被慢消费者阻塞
			tm.logger.Warn("SSE 事件通道超时，丢弃事件", "task_id", taskID, "event_type", event.Type)
		}
	}
}

func deepCopyTask(t *Task) *Task {
	cp := *t
	if cp.Message != nil {
		msgCopy := *cp.Message
		cp.Message = &msgCopy
	}
	if cp.Status != nil {
		statusCopy := *cp.Status
		cp.Status = &statusCopy
	}
	artCopy := make([]Artifact, len(cp.Artifacts))
	copy(artCopy, cp.Artifacts)
	cp.Artifacts = artCopy
	return &cp
}
