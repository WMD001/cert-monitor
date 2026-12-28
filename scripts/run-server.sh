#!/usr/bin/env bash
# 前台启动证书监控服务（Go 单二进制）。
#
# Linux 推荐用 deploy/install-systemd.sh 交给 systemd 托管（自动重启、journald 日志）；
# 本脚本供手动前台运行或测试使用，额外参数会原样传给后端可执行文件。
#
# 用法：
#   ./scripts/run-server.sh

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
BIN="$REPO_ROOT/server/bin/cert-monitor"
if [ ! -f "$BIN" ] && [ -f "$BIN.exe" ]; then
  BIN="$BIN.exe"
fi
if [ ! -f "$BIN" ]; then
  echo "未找到后端可执行文件：$BIN" >&2
  echo "请先执行 scripts/build-server.sh（Windows 可用 scripts/build-server.ps1）构建后端。" >&2
  exit 1
fi
if [ ! -f "$REPO_ROOT/web/dist/index.html" ]; then
  echo "缺少前端构建产物：$REPO_ROOT/web/dist/index.html" >&2
  echo "请先在 web/ 目录执行 npm ci && npm run build。" >&2
  exit 1
fi

exec "$BIN" "$@"
