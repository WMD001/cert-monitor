#!/usr/bin/env bash
# 证书监控数据库备份（Linux / macOS 包装脚本）。
#
# 调用 node scripts/backup.mjs 生成单文件一致性快照，并只保留最近 N 份。
# 备份走 SQLite 的 VACUUM INTO，数据库处于 WAL 模式、服务运行中也能备份。
#
# 用法：
#   ./scripts/backup.sh
#   ./scripts/backup.sh --keep 30
#   ./scripts/backup.sh --out ./data/backups/cert-monitor-manual.db

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKUP_SCRIPT="$SCRIPT_DIR/backup.mjs"

if [ ! -f "$BACKUP_SCRIPT" ]; then
  echo "找不到备份脚本：$BACKUP_SCRIPT" >&2
  exit 1
fi

if ! command -v node >/dev/null 2>&1; then
  echo "未找到 node 命令，请先安装 Node.js（要求 >= 22.13.0，node:sqlite 从该版本起无需额外 flag）" >&2
  exit 1
fi

KEEP=14
OUT=""
DB=""

while [ $# -gt 0 ]; do
  case "$1" in
    --keep)
      if [ $# -lt 2 ]; then echo "参数 --keep 缺少取值" >&2; exit 1; fi
      KEEP="$2"; shift 2 ;;
    --out)
      if [ $# -lt 2 ]; then echo "参数 --out 缺少取值" >&2; exit 1; fi
      OUT="$2"; shift 2 ;;
    --db)
      if [ $# -lt 2 ]; then echo "参数 --db 缺少取值" >&2; exit 1; fi
      DB="$2"; shift 2 ;;
    -h|--help)
      echo "用法：$0 [--keep 份数] [--out 路径] [--db 数据库路径]"
      exit 0 ;;
    *)
      echo "未知参数：$1（用 --help 查看用法）" >&2
      exit 1 ;;
  esac
done

ARGS=("$BACKUP_SCRIPT" --keep "$KEEP")
if [ -n "$OUT" ]; then ARGS+=(--out "$OUT"); fi
if [ -n "$DB" ]; then ARGS+=(--db "$DB"); fi

exec node --no-warnings=ExperimentalWarning "${ARGS[@]}"
