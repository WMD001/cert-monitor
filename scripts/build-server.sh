#!/usr/bin/env bash
# 构建 Go 后端为 server/bin/cert-monitor。
#
# 用法：
#   ./scripts/build-server.sh              # 构建（裁剪调试符号）
#   ./scripts/build-server.sh --debug      # 带调试信息（不裁剪符号）

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
SERVER_DIR="$REPO_ROOT/server"
OUT_DIR="$SERVER_DIR/bin"
OUT_FILE="$OUT_DIR/cert-monitor"
MIN_GO_MINOR=23

DEBUG=0
for arg in "$@"; do
  case "$arg" in
    --debug) DEBUG=1 ;;
    -h|--help)
      echo "用法：$0 [--debug]"
      exit 0 ;;
    *)
      echo "未知参数：$arg" >&2
      exit 1 ;;
  esac
done

if ! command -v go >/dev/null 2>&1; then
  echo "错误：未找到 go 命令。构建后端需要 Go 1.23 或更高版本。" >&2
  echo "安装方式：https://go.dev/dl/ （脚本不会自动下载）" >&2
  exit 1
fi

GO_VERSION="$(go env GOVERSION)"
CURRENT="${GO_VERSION#go}"
IFS=. read -r major minor _ <<< "$CURRENT"
major="${major//[!0-9]/}"
minor="${minor//[!0-9]/}"
major="${major:-0}"
minor="${minor:-0}"
if [ "$major" -lt 1 ] || { [ "$major" -eq 1 ] && [ "$minor" -lt "$MIN_GO_MINOR" ]; }; then
  echo "错误：Go 版本过低（$GO_VERSION），需要 >= 1.$MIN_GO_MINOR。" >&2
  exit 1
fi

mkdir -p "$OUT_DIR"
BUILD_ARGS=(-C "$SERVER_DIR" build -trimpath)
if [ "$DEBUG" -eq 0 ]; then
  BUILD_ARGS+=(-ldflags "-s -w")
fi
BUILD_ARGS+=(-o "$OUT_FILE" ./cmd/cert-monitor)

echo "[构建] Go $GO_VERSION -> server/bin/cert-monitor"
go "${BUILD_ARGS[@]}"
chmod +x "$OUT_FILE"
echo "[构建] 后端构建完成"
