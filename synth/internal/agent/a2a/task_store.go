package a2a

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// TaskStore 定义原生 A2A 任务（TaskManagerImpl）的持久化接口。
type TaskStore interface {
	// Save 持久化（创建或更新）单个任务快照。
	Save(task *Task) error
	// Load 按 taskID 加载单个任务。
	Load(taskID string) (*Task, error)
	// LoadAll 加载全部已持久化的任务（用于进程重启恢复）。
	LoadAll() ([]*Task, error)
	// Delete 删除指定任务持久化记录。
	Delete(taskID string) error
}

// OpenTaskStore 定义开放 A2A 互操作协议任务（OpenInteropServer）的持久化接口。
type OpenTaskStore interface {
	// SaveOpenTask 持久化（创建或更新）单个开放协议任务快照。
	SaveOpenTask(task *OpenTask) error
	// LoadOpenTask 按 taskID 加载单个开放协议任务。
	LoadOpenTask(taskID string) (*OpenTask, error)
	// LoadAllOpenTasks 加载全部已持久化的开放协议任务（用于进程重启恢复）。
	LoadAllOpenTasks() ([]*OpenTask, error)
	// DeleteOpenTask 删除指定开放协议任务持久化记录。
	DeleteOpenTask(taskID string) error
}

// FileTaskStore 基于本地文件系统的并发安全、原子写入 A2A 任务存储实现（零外部依赖）。
// 同时实现 TaskStore 与 OpenTaskStore 两个接口：
//   - 原生任务存于 <dir>/tasks/<sha256(id)>.json
//   - 开放协议任务存于 <dir>/open_tasks/<sha256(id)>.json
//
// 文件名使用 SHA-256 十六进制编码，彻底隔离任意 taskID 中的路径穿越字符或平台非法字符；
// 每次写入经临时文件 + os.Rename 原子替换，防止崩溃留下半写损坏文件。
type FileTaskStore struct {
	mu          sync.RWMutex
	tasksDir    string
	openTaskDir string
}

// NewFileTaskStore 创建基于目录 dir 的持久化任务存储，必要时自动创建子目录。
func NewFileTaskStore(dir string) (*FileTaskStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("a2a task store: directory must not be empty")
	}
	tasksDir := filepath.Join(dir, "tasks")
	openTaskDir := filepath.Join(dir, "open_tasks")
	if err := os.MkdirAll(tasksDir, 0o750); err != nil {
		return nil, fmt.Errorf("a2a task store: mkdir tasks: %w", err)
	}
	if err := os.MkdirAll(openTaskDir, 0o750); err != nil {
		return nil, fmt.Errorf("a2a task store: mkdir open_tasks: %w", err)
	}
	return &FileTaskStore{
		tasksDir:    tasksDir,
		openTaskDir: openTaskDir,
	}, nil
}

func taskFileName(taskID string) string {
	sum := sha256.Sum256([]byte(taskID))
	return hex.EncodeToString(sum[:]) + ".json"
}

func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".a2a-task-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// ===== TaskStore 实现（原生 A2A 任务）=====

func (s *FileTaskStore) Save(task *Task) error {
	if task == nil || task.ID == "" {
		return fmt.Errorf("a2a task store: task and task.ID must not be empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeJSONAtomic(filepath.Join(s.tasksDir, taskFileName(task.ID)), task)
}

func (s *FileTaskStore) Load(taskID string) (*Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, err := os.ReadFile(filepath.Join(s.tasksDir, taskFileName(taskID)))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrTaskNotFound, taskID)
		}
		return nil, err
	}
	var task Task
	if err := json.Unmarshal(data, &task); err != nil {
		return nil, fmt.Errorf("a2a task store: decode %s: %w", taskID, err)
	}
	return &task, nil
}

func (s *FileTaskStore) LoadAll() ([]*Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries, err := os.ReadDir(s.tasksDir)
	if err != nil {
		return nil, err
	}
	out := make([]*Task, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.tasksDir, e.Name()))
		if err != nil {
			return nil, err
		}
		var task Task
		if err := json.Unmarshal(data, &task); err != nil {
			return nil, fmt.Errorf("a2a task store: decode %s: %w", e.Name(), err)
		}
		out = append(out, &task)
	}
	return out, nil
}

func (s *FileTaskStore) Delete(taskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(filepath.Join(s.tasksDir, taskFileName(taskID)))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// ===== OpenTaskStore 实现（开放 A2A 互操作任务）=====

func (s *FileTaskStore) SaveOpenTask(task *OpenTask) error {
	if task == nil || task.ID == "" {
		return fmt.Errorf("a2a open task store: task and task.ID must not be empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeJSONAtomic(filepath.Join(s.openTaskDir, taskFileName(task.ID)), task)
}

func (s *FileTaskStore) LoadOpenTask(taskID string) (*OpenTask, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, err := os.ReadFile(filepath.Join(s.openTaskDir, taskFileName(taskID)))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrTaskNotFound, taskID)
		}
		return nil, err
	}
	var task OpenTask
	if err := json.Unmarshal(data, &task); err != nil {
		return nil, fmt.Errorf("a2a open task store: decode %s: %w", taskID, err)
	}
	return &task, nil
}

func (s *FileTaskStore) LoadAllOpenTasks() ([]*OpenTask, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries, err := os.ReadDir(s.openTaskDir)
	if err != nil {
		return nil, err
	}
	out := make([]*OpenTask, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.openTaskDir, e.Name()))
		if err != nil {
			return nil, err
		}
		var task OpenTask
		if err := json.Unmarshal(data, &task); err != nil {
			return nil, fmt.Errorf("a2a open task store: decode %s: %w", e.Name(), err)
		}
		out = append(out, &task)
	}
	return out, nil
}

func (s *FileTaskStore) DeleteOpenTask(taskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(filepath.Join(s.openTaskDir, taskFileName(taskID)))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
