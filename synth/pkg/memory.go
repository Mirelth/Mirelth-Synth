// Stability: Stable — 记忆存储核心接口与嵌入式实现（pgvector 请使用独立 pgvector 模块）。
package synth

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/memory"
)

type (
	Memory        = memory.Memory
	Episode       = memory.Episode
	SearchOptions = memory.SearchOptions
	ListOptions   = memory.ListOptions
	MemoryStats   = memory.MemoryStats
	SQLiteStore   = memory.SQLiteStore
	InMemoryStore = memory.InMemoryStore
)

var (
	NewSQLiteStore   = memory.NewSQLiteStore
	WithInMemory     = memory.WithInMemory
	NewInMemoryStore = memory.NewInMemoryStore
)
