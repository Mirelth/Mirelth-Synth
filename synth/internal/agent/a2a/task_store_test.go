package a2a

import (
	"context"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestFileTaskStore_SaveLoadDelete_Roundtrip 验证 FileTaskStore 对原生 Task 的
// 原子写入、重启加载、列表恢复、删除及危险 ID（含路径穿越字符）的安全编码。
func TestFileTaskStore_SaveLoadDelete_Roundtrip(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFileTaskStore(dir)
	if err != nil {
		t.Fatalf("NewFileTaskStore 失败: %v", err)
	}

	// 刻意使用含路径穿越字符的 ID，验证存储层通过哈希键隔离，不发生逃逸
	taskID := "../../escape/task-01"
	want := &Task{
		ID:        taskID,
		SessionID: "sess-a",
		State:     TaskWorking,
		Message: &A2AMessage{
			Role:  "user",
			Parts: []Part{NewTextPart("analyze")},
		},
		Status: &TaskStatus{
			State:        TaskWorking,
			ErrorMessage: "",
		},
		Artifacts: []Artifact{
			{ArtifactID: "draft.txt", MimeType: "text/plain", Bytes: []byte("hello")},
		},
	}

	if err := store.Save(want); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	got, err := store.Load(taskID)
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if got.ID != want.ID || got.SessionID != "sess-a" || got.State != TaskWorking || len(got.Artifacts) != 1 || string(got.Artifacts[0].Bytes) != "hello" {
		t.Fatalf("Load 结果不匹配: got=%+v", got)
	}

	all, err := store.LoadAll()
	if err != nil {
		t.Fatalf("LoadAll 失败: %v", err)
	}
	if len(all) != 1 || all[0].ID != taskID {
		t.Fatalf("LoadAll 期望 1 条记录，实际 %d", len(all))
	}

	if err := store.Delete(taskID); err != nil {
		t.Fatalf("Delete 失败: %v", err)
	}
	if _, err := store.Load(taskID); err == nil {
		t.Fatal("Delete 后 Load 应返回错误")
	}
}

// TestTaskManager_PersistAndRecoverAcrossRestart 验证原生 TaskManagerImpl 接入
// FileTaskStore 后：创建/更新/Artifact 写透落盘，模拟重启构造新管理器后可完整恢复并继续推进。
func TestTaskManager_PersistAndRecoverAcrossRestart(t *testing.T) {
	dir := t.TempDir()

	// 进程生命周期 1
	store1, err := NewFileTaskStore(dir)
	if err != nil {
		t.Fatalf("store1 创建失败: %v", err)
	}
	tm1, err := NewTaskManagerWithStore(store1)
	if err != nil {
		t.Fatalf("tm1 创建失败: %v", err)
	}
	if _, err := tm1.Create(&Task{ID: "t-durable-1", SessionID: "s1", State: TaskSubmitted}); err != nil {
		t.Fatalf("Create 失败: %v", err)
	}
	if err := tm1.Update("t-durable-1", TaskWorking, &TaskStatus{State: TaskWorking}); err != nil {
		t.Fatalf("Update 失败: %v", err)
	}
	if err := tm1.AddArtifact("t-durable-1", Artifact{ArtifactID: "part1", MimeType: "text/plain", Bytes: []byte("chunk1")}); err != nil {
		t.Fatalf("AddArtifact 失败: %v", err)
	}
	tm1.Cleanup()

	// 模拟进程重启：进程生命周期 2
	store2, err := NewFileTaskStore(dir)
	if err != nil {
		t.Fatalf("store2 创建失败: %v", err)
	}
	tm2, err := NewTaskManagerWithStore(store2)
	if err != nil {
		t.Fatalf("tm2 恢复失败: %v", err)
	}
	defer tm2.Cleanup()

	recovered, err := tm2.Get("t-durable-1")
	if err != nil {
		t.Fatalf("重启后 Get 失败（断点未恢复）: %v", err)
	}
	if recovered.State != TaskWorking || recovered.Status == nil || recovered.Status.State != TaskWorking {
		t.Fatalf("恢复状态异常: %+v", recovered)
	}
	if len(recovered.Artifacts) != 1 || string(recovered.Artifacts[0].Bytes) != "chunk1" {
		t.Fatalf("恢复 Artifact 异常: %+v", recovered.Artifacts)
	}

	// 重启后可继续状态机流转至终态并持久化
	if err := tm2.Update("t-durable-1", TaskCompleted, &TaskStatus{State: TaskCompleted}); err != nil {
		t.Fatalf("重启后继续推进状态失败: %v", err)
	}

	// 再次重启验证终态已持久化
	store3, _ := NewFileTaskStore(dir)
	tm3, err := NewTaskManagerWithStore(store3)
	if err != nil {
		t.Fatalf("tm3 恢复失败: %v", err)
	}
	defer tm3.Cleanup()
	finalTask, err := tm3.Get("t-durable-1")
	if err != nil || finalTask.State != TaskCompleted {
		t.Fatalf("终态未持久化: task=%+v err=%v", finalTask, err)
	}
}

// TestOpenInteropServer_PersistAndResumeAcrossRestart 验证开放协议 OpenInteropServer
// 接入 FileTaskStore 后：
//  1. 已完成任务重启后经 JSON-RPC tasks/get 可查（不再返回 Task not found）；
//  2. 重启前中断在 working 态的任务，新实例启动后可查询且经 ResumePendingTasks 自动续跑完成。
func TestOpenInteropServer_PersistAndResumeAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	card := OpenAgentCard{Name: "durable-interop", URL: "http://127.0.0.1", Version: "8.0.0"}

	// === 进程生命周期 1：1 个已完成任务 + 1 个未完成（无 executor 时停留在 working） ===
	store1, err := NewFileTaskStore(dir)
	if err != nil {
		t.Fatalf("store1 失败: %v", err)
	}
	srv1, err := NewOpenInteropServer(card, DefaultInteropConfig()).WithTaskStore(store1)
	if err != nil {
		t.Fatalf("srv1 挂载持久化失败: %v", err)
	}
	srv1.WithExecutor(NewEchoTaskExecutor())
	ts1 := httptest.NewServer(srv1.Handler())
	client1 := NewOpenInteropClient(ts1.URL)

	doneTask, err := client1.SendTask(context.Background(), NewTextMessage("user", "completed-before-restart"))
	if err != nil {
		t.Fatalf("SendTask(done) 失败: %v", err)
	}
	// 等待 echo executor 完成并落盘
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got, gerr := client1.GetTask(context.Background(), doneTask.ID)
		if gerr == nil && got.Status.State == OpenTaskCompleted {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	ts1.Close()

	// 写入一个模拟中断在 working 态的任务
	pendingTask := &OpenTask{
		ID:       "task-interrupted-working",
		Status:   OpenTaskStatus{State: OpenTaskWorking, Timestamp: time.Now()},
		Messages: []OpenMessage{NewTextMessage("user", "resume-me")},
	}
	if err := store1.SaveOpenTask(pendingTask); err != nil {
		t.Fatalf("写入中断任务失败: %v", err)
	}

	// === 进程生命周期 2：重启恢复 ===
	store2, err := NewFileTaskStore(dir)
	if err != nil {
		t.Fatalf("store2 失败: %v", err)
	}
	var resumedCalls atomic.Int32
	srv2, err := NewOpenInteropServer(card, DefaultInteropConfig()).WithTaskStore(store2)
	if err != nil {
		t.Fatalf("srv2 恢复持久化失败: %v", err)
	}
	srv2.WithExecutor(NewSimpleTaskExecutor(func(_ context.Context, task *OpenTask) (*OpenTask, error) {
		resumedCalls.Add(1)
		out := cloneOpenTask(task)
		out.Status = OpenTaskStatus{State: OpenTaskCompleted, Timestamp: time.Now()}
		out.Messages = append(out.Messages, NewTextMessage("agent", "resumed-ok"))
		return out, nil
	}))
	ts2 := httptest.NewServer(srv2.Handler())
	defer ts2.Close()
	client2 := NewOpenInteropClient(ts2.URL)

	// 1. 重启前已完成任务立即可查
	gotDone, err := client2.GetTask(context.Background(), doneTask.ID)
	if err != nil {
		t.Fatalf("重启后查询已完成任务失败: %v", err)
	}
	if gotDone.Status.State != OpenTaskCompleted {
		t.Fatalf("已完成任务状态丢失: got=%s", gotDone.Status.State)
	}

	// 2. 触发断点续跑：中断的 working 任务被重新执行至 completed 并落盘
	n := srv2.ResumePendingTasks()
	if n != 1 {
		t.Fatalf("ResumePendingTasks() = %d, want 1", n)
	}

	deadline2 := time.Now().Add(2 * time.Second)
	var gotResumed *OpenTask
	for time.Now().Before(deadline2) {
		gotResumed, err = client2.GetTask(context.Background(), pendingTask.ID)
		if err == nil && gotResumed.Status.State == OpenTaskCompleted {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if err != nil || gotResumed == nil || gotResumed.Status.State != OpenTaskCompleted {
		t.Fatalf("中断任务未成功续跑完成: task=%+v err=%v", gotResumed, err)
	}
	if resumedCalls.Load() != 1 {
		t.Fatalf("executor 调用次数 = %d, want 1", resumedCalls.Load())
	}
}
