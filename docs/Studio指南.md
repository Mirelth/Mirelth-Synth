# Synth Studio — 使用与设计说明

> **状态**: 生产可用 · 设计评分 **40/40**（八轮设计批判迭代）
> **技术栈**: 纯 Go — `go:embed` + `html/template` + 原生语义化 HTML/CSS + 轻量 Vanilla JS（内联 SVG 图表）
> **入口**: `synth/cmd/studio`（单二进制，前后端同端口，无 Node / npm / 外部 CDN）

## 一键启动

Studio 是单个 Go 进程：HTTP API 与内嵌 UI 共用同一端口（默认 `:8090`），
启动后 Ctrl+C 即停止，全程无需 Node 运行时或联网加载静态资源。

```bash
# Windows（PowerShell）
powershell -ExecutionPolicy Bypass -File scripts\dev-studio.ps1

# macOS / Linux
./scripts/dev-studio.sh            # 默认端口
./scripts/dev-studio.sh -p 9000    # 自定义端口
./scripts/dev-studio.sh -n         # 不自动打开浏览器
```

手动启动等价命令：

```bash
cd synth && CGO_ENABLED=0 go run ./cmd/studio -addr :8090

# 只读 checkpoint 回放（默认 .synth/checkpoint.db；文件不存在时不接入）
cd synth && CGO_ENABLED=0 go run ./cmd/studio -checkpoint-db .synth/checkpoint.db
```

> 生产接入真实引擎：通过 `internal/studio` 的 `WithChaos / WithCluster / WithLearning / WithMarketplace / WithAutonomy / WithSkills / WithRealtime` 注入对应服务替换 demo 实现（真实适配器位于 `internal/studio/adapters_skills.go`、`adapters_devui.go`、`adapters_runtime.go` 以及 `synth/pkg/studio` 的 `WithPlaygroundProvider` / `WithGraphController` / `WithWASMInspector` / `WithEvalStore`）。

## 面板

| 路由 | 面板 | 能力 |
|------|------|------|
| `/` | 概览 | 原初体主视觉（哈希环分片节点 + 能力脉搏动画）、集群 / 蒸馏 / 实验聚合、近期实验 |
| `/chaos` | 混沌实验 | 混沌实验创建 / 运行 / 报告；破坏性故障（分区/进程终止）两步确认；实验报告下钻；运行中可中止 |
| `/cluster` | 集群 | 节点拓扑、领导者状态、分片比例分布、降级告警横幅、表格排序 |
| `/learning` | 学习监控 | 知识蒸馏统计、能力进化趋势线（Sparkline）、轮询增量闪烁 |
| `/marketplace` | Agent 市场 | 模板搜索 / 分类 / 部署；已部署 Agent 治理（停止 / 重启） |
| `/autonomy` | 自治监控（v3.3） | 目标列表 + 进度 + 停滞告警 + 恢复操作（5s 轮询） |
| `/skills` | 技能库（v3.4） | 技能列表 + 命中率 + 手动验证/停用（10s 轮询） |
| `/a2a-interop` | A2A 互操作（v3.5） | 开放协议状态与兼容性信息 |
| `/realtime` | 实时控制台（v3.6） | 会话状态 + 事件流 + 打断控制（2s 轮询） |
| `/runtime` | 运行时（Phase2） | ReAct Turn 时间线、工具入参/耗时、Token/成本（5s 轮询；只读） |
| `/wasm-signing` | WASM 验签（Phase2） | 已验签工具、算法、公钥指纹、工件 SHA（10s 轮询；只读） |
| `/checkpoints` | Checkpoint 回放（Phase2） | 按 session 列 checkpoint + 只读快照（无恢复/写入） |
| `/playground` | 交互式 Playground（v8.1） | 同步/流式试跑 Agent，展示 Turn、Token、工具入参/出参/耗时 |
| `/graph` | StateGraph & HITL（v8.1） | 内联 SVG 状态图拓扑、待审批中断卡片、Approve/Reject 与 Checkpoint Fork 预览 |
| `/wasm-security` | WASM 安全与验签（v8.1） | 已注册 WASM 插件列表、Ed25519 验签状态与 INV-0 安全边界摘要 |
| `/eval` | Eval 回归对比（v8.1） | 对接 `pkg/eval` 报告格式，展示通过率、评分器明细与基线回归 diff |
| `/help` | 帮助文档 | 面板、快捷键、混沌语义、市场、数据来源说明 |

