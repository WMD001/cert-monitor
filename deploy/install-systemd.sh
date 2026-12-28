#!/usr/bin/env bash
# 把证书监控装成 systemd 服务。
#
# 本脚本**不复制应用代码**，只负责服务化：
# 建服务用户、在应用目录生成 systemd unit 与 cert-monitor.yml、授权数据目录、
# 用 systemctl link 注册并启用服务。
# 应用代码请自行放到 APP_DIR（默认 /opt/cert-monitor）。
#
# 所有配置文件（cert-monitor.yml、systemd unit）与数据都保存在 APP_DIR 内；
# /etc/systemd/system 下仅由 systemctl link/enable 建立指向应用目录 unit 的软链接。
#
# 用法：
#   sudo ./deploy/install-systemd.sh                 # 安装并启动
#   sudo ./deploy/install-systemd.sh --with-timer    # 顺带装每日备份定时任务（systemd timer）
#   sudo ./deploy/install-systemd.sh --uninstall    # 卸载（保留数据）
#
# 可用环境变量覆盖：
#   APP_DIR=/opt/cert-monitor     应用目录（必须在 /opt 或 /srv 下）
#   SERVICE_USER=certmon          服务账户名
#   SERVICE_HOME=/opt/cert-monitor 服务账户的家目录
#   MON_BACKUP_KEEP=14             备份保留份数

set -euo pipefail

APP_DIR="${APP_DIR:-/opt/cert-monitor}"
SERVICE_USER="${SERVICE_USER:-certmon}"
SERVICE_HOME="${SERVICE_HOME:-$APP_DIR}"
CONFIG_FILE="$APP_DIR/cert-monitor.yml"
UNIT_DIR="$APP_DIR/systemd"
UNIT_FILE="$UNIT_DIR/cert-monitor.service"
BACKUP_UNIT_FILE="$UNIT_DIR/cert-monitor-backup.service"
BACKUP_TIMER_FILE="$UNIT_DIR/cert-monitor-backup.timer"
MON_BACKUP_KEEP="${MON_BACKUP_KEEP:-14}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

WITH_TIMER=0
UNINSTALL=0
for arg in "$@"; do
  case "$arg" in
    --with-timer) WITH_TIMER=1 ;;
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
  systemctl disable --now cert-monitor-backup.timer 2>/dev/null || true
  echo "==> 解除 systemd 注册（应用目录内的 unit、配置与数据均保留）"
  systemctl unlink cert-monitor.service 2>/dev/null || true
  systemctl unlink cert-monitor-backup.service 2>/dev/null || true
  systemctl unlink cert-monitor-backup.timer 2>/dev/null || true
  systemctl daemon-reload
  echo "卸载完成。服务账户 $SERVICE_USER 与应用目录 $APP_DIR（unit、cert-monitor.yml、data）仍然保留，如需清理请手动删除。"
  exit 0
fi

# ---------------------------------------------------------------- 前置检查
echo "==> 检查运行环境"
# 服务本体是编译好的 Go 可执行文件，运行时不依赖 node；
# 但备份脚本 scripts/backup.mjs 用的是 node:sqlite，所以 node 仍然要装。
if ! command -v node >/dev/null 2>&1; then
  echo "未找到 node，请先安装 Node.js（要求 >= 22.13.0，备份脚本用的 node:sqlite 从该版本起无需额外 flag）" >&2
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

