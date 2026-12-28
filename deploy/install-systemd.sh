#!/usr/bin/env bash
# 把证书监控装成 systemd 服务。
#
# 本脚本**不复制应用代码**，只负责服务化：
# 建服务用户、在应用目录生成 systemd unit 与 cert-monitor.yml、授权数据目录、
# 用 systemctl link 注册并启用服务。
# 应用代码请自行放到 APP_DIR（默认当前所在目录）。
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
#   APP_DIR=$PWD                  应用目录（默认当前所在目录，可为任意绝对路径）
#   SERVICE_USER=certmon          服务账户名
#   SERVICE_HOME=$APP_DIR         服务账户的家目录
#   MON_BACKUP_KEEP=14            生成配置时写入的备份保留份数（mon_backup_keep）

set -euo pipefail

APP_DIR="${APP_DIR:-$PWD}"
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
# 服务与备份都由 Go 单二进制提供，运行时不依赖 Node.js / Go / gcc。
if ! command -v systemctl >/dev/null 2>&1; then
  echo "未找到 systemctl，这套脚本面向 systemd 发行版（Debian/Ubuntu/RHEL 等）" >&2
  exit 1
fi

if [ ! -d "$APP_DIR" ]; then
  echo "应用目录不存在：$APP_DIR" >&2
  echo "请先把项目放到该目录再执行本脚本。" >&2
  exit 1
fi

case "$APP_DIR" in
  /*) ;;
  *)
    echo "APP_DIR 必须是绝对路径：$APP_DIR" >&2
    exit 1 ;;
esac

for artifact in "server/bin/cert-monitor" "web/dist/index.html"; do
  if [ ! -f "$APP_DIR/$artifact" ]; then
    echo "缺少构建产物：$APP_DIR/$artifact" >&2
    echo "请先在构建机编译后端与前端（scripts/build-server.sh 与 web/ 下 npm ci && npm run build），再把产物放到 $APP_DIR" >&2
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

# 清理指向应用目录外的路径覆盖；相对路径（如 data）按配置文件所在目录解析，保持不动
sanitize_config() {
  local key="$1" val
  if ! grep -qE "^${key}:" "$CONFIG_FILE"; then
    return
  fi
  val="$(sed -n "s/^${key}:[[:space:]]*//p" "$CONFIG_FILE" | head -n 1 | tr -d '\042\047[:space:]')"
  case "$val" in
    /*)
      case "$val" in
        "$APP_DIR"/*) ;;
        *)
          sed -i "/^${key}:/d" "$CONFIG_FILE"
          echo "    已移除指向应用目录外的 ${key}" ;;
      esac ;;
  esac
}

if [ -f "$CONFIG_FILE" ]; then
  echo "    已存在，保持现有配置与数据"
  sanitize_config mon_data_dir
  sanitize_config mon_db_path
else
  cp "$SCRIPT_DIR/cert-monitor.yml.example" "$CONFIG_FILE"
  # 安装时通过 MON_BACKUP_KEEP 指定了保留份数时，写入生成的配置
  if [ -n "${MON_BACKUP_KEEP+x}" ]; then
    if grep -qE '^#?[[:space:]]*mon_backup_keep:' "$CONFIG_FILE"; then
      sed -i -E "s|^#?[[:space:]]*mon_backup_keep:.*|mon_backup_keep: $MON_BACKUP_KEEP|" "$CONFIG_FILE"
    else
      printf 'mon_backup_keep: %s\n' "$MON_BACKUP_KEEP" >> "$CONFIG_FILE"
    fi
  fi
  echo "    已从模板生成（mon_data_dir: data，按需修改 mon_host / mon_port / mon_base_url）"
fi
chmod 640 "$CONFIG_FILE"
chown root:"$SERVICE_USER" "$CONFIG_FILE"

# ---------------------------------------------------------------- unit（生成在应用目录内）
echo "==> 在应用目录生成 systemd unit：$UNIT_DIR"
mkdir -p "$UNIT_DIR"

# 统一改写：应用目录与服务账户；备份保留份数由 cert-monitor.yml 中的 mon_backup_keep 控制
render_unit() {
  local src="$1" dst="$2"
  sed -e "s#__APP_DIR__#$APP_DIR#g" \
      -e "s#^User=certmon#User=$SERVICE_USER#" \
      -e "s#^Group=certmon#Group=$SERVICE_USER#" \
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
