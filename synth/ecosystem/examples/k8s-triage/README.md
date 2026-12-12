# k8s-triage — 只读 Kubernetes 集群故障巡检单二进制

`k8s-triage` 是基于 **Synth v8 公共 API（`synth/pkg`）** 构建的单二进制参考应用，面向内网 / 空气隔离环境的 SRE 与平台工程团队：

- **零依赖**：仅使用 Go 标准库与 `synth/pkg`，不引入 `k8s.io/client-go` 等任何第三方包；
- **零 CGO**：`CGO_ENABLED=0` 编译为单个静态可执行文件，无 Node / Python / 外部数据库；
- **只读**：集群访问全部通过 `os/exec` 直接调用 `kubectl`（argv 形式，不经 shell），
  子命令白名单 + 写操作参数黑名单在调用前 fail-closed 拒绝；
- **零凭据可跑**：未配置模型时由确定性离线编排器驱动真实 `kubectl` 采样并生成报告，
  无需 API Key、无外网依赖；
- **可接入 CI**：按 `--fail-on` 阈值返回固定退出码。

## 快速开始

```bash
# 零凭据：本机已配置 kubeconfig 即可直接巡检（默认全部命名空间）
CGO_ENABLED=0 go run ./synth/ecosystem/examples/k8s-triage

# 只看某个命名空间，并输出结构化 JSON
CGO_ENABLED=0 go run ./synth/ecosystem/examples/k8s-triage -n prod --json

# 编译为单二进制（内网分发）
CGO_ENABLED=0 go build -o k8s-triage ./synth/ecosystem/examples/k8s-triage

# CI 门禁：存在 high 级故障特征时退出码 2
./k8s-triage -n prod --fail-on high
```

> 命令需在包含 `go.work` 的仓库根执行；示例共享 monorepo 依赖图。

## 诊断范围（只读）

| 工具 | kubectl 调用 | 检出规则 |
|------|--------------|----------|
| `scan_node_health` | `kubectl get nodes -o json` | `NODE-001` 节点 NotReady；`NODE-002` Memory/Disk/PID 压力；`NODE-003` 不可调度；`NODE-004` 缺少 Ready 条件 |
| `scan_pod_failures` | `kubectl get pods [--all-namespaces\|-n NS] -o json` | `POD-001` Failed；`POD-002` Unknown；`POD-003` Pending；`POD-004` CrashLoopBackOff / ImagePullBackOff / ErrImagePull / CreateContainerConfigError 等；`POD-005` OOMKilled；`POD-006` 重启 ≥ 5 次；`POD-007` 运行中容器未就绪 |
| `scan_warning_events` | `kubectl get events ... -o json` | `EVENT-001` 同名 Warning 事件聚合，累计 ≥ 3 次升级为中危 |
| `kubectl_readonly` | 任意白名单子命令 | 供 Agent 深入定位单个对象（`get` / `describe` / `logs` / `top` / `events` …） |

报告包含节点 / Pod / Warning 事件统计、按级别排序的诊断明细与证据，以及采集失败信息。

`kubectl_readonly` 的成功结果统一包装为 `{"source":"adhoc","output":...}` JSON 信封（失败带 `error` 字段）。
因此成功的原始 kubectl 文本（含纯文本 describe 输出）不会被报告循环误判为「输出无法解析」，
也不会抬高退出码；只有失败载荷才计入采集错误。

## 只读安全边界

1. **子命令白名单**：`get`、`describe`、`logs`、`top`、`events`、`version`、`cluster-info`、`api-resources`、`explain`。
   `apply` / `create` / `delete` / `edit` / `patch` / `replace` / `scale` / `exec` / `attach` / `port-forward` / `proxy` / `rollout` / `drain` / `taint` / `label` / `annotate` 等一律拒绝。
2. **写操作与连接认证参数黑名单**：`--force`、`--overwrite`、`--patch`、`--raw`、`-f`、`--filename`、`--grace-period`、`--cascade`、`--now`，以及
   `--server`、`--kubeconfig`、`--context`、`--as`、`--as-group`、`--token`、`--insecure-skip-tls-verify`、
   `--certificate-authority`、`--client-certificate`、`--client-key`（防止借只读查询切换目标集群或窃取凭据）。
3. **值级校验**：`kubectl_readonly` 的 `resource` / `name` / `namespace` / `output` 拒绝任何以 `-` 开头的值
   （资源名与命名空间不会以 `-` 开头），避免模型把值注入成 flag；拒绝发生在 `exec` 之前，假 kubectl 不会被调用（有回归测试）。
4. **不经 shell**：`exec.CommandContext` 直接以 argv 调用，因此不存在命令注入面。
5. **超时与上限**：单次调用默认 30s（`--timeout`），输出上限 8MB，回传给 Agent 的文本上限 32KB。
6. **采集失败 fail-closed**：kubectl 不可用或输出不可解析时记录错误并返回退出码 1，不会把「读不到」误报成「集群健康」。
7. **报告只渲染一次**：离线编排器只在全部工具轮次完成后输出报告，未完成时返回空 chunk，避免流式累加出多份互相矛盾的报告。

## 退出码语义

| 退出码 | 含义 | 触发条件 |
|--------|------|----------|
| `0` | 通过 | 无达到 `--fail-on` 阈值的诊断结论 |
| `2` | 门禁阻断 | 存在 ≥ `--fail-on` 级别的故障特征 |
| `1` | 执行错误 | kubectl 不可用、超时、JSON 解析失败、参数非法、Agent 运行失败 |

`--fail-on` 取值：`high`（默认）/ `medium` / `low` / `none`。

## 接入真实 LLM（可选）

```bash
# OpenAI 兼容端点（DeepSeek / 通义千问等）
export SYNTH_LLM_API_KEY="sk-..."
export SYNTH_LLM_BASE_URL="https://api.openai.com/v1"
export SYNTH_LLM_MODEL="gpt-4o-mini"
./k8s-triage -n prod

# 本地 Ollama（内网离线模型）
./k8s-triage -n prod --ollama-model qwen2.5-coder:7b --ollama-url http://localhost:11434
```

接入真实模型后，Agent 仍只能调用上述只读工具；模型负责组织诊断叙述与处置建议。

## 测试

```bash
# 单元 + 集成测试（离线，无需真实集群）
go test -count=1 ./synth/ecosystem/examples/k8s-triage/
```

测试通过 `t.TempDir()` 生成假 `kubectl`（Unix shell 脚本 / Windows `.bat`）并注入 `PATH`，
覆盖：只读边界拒绝、节点/Pod/事件分析规则、假 kubectl 采样、`MockLLM` 驱动的端到端 Agent 巡检、
零凭据离线编排、JSON 输出与退出码语义。

## 备注

- 采集命令均为 `kubectl get ... -o json`，不依赖 metrics-server（未调用 `kubectl top` 作为必需步骤）；
- 报告中的命名空间 / 对象名来自集群真实数据，本示例不含任何内置集群信息。
