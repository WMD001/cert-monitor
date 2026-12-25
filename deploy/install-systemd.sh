#!/usr/bin/env bash
# 把证书监控装成 systemd 服务。
#
# 本脚本**不复制应用代码**，只负责服务化：
# 建服务用户、放 unit 文件与 env 文件、授权数据目录、启用服务。
# 应用代码请自行放到 APP_DIR（默认 /opt/cert-monitor）。
#
# 用法：
#   sudo ./deploy/install-systemd.sh                 # 安装并启动
#   sudo ./deploy/install-systemd.sh --with-cron    # 顺带装每日备份定时任务
#   sudo ./deploy/install-systemd.sh --uninstall    # 卸载（保留数据）
#
# 可用环境变量覆盖：
#   APP_DIR=/opt/cert-monitor     应用目录
#   SERVICE_USER=certmon          服务账户名
#   SERVICE_HOME=/opt/cert-monitor 服务账户的家目录

set -euo pipefail

APP_DIR="${APP_DIR:-/opt/cert-monitor}"
SERVICE_USER="${SERVICE_USER:-certmon}"
SERVICE_HOME="${SERVICE_HOME:-$APP_DIR}"
ENV_DIR=/etc/cert-monitor
ENV_FILE="$ENV_DIR/cert-monitor.env"
UNIT_FILE=/etc/systemd/system/cert-monitor.service
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

WITH_CRON=0
UNINSTALL=0
for arg in "$@"; do
  case "$arg" in
    --with-cron) WITH_CRON=1 ;;
    --uninstall) UNINSTALL=1 ;;
    -h|--help)
      sed -n '2,20p' "$0"
      exit 0 ;;
    *)
      echo "未知参数：$arg" >&2
      exit 1 ;;
  esac
done

if [ "$(id -u)" -ne 0 ]; then
  echo "请用 root 运行：sudo $0" >&2
  exit 1
fi

# ---------------------------------------------------------------- 卸载
if [ "$UNINSTALL" -eq 1 ]; then
  echo "==> 停止并禁用服务"
  systemctl disable --now cert-monitor.service 2>/dev/null || true
  echo "==> 删除 unit 与 env 文件（数据目录保留）"
  rm -f "$UNIT_FILE" "$ENV_FILE"
  rmdir "$ENV_DIR" 2>/dev/null || true
  if crontab -l 2>/dev/null | grep -q 'cert-monitor/scripts/backup.mjs'; then
    crontab -l 2>/dev/null | grep -v 'cert-monitor/scripts/backup.mjs' | crontab -
    echo "==> 已移除备份定时任务"
  fi
  systemctl daemon-reload
  echo "卸载完成。服务账户 $SERVICE_USER 与数据目录 $APP_DIR/data 仍然保留，如需清理请手动删除。"
  exit 0
fi

# ---------------------------------------------------------------- 前置检查
echo "==> 检查运行环境"
if ! command -v node >/dev/null 2>&1; then
  echo "未找到 node，请先安装 Node.js（要求 >= 22.13.0，node:sqlite 从该版本起无需额外 flag）" >&2
  exit 1
fi

NODE_VERSION="$(node --version)"
NODE_MAJOR="${NODE_VERSION#v}"
NODE_MAJOR="${NODE_MAJOR%%.*}"
NODE_MINOR="$(node -p 'process.versions.node.split(".")[1]')"
if [ "$NODE_MAJOR" -lt 22 ] || { [ "$NODE_MAJOR" -eq 22 ] && [ "$NODE_MINOR" -lt 13 ]; }; then
  echo "Node 版本过低：$NODE_VERSION，需要 >= 22.13.0（node:sqlite 在更低版本还需要 --experimental-sqlite 标志）" >&2
  exit 1
fi
echo "    Node $NODE_VERSION"

# node 的真实路径要写进 unit 的 ExecStart（nvm 装的话不在 /usr/bin）
NODE_BIN="$(command -v node)"
echo "    node 路径：$NODE_BIN"

if ! command -v systemctl >/dev/null 2>&1; then
  echo "未找到 systemctl，这套脚本面向 systemd 发行版（Debian/Ubuntu/RHEL 等）" >&2
  exit 1
