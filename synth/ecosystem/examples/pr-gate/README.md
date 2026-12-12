# pr-gate — 代码安全与合规门禁单二进制

`pr-gate` 是基于 **Synth v8 公共 API（`synth/pkg`）** 构建的 CI 门禁参考应用，用于在 PR 合并前给出可复现的「通过 / 阻断」判定：

- **零依赖**：仅使用 Go 标准库与 `synth/pkg`，不引入任何第三方扫描器或配置库；
- **零 CGO / 零网络**：`go vet`、`go test` 与规则集全部本地执行，适合内网与空气隔离流水线；
- **零凭据可跑**：未配置模型时由确定性离线编排器依次驱动四个真实检查工具；
- **CI 语义**：固定退出码（0 通过 / 2 阻断 / 1 执行错误）；
- **fail-closed**：Go 工具链缺失、检查未执行、输出不可解析都会返回退出码 1，不会静默放行。

## 快速开始

```bash
# 对当前仓库执行全部检查（vet + test + 规则集 + 合规基线）
CGO_ENABLED=0 go run ./synth/ecosystem/examples/pr-gate --dir .

# 只跑规则集与合规基线（不做编译）
CGO_ENABLED=0 go run ./synth/ecosystem/examples/pr-gate --dir . --checks rules,compliance

# 编译为单二进制并接入 CI
CGO_ENABLED=0 go build -o pr-gate ./synth/ecosystem/examples/pr-gate
./pr-gate --dir "$PWD" --policy .pr-gate.json --json > pr-gate-report.json
```

> 命令需在包含 `go.work` 的仓库根执行；示例共享 monorepo 依赖图。

## 检查项与规则

| 检查项 | 实现 | 产出 |
|--------|------|------|
| `vet` | `go vet ./...` | 未通过时生成高危 `PG-VET-001` |
| `test` | `go test -count=1 ./...` | 未通过时生成高危 `PG-TEST-001` |
| `rules` | 单行正则规则集（纯标准库） | 见下表 |
| `compliance` | 策略驱动的文件 / 依赖基线 | `PG-COMP-001` ~ `PG-COMP-004` |

规则集（`rules`）：

| 规则 | 级别 | 内容 |
|------|------|------|
| `PG-SEC-001` | high | 提交了私钥材料（`BEGIN ... PRIVATE KEY`） |
| `PG-SEC-002` | high | 硬编码凭据赋值（password/secret/token/api_key） |
| `PG-SEC-003` | high | `InsecureSkipVerify: true` |
| `PG-SEC-004` | medium | 使用弱哈希 `md5` / `sha1` |
| `PG-SEC-005` | medium | `MinVersion: tls.VersionTLS10/11` |
| `PG-SEC-006` | medium | `exec.Command(..., "-c", ...)` 经 shell 执行 |
| `PG-SEC-007` | medium | 文件权限 `0777` |

合规基线（`compliance`）：

| 规则 | 级别 | 内容 |
|------|------|------|
| `PG-COMP-001` | medium | 缺少策略要求的必需文件（默认 `LICENSE`、`README.md`） |
| `PG-COMP-002` | high | `go.mod` 中出现策略禁止的依赖模块 |
| `PG-COMP-003` | high | 仓库中存在禁止提交的敏感文件类型（默认 `.pem` / `.key` / `.p12` / `.pfx`） |
| `PG-COMP-004` | low | 目标目录缺少 `go.mod` |

> 规则集跳过 `.git`、`vendor`、`node_modules`、`dist`、`build`、`.venv`，并跳过二进制文件与超过策略 `max_file_bytes` 的文件。

## 策略文件

```json
{
  "version": 1,
  "fail_on": "high",
  "required_files": ["LICENSE", "README.md"],
  "forbidden_modules": ["github.com/golang/mock"],
  "forbidden_extensions": [".pem", ".key", ".p12", ".pfx"],
  "max_file_bytes": 524288
}
```

- 缺省字段回填内置默认值；`--fail-on` 覆盖策略中的 `fail_on`。
- 风险等级：`high` > `medium` > `low`；`fail_on` 取 `none` 时永不阻断（仍输出报告）。

## 退出码语义

| 退出码 | 含义 | 触发条件 |
|--------|------|----------|
| `0` | 通过 | 无达到 `fail_on` 阈值的结论，且全部检查正常执行 |
| `2` | 门禁阻断 | 存在 ≥ `fail_on` 级别的结论（含 vet/test 失败） |
| `1` | 执行错误 | Go 工具链缺失、无法启动、超时、检查项未执行、策略文件非法、输出不可解析 |

超时、工具链缺失/启动失败与检查项未执行都属于 `1`（执行错误），**不会**被计为违规阻断（`2`）；
只有进程已启动并返回非零退出的 `go vet` / `go test` 才映射为高危违规。

## 接入真实 LLM（可选）

```bash
export SYNTH_LLM_API_KEY="sk-..."
export SYNTH_LLM_BASE_URL="https://api.openai.com/v1"
export SYNTH_LLM_MODEL="gpt-4o-mini"
./pr-gate --dir .

# 本地 Ollama
./pr-gate --dir . --ollama-model qwen2.5-coder:7b
```

无论使用哪个模型，判定都只来自上述四个确定性检查；模型负责把结果组织成可读报告。

## 测试

```bash
go test -count=1 ./synth/ecosystem/examples/pr-gate/
```

测试通过 `t.TempDir()` 写入假 `go`（Unix shell 脚本 / Windows `.bat`）并注入 `PATH`，
覆盖：规则集命中与干净仓库、vendor/二进制跳过、合规基线、策略加载与校验、
`MockLLM` 驱动的端到端门禁、零凭据离线编排、工具链缺失与检查缺失的 fail-closed 行为、JSON 输出与退出码语义。

## 备注

- `go test` 使用 `-count=1`，避免缓存掩盖失败；
- 单次 `go` 命令默认 180s 超时（`--timeout`），输出上限 1MB；
- 离线编排器只在全部检查项完成后渲染一次报告，未完成时返回空 chunk，避免流式累加出多份报告；
- 规则集是确定性正则检查，用于稳定门禁；需要深度数据流分析时请叠加专门的安全扫描器。
