# Synth Contrib（独立归档外围扩展模块）

本目录保存 v9 大瘦身中从 `synth/internal/` 剥离出来的 8 个重型外围包，使用独立 `contrib/go.mod`，**默认不加入根 `go.work`、默认 `go test ./...`、默认 `go vet` 以及 `synth/pkg` 公共导出面**。

| 目录 | 原路径 | 说明 |
| :--- | :--- | :--- |
| `cluster/` | `synth/internal/agent/cluster/` | 分布式集群协调与联邦 |
| `chaos/` | `synth/internal/chaos/` | 混沌故障注入引擎 |
| `debugger/` | `synth/internal/debugger/` | 独立调试器与可视化检查器（本地调试面已收敛至 `synth studio`） |
| `learning/` | `synth/internal/agent/learning/` | 离线蒸馏与持续学习管线 |
| `autonomy/` | `synth/internal/agent/autonomy/` | 长程自治目标运行时 |
| `realtime/` | `synth/internal/agent/realtime/` | 实时多模态语音会话 |
| `marketplace/` | `synth/internal/marketplace/` | 模板市场与远程注册表 |
| `admin/` | `synth/internal/admin/` | 独立 Admin HTTP API（本地管理面已收敛至 `synth studio`） |

> 若后续需要单独维护或发布某个扩展包，可在 `contrib/` 下按需补齐依赖与独立 CI；长期无消费的包将进一步归档删除。
> `synth/internal/agent/worldmodel/` 因 `AGENTS.md` §5 明确约束保留在主仓中（并继续执行 `worldmodel_consistency_test.go` 门禁）。