> **v9.0 面板分组与健康探针**：侧边栏已将已迁出至 `contrib/` 的 6 个面板（`/chaos`、`/cluster`、`/learning`、`/marketplace`、`/autonomy`、`/realtime`）归入「扩展面板（contrib / Demo）」分组（未注入时默认返回 `X-Data-Source: demo`）；Studio 提供免鉴权健康探针 `/health`、`/healthz`、`/api/health`，且 Playground 可通过 `SYNTH_LLM_API_KEY` 等环境变量直连真实 Provider。

### v8.1 开发者 DevUI 端点（`/api/v1/`）

| 端点 | 方法 | 说明 |
|---|---|---|
| `/api/v1/playground/run` | `POST` | 试跑 Agent 并返回 Turn / Tool / Token 轨迹 |
| `/api/v1/graph/topology` | `GET` | 获取 StateGraph 节点与边拓扑数据 |
| `/api/v1/graph/interrupts` | `GET` | 列出待人工审批的 HITL 中断请求 |
| `/api/v1/graph/resume` | `POST` | 提交审批决定（Approve/Reject）并恢复状态图执行 |
| `/api/v1/wasm/plugins` | `GET` | 查询已注册 WASM 插件与 Ed25519 验签状态 |
| `/api/v1/eval/runs` | `GET` | 查询 `pkg/eval` 评测运行记录与基线回归 diff |

## Phase2 只读运行时面板

三个只读面板与 6 个 GET 端点由同一内嵌 UI 提供（无独立前端进程）；数据只来自
既有真实来源，未接入时端点返回空态并在页面标注「数据源未接入」，不生成演示数据。

### 端点（全部仅 GET，位于 `/api/v1/` 下）

沿用现有 Bearer 鉴权（`-token`）与 JSON 契约，响应头带 `X-Data-Source`：

| 端点 | 说明 | `X-Data-Source` |
|------|------|-----------------|
| `GET /api/v1/runtime/turns?run=` | 按 run 聚合 ReAct Turn 序列（turn/llm/tool/耗时） | `events` |
| `GET /api/v1/runtime/tools?run=` | 工具名、脱敏参数、耗时、状态（ok/running/error） | `events` |
| `GET /api/v1/runtime/tokens` | Token/成本汇总、按模型聚合与最近调用 | `cost-tracker` |
| `GET /api/v1/wasm/signatures` | 已验签工具、阶段、算法、密钥格式、公钥指纹、工件 SHA | `lifecycle` |
| `GET /api/v1/checkpoints?session=` | 按 session 列出 checkpoint 摘要（空 session 返回空列表） | `checkpoint-store` |
| `GET /api/v1/checkpoints/{id}` | checkpoint 只读快照（消息与工具调用步骤） | `checkpoint-store` |

写方法（POST/PUT/DELETE/PATCH）一律返回 `405 Method Not Allowed`；checkpoint
只提供列表与查看，不提供写入/恢复/重跑。

### 数据源与空态

- `events.Bus` → `EventRecorder`（有界 512 事件）：Turn 时间线与工具调用；
  turn 事件缺 `request_id` 时按 `agent.start` / `turn.start(0)` 边界归属，
  顺序多轮各自切分，并发（时间窗重叠）时保留兜底分组。
- `lifecycle.Manager` → 已 `signed_registered` 候选；算法/密钥格式/公钥指纹
  由注册表保存的公钥材料解析（`AutoLoop` 注册段经 `Manager.SetSignerKey` 回写）。
- `agent/cost.CostTracker` → Token/成本。
- `persist.CheckpointStore` → checkpoint 列表与快照。
- 未注入的数据源：200 + `source:"unavailable"` + `note:"数据源未接入"` + 空数组；
  详情端点 503。嵌入方可通过 `WithTurnTimeline / WithToolTrace / WithWasmSignatures /
  WithTokenCost / WithCheckpoints` 注入（适配器见 `internal/studio/adapters_runtime.go`）。
- 工具参数与 checkpoint 步骤递归脱敏（敏感键、Bearer/Basic/Digest 等认证头）并截断。

### `-checkpoint-db`

`synth/cmd/studio` 新增 `-checkpoint-db`（默认 `.synth/checkpoint.db`，与
`synth loop` 共用约定）：仅当文件已存在时以 SQLite URI `mode=ro` 只读打开，
不创建新库、不允许写入；文件不存在或打开失败时不注入数据源，面板显示
「数据源未接入」。可指向任意既有 checkpoint 数据库做只读回放。

## 设计原则

### 身份（原初涌现）
- **内联 SVG 图标集**替代 emoji，跨平台统一渲染
- **原初体主视觉**：Overview 首页的哈希环——在线节点按分片比例分布为弧段，中心"脉搏"为真实能力平均分动画
- **`--shard-*` 分片色令牌**贯穿集群条与原初体弧线，形成跨页身份
- **中文主标题 + 英文副行**惯例，全站统一

