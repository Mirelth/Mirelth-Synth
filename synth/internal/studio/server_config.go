// server_config.go — Studio 默认装配入口（由 cmd/studio、cmd/synth studio 与 pkg/studio 共用）。
package studio

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/skills"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/llm"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/memory"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/persist"
)

// ServerConfig 描述 Studio HTTP 服务的装配参数。
type ServerConfig struct {
	DataDir            string       // 模板注册表等本地数据目录（默认 ".synth-studio"）
	CheckpointDB       string       // SQLite checkpoint 库路径（存在时以只读 mode=ro 接入）
	EvalDir            string       // Eval JSON 报告目录（默认 ".synth/evals"）
	WasmDir            string       // 本地 WASM 插件目录（默认 ".synth/wasm"）
	Demo               bool         // 为 true 时回退至内置演示数据并标 X-Data-Source: demo
	PlaygroundProvider llm.Provider // 可选：Playground 使用的 LLM Provider（nil 时用 DemoProvider 跑真实 ReAct）
}

// BuildDefaultHandler 根据配置装配 StudioHandler（包含全部真实引擎与 4 个 DevUI 面板适配器）。
// 返回的 cleanup 函数在关闭服务时调用以释放只读 SQLite 等句柄（始终非 nil）。
func BuildDefaultHandler(cfg ServerConfig) (*StudioHandler, func() error) {
	if cfg.Demo {
		return NewStudioHandler(), func() error { return nil }
	}
	if strings.TrimSpace(cfg.DataDir) == "" {
		cfg.DataDir = ".synth-studio"
	}
	if strings.TrimSpace(cfg.EvalDir) == "" {
		cfg.EvalDir = filepath.Join(".synth", "evals")
	}
	if strings.TrimSpace(cfg.WasmDir) == "" {
		cfg.WasmDir = filepath.Join(".synth", "wasm")
	}

	var cpStore persist.CheckpointStore
	cleanup := func() error { return nil }
	if s := openCheckpointStoreReadOnly(cfg.CheckpointDB); s != nil {
		cpStore = s
		cleanup = s.Close
	}

	opts := []Option{
		WithLearning(NewRealLearningService(memory.NewSelfModel())),
		WithSkills(NewSkillServiceAdapter(skills.NewStore())),
		WithPlayground(NewAgentPlaygroundAdapter(cfg.PlaygroundProvider, "")),
		WithGraph(NewCheckpointGraphAdapter(cpStore)),
		WithWasmPlugins(NewLocalWasmPluginAdapter(cfg.WasmDir)),
		WithEval(NewDirEvalAdapter(cfg.EvalDir)),
	}
	if cpStore != nil {
		opts = append(opts, WithCheckpoints(NewCheckpointService(cpStore)))
	}
	return NewStudioHandler(opts...), cleanup
}

// openCheckpointStoreReadOnly 以 SQLite URI mode=ro 只读打开既有 checkpoint 数据库；
// 文件不存在或打开失败时返回 nil，避免创建空库假象。
func openCheckpointStoreReadOnly(path string) *persist.SQLiteCheckpointStore {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	dsn := (&url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro"}).String()
	store, err := persist.NewSQLiteCheckpointStore(dsn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "studio: 只读打开 checkpoint 存储 %s 失败: %v\n", path, err)
		return nil
	}
	return store
}