fi

if [ ! -d "$APP_DIR" ]; then
  echo "应用目录不存在：$APP_DIR" >&2
  echo "请先把项目放到该目录再执行本脚本。" >&2
  exit 1
fi

# unit 里有 ProtectHome=true，家目录下的路径服务读不到
case "$APP_DIR" in
  /home/*|/root/*)
    echo "应用目录不能放在家目录下（$APP_DIR）：unit 的 ProtectHome=true 会挡住它。" >&2
    echo "请换到 /opt 或 /srv 下再执行。" >&2
    exit 1 ;;
esac

for artifact in "server/dist/index.js" "web/dist/index.html"; do
  if [ ! -f "$APP_DIR/$artifact" ]; then
    echo "缺少构建产物：$APP_DIR/$artifact" >&2
    echo "请先在 $APP_DIR 执行：npm install && npm run build" >&2
    exit 1
  fi
done

# ---------------------------------------------------------------- 服务账户
echo "==> 准备服务账户 $SERVICE_USER"
if ! id "$SERVICE_USER" >/dev/null 2>&1; then
  useradd --system --home-dir "$SERVICE_HOME" --shell /usr/sbin/nologin "$SERVICE_USER"
  echo "    已创建系统账户"
else
  echo "    账户已存在"
fi

# ---------------------------------------------------------------- 数据目录
echo "==> 准备数据目录 $APP_DIR/data"
mkdir -p "$APP_DIR/data"
chown -R "$SERVICE_USER:$SERVICE_USER" "$APP_DIR/data"
chmod 750 "$APP_DIR/data"

# ---------------------------------------------------------------- env 文件
echo "==> 准备环境变量文件"
mkdir -p "$ENV_DIR"
if [ -f "$ENV_FILE" ]; then
  echo "    已存在，保持不变：$ENV_FILE"
else
  cp "$SCRIPT_DIR/cert-monitor.env.example" "$ENV_FILE"
  sed -i "s#^DATA_DIR=.*#DATA_DIR=$APP_DIR/data#" "$ENV_FILE"
  chmod 640 "$ENV_FILE"
  chown root:"$SERVICE_USER" "$ENV_FILE"
  echo "    已生成 $ENV_FILE（请按需修改 HOST / PORT / BASE_URL）"
fi

# ---------------------------------------------------------------- unit
echo "==> 安装 systemd unit"
sed -e "s#/opt/cert-monitor#$APP_DIR#g" \
    -e "s#^ExecStart=/usr/bin/node#ExecStart=$NODE_BIN#" \
    "$SCRIPT_DIR/cert-monitor.service" > "$UNIT_FILE"
chmod 644 "$UNIT_FILE"
systemctl daemon-reload

# ---------------------------------------------------------------- 启动
echo "==> 启用并启动服务"
systemctl enable cert-monitor.service
systemctl restart cert-monitor.service
sleep 3

if systemctl is-active --quiet cert-monitor.service; then
  echo "    服务已启动"
else
  echo "    服务启动失败，最近日志：" >&2
  journalctl -u cert-monitor.service -n 30 --no-pager >&2
  exit 1
fi

# ---------------------------------------------------------------- 备份定时任务
if [ "$WITH_CRON" -eq 1 ]; then
  echo "==> 安装每日备份定时任务（凌晨 3 点）"
  CRON_LINE="0 3 * * * $SERVICE_USER /usr/bin/node $APP_DIR/scripts/backup.mjs --keep 14"
  if crontab -l 2>/dev/null | grep -q 'cert-monitor/scripts/backup.mjs'; then
    echo "    已存在，跳过"
  else
    ( crontab -l 2>/dev/null; echo "$CRON_LINE" ) | crontab -
    echo "    已添加：$CRON_LINE"
  fi
fi

echo
echo "完成。常用命令："
echo "  systemctl status cert-monitor.service      查看状态"
echo "  systemctl restart cert-monitor.service     重启"
echo "  journalctl -u cert-monitor.service -f      看实时日志"
echo "  journalctl -u cert-monitor.service -p err  只看错误"
echo "  改配置：vi $ENV_FILE && systemctl restart cert-monitor.service"
