#!/usr/bin/env bash
# 证书监控数据库备份（Linux / macOS / Windows Git Bash 包装脚本）。
#
# 调用 Go 后端 cert-monitor backup 子命令，以 VACUUM INTO 生成一致性快照，
# 校验完整性并按 mon_backup_keep / MON_BACKUP_KEEP 清理旧备份。
#
# 用法：
#   ./scripts/backup.sh
#   ./scripts/backup.sh --keep 30
#   ./scripts/backup.sh --out ./data/backups/cert-monitor-manual.db
#   ./scripts/backup.sh --db ./data/cert-monitor.db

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

exec "$BIN" backup "$@"
