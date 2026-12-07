// Package a2a 提供独立的 Agent2Agent（A2A）协议互操作与持久化公共入口。
// 按需引入本包时不会拉入 WASM/wazero 或 pgvector/pgx 依赖。
package a2a

import (
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/a2a"
)

type (
	AgentCard         = a2a.AgentCard
	AgentSkill        = a2a.AgentSkill
	AgentCapabilities = a2a.AgentCapabilities
	AgentEndpoints    = a2a.AgentEndpoints
	Task              = a2a.Task
	TaskState         = a2a.TaskState
	TaskStatus        = a2a.TaskStatus
	TaskFilter        = a2a.TaskFilter
	TaskManager       = a2a.TaskManager
	TaskManagerImpl   = a2a.TaskManagerImpl
	TaskHandler       = a2a.TaskHandler
	TaskStore         = a2a.TaskStore
	OpenTaskStore     = a2a.OpenTaskStore
	FileTaskStore     = a2a.FileTaskStore

	OpenAgentCard     = a2a.OpenAgentCard
	OpenCapabilities  = a2a.OpenCapabilities
	OpenSkillDecl     = a2a.OpenSkillDecl
	OpenMessage       = a2a.OpenMessage
	OpenPart          = a2a.OpenPart
	OpenTask          = a2a.OpenTask
	OpenTaskState     = a2a.OpenTaskState
	OpenError         = a2a.OpenError
	OpenInteropServer = a2a.OpenInteropServer
	OpenInteropClient = a2a.OpenInteropClient
	TaskExecutor      = a2a.TaskExecutor
	InteropConfig     = a2a.InteropConfig
	InteropReport     = a2a.InteropReport
	InteropCheck      = a2a.InteropCheck
)

const (
	OpenTaskSubmitted = a2a.OpenTaskSubmitted
	OpenTaskWorking   = a2a.OpenTaskWorking
	OpenTaskCompleted = a2a.OpenTaskCompleted
	OpenTaskCanceled  = a2a.OpenTaskCanceled
	OpenTaskFailed    = a2a.OpenTaskFailed

	InteropStrict     = a2a.InteropStrict
	InteropCompatible = a2a.InteropCompatible
)

var (
	NewAgentCard            = a2a.NewAgentCard
	NewTaskManager          = a2a.NewTaskManager
	NewFileTaskStore        = a2a.NewFileTaskStore
	NewTaskManagerWithStore = a2a.NewTaskManagerWithStore
	NewTextMessage          = a2a.NewTextMessage
	NewOpenError            = a2a.NewOpenError
	DefaultInteropConfig    = a2a.DefaultInteropConfig
	NewOpenInteropServer    = a2a.NewOpenInteropServer
	NewOpenInteropClient    = a2a.NewOpenInteropClient
	NewEchoTaskExecutor     = a2a.NewEchoTaskExecutor
	NewSimpleTaskExecutor   = a2a.NewSimpleTaskExecutor
	GenerateInteropReport   = a2a.GenerateInteropReport
)
