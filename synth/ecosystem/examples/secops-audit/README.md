# secops-audit — 单二进制企业内网安全巡检 Agent

`secops-audit` 是基于 **Synth v8.0 公共 API（`synth/pkg`）** 构建的单二进制参考应用，零 `internal/*` 内部依赖、零 CGO（`CGO_ENABLED=0`）、零外部数据库或运行时依赖。

## 演示核心特性

1. **零 CGO 单文件交付**：编译为单个静态可执行文件，适合离线/内网/空气隔离 DevSecOps 流水线。
2. **目录禁锢只读审计工具链**：
   - `inventory_workspace`：盘点目标仓库资产规模与文件类型分布；
   - `scan_secrets`：扫描 OpenAI Key、AWS Key、GitHub PAT、私钥 PEM 与硬编码口令，输出严格脱敏；
   - `scan_config_risks`：检查 Dockerfile（`USER root`、`curl|sh`）、YAML/JSON（`tls: false`、`privileged: true`）与 Go 代码（`InsecureSkipVerify: true`）高危基线偏差；
   - 全部工具强制 fail-closed 目录禁锢，拒绝绝对路径、`..` 穿越与符号链接逃逸。
3. **Ed25519 公钥钉扎 + `wazero` WASM 沙箱插件门控（INV-0）**：
   - 内置 `wasm_report_digest` 插件在 `wazero` 沙箱线性内存中独立计算巡检载荷校验摘要；
   - 未签名、空钉扎集、未钉扎公钥或篡改字节均在注册阶段 fail-closed 拒绝，宿主零编译零加载。
4. **v8.0 现代化 DX + 标准 AG-UI SSE 协议**：
   - CLI 模式直接消费 `agent.EventsSeq(ctx, msg)`（Go 1.23+ `iter.Seq2` 全事件流）；
   - `--serve-agui :8090` 一键以 `synth.NewAGUIHandler(agent)` 暴露标准 AG-UI SSE 接口（`POST /agui` + `GET /healthz`）。

## 快速运行

### 1. 零凭据离线巡检（无需 API Key）

```bash
cd synth
CGO_ENABLED=0 go run ./ecosystem/examples/secops-audit --dir ./ecosystem/examples/secops-audit
```

### 2. 编译为单二进制并用于 CI 门禁

```bash
cd synth
CGO_ENABLED=0 go build -o secops-audit ./ecosystem/examples/secops-audit

# 发现高危风险时返回退出码 2（适合接入 CI/CD）
./secops-audit --dir /path/to/repo --fail-on-high

# 输出结构化 JSON 摘要
./secops-audit --dir /path/to/repo --json
```

### 3. 接入真实 LLM（OpenAI 兼容或本地 Ollama）

```bash
# OpenAI / DeepSeek / 通义千问等兼容端点
export SYNTH_LLM_API_KEY="sk-..."
export SYNTH_LLM_BASE_URL="https://api.openai.com/v1"
export SYNTH_LLM_MODEL="gpt-4o-mini"
./secops-audit --dir /path/to/repo

# 或本地内网 Ollama
./secops-audit --dir /path/to/repo --ollama-model qwen2.5-coder:7b
```

### 4. 启动并发多轮 AG-UI SSE 服务端（支持 CORS 与会话状态快照）

```bash
# 基础启动（支持多客户端并发接入、多轮历史消息与 STATE_SNAPSHOT 事件）
./secops-audit --dir /path/to/repo --serve-agui :8090

# 允许前端控制台跨域预检与 SSE 访问（逗号分隔多个 Origin）
./secops-audit --dir /path/to/repo --serve-agui :8090 --cors-origin http://localhost:3000,https://console.example.com
```

随后可用任意 AG-UI 兼容前端或 `curl` 发起多轮/带状态的请求：

```bash
curl -N -X POST http://localhost:8090/agui \
  -H 'Content-Type: application/json' \
  -d '{"threadId":"t1","runId":"r1","state":{"scope":"readonly"},"messages":[{"role":"user","content":"请执行安全巡检"}]}'
```

### 5. WASM 插件密钥与签名工具链

如需自建或验签外部 WASM 审计工具插件，可直接使用 Synth CLI 的 `wasm` 子命令：

```bash
synth wasm keygen --out-priv ./wasm_ed25519.key --out-pub ./wasm_ed25519.pub
synth wasm sign --wasm plugin.wasm --key ./wasm_ed25519.key --out plugin.wasm.sig
synth wasm verify --wasm plugin.wasm --sig @plugin.wasm.sig --pub @./wasm_ed25519.pub
synth wasm inspect --wasm plugin.wasm
```

## 运行单元测试

```bash
cd synth
CGO_ENABLED=0 go test -v -count=1 ./ecosystem/examples/secops-audit/...
```
