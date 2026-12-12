// Command studio 启动 Synth Studio 后端 HTTP 服务。
//
// 提供内嵌原生面板（go:embed + html/template + Vanilla JS，内联 SVG 图表）
// 与 /api/v1/* 端点，单二进制离线运行，不依赖 Node、npm 或远程 CDN。
//
// v7.4 起**默认接入真实引擎**：chaos(ChaosEngine) / cluster(ClusterManager) /
// learning(SelfModel) / marketplace(持久化 TemplateRegistry) / autonomy(AutonomyRuntime) /
// skills(Store) / realtime(Hub+EventBus)。传入 -demo 可回退到内置 demo 数据。
//
// Phase2 只读运行时面板（ReAct Turn 时间线 / 工具调用 / WASM 验签 / Token·成本 /
// Checkpoint 回放）的数据源由内嵌方经 studio.With* 注入；本命令在
// -checkpoint-db（默认 .synth/checkpoint.db，与 `synth loop` 同约定）存在时
// 接入真实 checkpoint 存储，其余未接入面板显式显示「数据源未接入」。
//
// 用法：
//
//	go run ./cmd/studio -addr :8090
//	go run ./cmd/studio -addr :8090 -token <bearer>   # 启用鉴权
//	go run ./cmd/studio -demo                          # 回退 demo 数据
//	go run ./cmd/studio -checkpoint-db .synth/checkpoint.db
//
// 启动后浏览器访问 http://localhost:8090/ 即可使用面板（面板本身零外网依赖）。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/autonomy"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/cluster"
	agentmarket "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/marketplace"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/realtime"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/skills"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/chaos"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/memory"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/persist"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/studio"
)

// studioDataDir Studio 本地持久化目录（var 便于测试注入临时目录）。
var studioDataDir = ".synth-studio"

// defaultCheckpointDB 与 `synth loop` 共用同一 checkpoint 数据库约定，
// 使 Checkpoint 回放面板能读到真实 agent 运行留下的状态。
const defaultCheckpointDB = ".synth/checkpoint.db"

func main() {
	addr := flag.String("addr", ":8090", "Studio 后端监听地址")
	token := flag.String("token", "", "可选：Bearer 访问令牌，设置后保护所有 /api/v1/* 端点")
	demo := flag.Bool("demo", false, "回退使用内置 demo 数据（默认接入真实引擎）")
	checkpointDB := flag.String("checkpoint-db", defaultCheckpointDB,
		"Checkpoint 回放面板使用的 SQLite 数据库路径（文件不存在时面板显示「数据源未接入」）")
	flag.Parse()

	// 只读打开既有 checkpoint 数据库；不创建新文件，避免产生空库假象。
	var store persist.CheckpointStore
	if !*demo {
		if s, path := openCheckpointStore(*checkpointDB); s != nil {
			store = s
			defer func() {
				if err := s.Close(); err != nil {
					log.Printf("关闭 checkpoint 存储出错: %v", err)
				}
			}()
			fmt.Printf("Checkpoint 面板已接入真实存储: %s\n", path)
		} else {
			fmt.Printf("Checkpoint 面板数据源未接入（未找到 %s，可用 -checkpoint-db 指定）\n", *checkpointDB)
		}
	}

	handler := buildStudioHandler(*demo, checkpointService(store))

	server := &http.Server{
		Addr:    *addr,
		Handler: withOptionalAuth(handler, *token),
	}

	go func() {
		fmt.Printf("Studio 后端监听于 %s\n", *addr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("服务器启动失败: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	fmt.Println("\n正在关闭服务器...")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Printf("服务器关闭出错: %v", err)
	}
	fmt.Println("服务器已优雅退出")
}

// studioStepExecutor Studio 自治面板的最小步骤执行器（确定性、无副作用）。
type studioStepExecutor struct{}

func (studioStepExecutor) ExecuteStep(_ context.Context, step autonomy.PlanStep) (string, error) {
	return "ok: " + step.ID, nil
}

// buildStudioHandler 装配 Studio。demo=true 时使用内置 demo 数据；
// 否则注入真实引擎适配器（v7.4 接线）。checkpoints 为 nil 时
// Checkpoint 回放面板显示「数据源未接入」。
func buildStudioHandler(demo bool, checkpoints studio.CheckpointService) *studio.StudioHandler {
	if demo {
		fmt.Println("Studio 运行于 demo 模式（-demo）：面板数据为内置模拟数据")
		return studio.NewStudioHandler()
	}

	regPath := filepath.Join(studioDataDir, "templates.json")
	templateRegistry := agentmarket.NewTemplateRegistry(
		agentmarket.WithStore(agentmarket.NewJSONFileStore(regPath)),
	)
	autonomyRT := autonomy.NewAutonomyRuntime(autonomy.RuntimeConfig{
		StepExecutor: studioStepExecutor{},
	})

	fmt.Printf("Studio 已接入真实引擎（模板注册表: %s）\n", regPath)
	opts := []studio.Option{
		studio.WithChaos(studio.NewChaosServiceAdapter(chaos.NewEngine())),
		studio.WithCluster(studio.NewClusterServiceAdapter(cluster.NewClusterManager(cluster.ClusterConfig{
			NodeID:     "studio-local",
			ListenAddr: "127.0.0.1:0",
		}))),
		studio.WithLearning(studio.NewRealLearningService(memory.NewSelfModel())),
		studio.WithMarketplace(studio.NewMarketplaceServiceAdapter(templateRegistry)),
		studio.WithAutonomy(studio.NewAutonomyServiceAdapter(autonomyRT)),
		studio.WithSkills(studio.NewSkillServiceAdapter(skills.NewStore())),
		studio.WithRealtime(studio.NewRealtimeServiceAdapter(realtime.NewRealtimeHub(realtime.HubConfig{}), realtime.NewEventBus())),
	}
	if checkpoints != nil {
		opts = append(opts, studio.WithCheckpoints(checkpoints))
	}
	return studio.NewStudioHandler(opts...)
}

// openCheckpointStore 以 SQLite URI mode=ro 只读打开既有 checkpoint 数据库；
// 文件不存在或打开失败时返回 nil（面板显示「数据源未接入」），不创建新库、
// 不允许写入（面板只暴露 List/Load）。
func openCheckpointStore(path string) (*persist.SQLiteCheckpointStore, string) {
	if strings.TrimSpace(path) == "" {
		return nil, ""
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil, ""
	}
	store, err := persist.NewSQLiteCheckpointStore(checkpointReadOnlyDSN(path))
	if err != nil {
		log.Printf("只读打开 checkpoint 存储 %s 失败: %v", path, err)
		return nil, ""
	}
	return store, path
}

// checkpointReadOnlyDSN 构造 SQLite 只读 URI（mode=ro）。
// Windows 盘符路径规范化为 file:///C:/... 形式，避免被当作相对路径或 UNC。
func checkpointReadOnlyDSN(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro"}
	return u.String()
}

// checkpointService 将 store 适配为 Studio 的只读 CheckpointService；
// store 为 nil 时返回 nil（接口保持未接入）。
func checkpointService(store persist.CheckpointStore) studio.CheckpointService {
	if store == nil {
		return nil
	}
	return studio.NewCheckpointService(store)
}

// withOptionalAuth 在设置了 -token 时对 /api/v1/* 端点做 Bearer 鉴权。
func withOptionalAuth(next http.Handler, token string) http.Handler {
	if token == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			next.ServeHTTP(w, r)
			return
		}
		auth := r.Header.Get("Authorization")
		if auth != "Bearer "+token {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}
