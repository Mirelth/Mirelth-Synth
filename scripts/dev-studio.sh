#!/usr/bin/env bash
# ============================================================
# Synth Studio — 一键启动（macOS / Linux）
#
# Studio 自 v8.0 起为纯 Go 单二进制：内嵌 UI 与 HTTP API 同端口（默认 :8090），
# 不依赖 Node / npm / 外部 CDN。Ctrl+C 停止进程。
#
# 用法：
#   ./scripts/dev-studio.sh            # 默认端口
#   ./scripts/dev-studio.sh -p 9000    # 自定义端口
# ============================================================

set -euo pipefail

PORT=8090
NO_BROWSER=0

while getopts "p:nh" opt; do
  case "$opt" in
    p) PORT="$OPTARG" ;;
    n) NO_BROWSER=1 ;;
    h) echo "用法: $0 [-p 端口] [-n 不打开浏览器]"; exit 0 ;;
    *) exit 1 ;;
  esac
done

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BACKEND_DIR="$ROOT/synth"
URL="http://localhost:$PORT"

command -v go >/dev/null || { echo "缺少依赖：go（需要 Go 1.26+）" >&2; exit 1; }

echo "==> Synth Studio 启动器（纯 Go 内嵌 UI）"
echo "    地址 $URL (go run ./cmd/studio -addr :$PORT)"

cleanup() {
  if [ -n "${STUDIO_PID:-}" ]; then
    kill "$STUDIO_PID" 2>/dev/null || true
    wait "$STUDIO_PID" 2>/dev/null || true
  fi
}
trap cleanup INT TERM EXIT

(cd "$BACKEND_DIR" && go run ./cmd/studio -addr ":$PORT") &
STUDIO_PID=$!

echo "==> 等待服务就绪..."
for _ in $(seq 1 30); do
  if curl -fsS "$URL/healthz" >/dev/null 2>&1 || curl -fsS "$URL/api/v1/cluster/status" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

if [ "$NO_BROWSER" = "0" ]; then
  echo "==> 打开 $URL"
  { command -v xdg-open >/dev/null && xdg-open "$URL"; } \
    || { command -v open >/dev/null && open "$URL"; } \
    || true
fi

wait "$STUDIO_PID"
