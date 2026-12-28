#!/usr/bin/env bash
# 以守护方式启动证书监控服务（Linux / macOS 包装脚本）。
#
# 调用 node scripts/run-server.mjs：
# - 子进程退出后自动重启（退避间隔至少 10 秒并逐次增大）
# - 日志按天切分到 data/logs/server-YYYY-MM-DD.log 与 server-error-YYYY-MM-DD.log
# - 超过保留天数的旧日志会被自动清理
# - pid 文件记录在 data/server.pid
#
# 启动前会检查前端构建产物 web/dist 是否存在，缺失时报错提示先执行 npm run build。
#
# 用法：
#   ./scripts/run-server.sh                # 前台运行守护进程
#   ./scripts/run-server.sh --detach      # 后台运行，立即返回
#   ./scripts/run-server.sh --stop        # 停止服务
#   ./scripts/run-server.sh --status      # 查看运行状态

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RUN_SCRIPT="$SCRIPT_DIR/run-server.mjs"

if [ ! -f "$RUN_SCRIPT" ]; then
  echo "找不到守护脚本：$RUN_SCRIPT" >&2
  exit 1
fi

if ! command -v node >/dev/null 2>&1; then
  echo "未找到 node 命令，请先安装 Node.js（要求 >= 22.13.0；守护脚本本身用 node 跑，服务本体是 Go 可执行文件）" >&2
  exit 1
fi

MON_LOG_KEEP_DAYS="${MON_LOG_KEEP_DAYS:-30}"
MODE=""

while [ $# -gt 0 ]; do
  case "$1" in
    --detach) MODE="--detach"; shift ;;
    --stop) MODE="--stop"; shift ;;
    --status) MODE="--status"; shift ;;
    --log-keep-days)
      if [ $# -lt 2 ]; then echo "参数 --log-keep-days 缺少取值" >&2; exit 1; fi
      MON_LOG_KEEP_DAYS="$2"; shift 2 ;;
    -h|--help)
      echo "用法：$0 [--detach|--stop|--status] [--log-keep-days 天]"
      exit 0 ;;
    *)
      echo "未知参数：$1（用 --help 查看用法）" >&2
      exit 1 ;;
  esac
done

exec node "$RUN_SCRIPT" --log-keep-days "$MON_LOG_KEEP_DAYS" $MODE