### 离线与单二进制
- 全部静态资源经 `go:embed` 编入二进制，**禁止 `http(s)://` 外链**（由离线守卫测试断言）
- 无前端构建步骤：修改模板/样式后重新编译即可，`go build ./cmd/studio` 即产物
- CSP 与安全响应头由 Go 中间件统一注入，不依赖反向代理

### 运维可靠性
- **破坏性操作两步确认**：进程终止 / 中止 / 停止均有确认对话框 + 影响范围警告
- **绝不静默吞错**：错误面板 + 重试、`res.ok` 校验、逐端点部分失败报告（"部分接口返回异常（集群、能力）"）
- **陈旧提示**：每秒跳动，超过 30s 标记"数据可能已过期"
- **轮询失败保留旧数据**：显示"（显示上次数据）"而非整页错误

### 数据来源与陈旧语义（v4.1 真实接线复核）
- **注入即真实**：v3.3-v3.6 四面板（autonomy / skills / a2a-interop / realtime）数据来自注入的 `AutonomyService / SkillService / RealtimeService`（真实运行时经 `WithAutonomy / WithSkills / WithRealtime` 注入），未注入时返回空数组并在响应头标 `X-Data-Source: demo`，面板渲染空态而非 404
- **demo → 真实切换不回归陈旧语义**：面板轮询（autonomy 5s / skills 10s / realtime 2s）与 30s 陈旧标记、轮询失败保留旧数据的原则对真实数据源同样生效；真实运行时由适配器层做并发安全快照（`AgentGoal.Snapshot` / `Monitor.RecentAlerts` / `ListSessions` / `RecentEvents`），不阻塞执行链路

### 一致性工程
- **统一确认对话框**：初始聚焦 / Esc / Tab 陷阱 / 焦点恢复（含触发元素卸载时的页面标题回退）
- **排序持久化到 URL**（`?sort=&dir=`）
- **状态徽章**：字形 + 文字 + 颜色三重编码（非纯色）
- **共享组件**：错误面板 / 成功横幅 / 陈旧提示 / 数值闪烁 / Sparkline 全站复用

### 效率
- **快捷键**：`Shift+/` 快捷键面板、`/` 聚焦搜索、`g 1-5` 跳转页面、`Esc` 关闭
- **搜索防抖 + AbortController** 防乱序覆盖；筛选 / 排序 URL 可分享
- 等宽数字（`tabular-nums`）避免轮询数字抖动

### 可访问性
- `:focus-visible` 键盘焦点可见；`role="alert"` / `role="status"` / `aria-label` 齐全
- 导航激活态与主按钮对比度 4.72:1（AA）；`prefers-reduced-motion` 全局尊重
- 键盘导航：焦点恢复、Tab 陷阱、初始聚焦

## 八轮设计迭代（18 → 40/40）

| 轮次 | 评分 | 要点 |
|------|:---:|------|
| 1 | 18 | 初评：破坏性操作无防护、静默吞错、中英混杂 |
| 2 | 22 | 加固：两步确认、错误面板、陈旧提示、骨架屏 |
| 3 | 24 | 身份：SVG 图标、概览页、状态中文化 |
| 4 | 32 | 功能：能力趋势线、分片比例、快捷键、部署治理 |
| 5 | 35 | 一致性：中文标题、确认对称、emoji 清除 |
| 6 | 36 | 模态统一、脉冲真实化、排序持久化 |
| 7 | 37 | 焦点恢复、隐形错误、分类本地化 |
| 8 | **40** | 五处收尾验证落地 → 满分 |

批判快照存档于 `.impeccable/critique/`。

## 测试

```bash
# handler / 内嵌资源 / 离线守卫（全部纯 Go）
cd synth && go test ./internal/studio/... ./cmd/studio/...

# 压力测试（v5.0：并发/写路径/轮询/极限 + 30 分钟稳态 Soak，报告见 bench/results/studio-load-report.md）
cd synth
go test -count=1 -run TestStudio_ -v ./bench/suite/                        # 读/写/轮询/极限
go test -bench=BenchmarkStudioEndpoints -benchtime=200ms ./bench/suite/    # 端点延迟分布
SOAK_STUDIO_DURATION=30m SOAK_STUDIO_RPS=50 go test -timeout 40m -run TestSoak_Studio -v ./bench/soak/
```

## 构建

```bash
cd synth && CGO_ENABLED=0 go build -o studio ./cmd/studio
```

单文件产物即为完整面板，无需额外静态资源目录；桌面/容器部署只需拷贝该二进制。