# unit 里有 ProtectHome=true，家目录下的路径服务读不到，
# 所以默认只允许 /opt 与 /srv 下的目录；容器等场景可用环境变量覆盖这个列表
ALLOWED_APP_DIR_PREFIXES="${ALLOWED_APP_DIR_PREFIXES:-/opt /srv}"
DIR_OK=0
for prefix in $ALLOWED_APP_DIR_PREFIXES; do
  case "$APP_DIR" in "$prefix"/*) DIR_OK=1; break ;; esac
done
if [ "$DIR_OK" -ne 1 ]; then
  echo "应用目录必须位于 $ALLOWED_APP_DIR_PREFIXES 之下（当前：$APP_DIR）。" >&2
  echo "家目录（/home/*、/root/*）默认不行：unit 的 ProtectHome=true 会挡住它。" >&2
  echo "如需自定义目录，可用 ALLOWED_APP_DIR_PREFIXES 环境变量覆盖这个列表。" >&2
  exit 1
fi

for artifact in "server/bin/cert-monitor" "web/dist/index.html"; do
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

# ---------------------------------------------------------------- 配置文件（保持在应用目录内）
echo "==> 准备配置文件 $CONFIG_FILE"
if [ -f "$CONFIG_FILE" ]; then
  echo "    已存在，保持配置并核对数据路径"
  if ! grep -qE "^mon_data_dir:[[:space:]]*$APP_DIR/data[[:space:]]*$" "$CONFIG_FILE"; then
    if grep -qE '^mon_data_dir:' "$CONFIG_FILE"; then
      sed -i "s|^mon_data_dir:.*|mon_data_dir: $APP_DIR/data|" "$CONFIG_FILE"
    else
      printf 'mon_data_dir: %s/data\n' "$APP_DIR" >> "$CONFIG_FILE"
    fi
    echo "    已将 mon_data_dir 修正为 $APP_DIR/data"
  fi
  # 禁止 mon_db_path 指向应用目录外（避免数据库被写到其他位置）
  if grep -qE '^mon_db_path:' "$CONFIG_FILE" && ! grep -qE "^mon_db_path:[[:space:]]*$APP_DIR/" "$CONFIG_FILE"; then
    sed -i '/^mon_db_path:/d' "$CONFIG_FILE"
    echo "    已移除指向应用目录外的 mon_db_path"
  fi
else
  sed "s|^mon_data_dir:.*|mon_data_dir: $APP_DIR/data|" "$SCRIPT_DIR/cert-monitor.yml.example" > "$CONFIG_FILE"
  echo "    已生成（请按需修改 mon_host / mon_port / mon_base_url）"
fi
chmod 640 "$CONFIG_FILE"
chown root:"$SERVICE_USER" "$CONFIG_FILE"

# ---------------------------------------------------------------- unit（生成在应用目录内）
echo "==> 在应用目录生成 systemd unit：$UNIT_DIR"
mkdir -p "$UNIT_DIR"

# 统一改写：应用目录、node 路径、服务账户、备份保留份数
render_unit() {
  local src="$1" dst="$2"
  # node 路径带空格时必须加引号，否则 systemd 解析 ExecStart 会断
  local exec_node="$NODE_BIN"
  case "$exec_node" in
    *" "*) exec_node="\"$exec_node\"" ;;
  esac
  sed -e "s#/opt/cert-monitor#$APP_DIR#g" \
      -e "s#^ExecStart=/usr/bin/node#ExecStart=$exec_node#" \
      -e "s#^User=certmon#User=$SERVICE_USER#" \
      -e "s#^Group=certmon#Group=$SERVICE_USER#" \
      -e "s#--keep 14#--keep $MON_BACKUP_KEEP#" \
      "$src" > "$dst"
  chmod 644 "$dst"
}

render_unit "$SCRIPT_DIR/cert-monitor.service" "$UNIT_FILE"
systemctl link "$UNIT_FILE"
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
if [ "$WITH_TIMER" -eq 1 ]; then
  echo "==> 安装每日备份定时任务（systemd timer，凌晨 3 点）"
  render_unit "$SCRIPT_DIR/cert-monitor-backup.service" "$BACKUP_UNIT_FILE"
  cp "$SCRIPT_DIR/cert-monitor-backup.timer" "$BACKUP_TIMER_FILE"
  chmod 644 "$BACKUP_TIMER_FILE"
  systemctl link "$BACKUP_UNIT_FILE"
  systemctl link "$BACKUP_TIMER_FILE"
  systemctl daemon-reload
  systemctl enable --now cert-monitor-backup.timer
  systemctl start cert-monitor-backup.service || echo "    首次备份未成功，请手动查看：journalctl -u cert-monitor-backup.service"
  echo "    已启用 cert-monitor-backup.timer"
fi

echo
echo "完成。常用命令："
echo "  systemctl status cert-monitor.service      查看状态"
echo "  systemctl restart cert-monitor.service     重启"
echo "  journalctl -u cert-monitor.service -f      看实时日志"
echo "  journalctl -u cert-monitor.service -p err  只看错误"
echo "  systemctl list-timers cert-monitor-backup.timer  看备份定时任务"
echo "  改配置：vi $CONFIG_FILE（或 vi $UNIT_FILE）后 systemctl restart cert-monitor.service"
