#!/usr/bin/env bash
# Linux 服务安装脚本（适用于发布压缩包解压后的目录，不联网拉取任何内容）。
#
# 默认把「解压后的当前目录」当作应用目录就地安装：二进制、前端静态资源、
# cert-monitor.yml、systemd unit 与 data/ 全部保存在同一目录，
# 因此直接运行二进制与 systemd 服务启动共用同一套配置和数据。
# /etc/systemd/system 下仅由 systemctl 建立指向应用目录 unit 的软链接。
# 运行时只需操作系统，不依赖 Node.js / Go / gcc。
#
# 用法：
#   sudo ./install-service.sh
#   sudo APP_DIR=/srv/cert-monitor ./install-service.sh
#
# 可用环境变量覆盖：
#   APP_DIR=<脚本所在目录>         应用目录（默认就地安装）
#   SERVICE_USER=certmon          服务账户名（不存在时自动创建）

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_DIR="${APP_DIR:-$SCRIPT_DIR}"
SERVICE_USER="${SERVICE_USER:-certmon}"
UNIT_DIR="$APP_DIR/systemd"
UNIT_FILE="$UNIT_DIR/cert-monitor.service"
CONFIG_FILE="$APP_DIR/cert-monitor.yml"
DATA_DIR="$APP_DIR/data"
SRC_BIN="$SCRIPT_DIR/server/bin/cert-monitor"
DST_BIN="$APP_DIR/server/bin/cert-monitor"
SRC_WEB="$SCRIPT_DIR/web/dist"
DST_WEB="$APP_DIR/web/dist"

if [ "$(id -u)" -ne 0 ]; then
  echo "请用 root 运行：sudo $0" >&2
  exit 1
fi

if ! command -v systemctl >/dev/null 2>&1; then
  echo "未找到 systemctl，本脚本仅支持 systemd 发行版（Debian/Ubuntu/RHEL 等）" >&2
  exit 1
fi

# 校验本机架构与包内二进制一致（amd64 与 arm64 分别打包）
case "$(uname -m)" in
  x86_64|amd64) EXPECTED_ARCH=amd64 ;;
  aarch64|arm64) EXPECTED_ARCH=arm64 ;;
  *)
    echo "不支持的 CPU 架构：$(uname -m)（发布包仅提供 amd64 / arm64）" >&2
    exit 1 ;;
esac
if [ ! -f "$SRC_BIN" ]; then
  echo "缺少二进制：$SRC_BIN" >&2
  exit 1
fi
if [ ! -f "$SRC_WEB/index.html" ]; then
  echo "缺少前端产物：$SRC_WEB/index.html" >&2
  exit 1
fi
if [ ! -f "$SCRIPT_DIR/cert-monitor.yml.example" ]; then
  echo "缺少配置模板：$SCRIPT_DIR/cert-monitor.yml.example" >&2
  exit 1
fi
if ! head -c 4 "$SRC_BIN" | grep -q $'\x7fELF'; then
  echo "二进制格式不是 Linux ELF：$SRC_BIN" >&2
  exit 1
fi
if command -v readelf >/dev/null 2>&1; then
  MACHINE="$(readelf -h "$SRC_BIN" 2>/dev/null | sed -n 's/.*Machine:[[:space:]]*//p' | head -n 1)"
  case "$EXPECTED_ARCH:$MACHINE" in
    amd64:*X86-64*|amd64:*Advanced*|arm64:*AArch64*) ;;
    *)
      echo "包内二进制架构（$MACHINE）与本机（$EXPECTED_ARCH）不符，请下载 $EXPECTED_ARCH 对应的发布包" >&2
      exit 1 ;;
  esac
fi

echo "==> 应用目录 $APP_DIR（$EXPECTED_ARCH）"
mkdir -p "$(dirname "$DST_BIN")" "$APP_DIR/web" "$DATA_DIR"

# 停止旧服务再覆盖文件，避免正在运行的二进制被替换
if systemctl list-unit-files cert-monitor.service >/dev/null 2>&1; then
  systemctl stop cert-monitor.service 2>/dev/null || true
fi

# 就地安装时源与目标相同，只修正权限，避免 install 报「同一文件」
if [ "$SRC_BIN" -ef "$DST_BIN" ]; then
  chmod 755 "$DST_BIN"
else
  install -m 755 "$SRC_BIN" "$DST_BIN"
fi
if [ "$SRC_WEB" -ef "$DST_WEB" ]; then
  echo "    前端产物已在应用目录内，保持不变"
else
  rm -rf "$DST_WEB"
  cp -R "$SRC_WEB" "$DST_WEB"
fi

# ---------------------------------------------------------------- 服务账户与已有数据
echo "==> 准备服务账户 $SERVICE_USER"
if ! id "$SERVICE_USER" >/dev/null 2>&1; then
  useradd --system --home-dir "$APP_DIR" --shell /usr/sbin/nologin "$SERVICE_USER"
  echo "    已创建系统账户"
else
  echo "    账户已存在"
fi
if [ -f "$DATA_DIR/cert-monitor.db" ]; then
  echo "==> 检测到已有数据 $DATA_DIR/cert-monitor.db，服务将沿用该数据库"
else
  echo "==> 准备数据目录 $DATA_DIR"
fi
chown -R "$SERVICE_USER:$SERVICE_USER" "$DATA_DIR"
chmod 750 "$DATA_DIR"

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
  echo "    已从模板生成（mon_data_dir: data，位于应用目录内）"
fi
chmod 640 "$CONFIG_FILE"
chown root:"$SERVICE_USER" "$CONFIG_FILE"

# ---------------------------------------------------------------- systemd unit（生成在应用目录内）
echo "==> 在应用目录生成 systemd unit：$UNIT_DIR"
mkdir -p "$UNIT_DIR"
EXEC_START="$DST_BIN"
case "$EXEC_START" in *" "*) EXEC_START="\"$EXEC_START\"" ;; esac

cat > "$UNIT_FILE" <<EOF
[Unit]
Description=证书监控（Cert Monitor）—— HTTPS 证书与到期提醒
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=600
StartLimitBurst=10

[Service]
Type=simple
User=$SERVICE_USER
Group=$SERVICE_USER
WorkingDirectory=$APP_DIR
Environment=MON_CONFIG_FILE=$CONFIG_FILE
ExecStart=$EXEC_START

Restart=always
RestartSec=5
KillSignal=SIGTERM
KillMode=mixed
TimeoutStopSec=20

StandardOutput=journal
StandardError=journal
SyslogIdentifier=cert-monitor

NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectKernelTunables=true
ProtectControlGroups=true
RestrictSUIDSGID=true
ReadWritePaths=$DATA_DIR

[Install]
WantedBy=multi-user.target
EOF
chmod 644 "$UNIT_FILE"

systemctl link "$UNIT_FILE"
systemctl daemon-reload
echo "==> 启用并启动服务"
systemctl enable --now cert-monitor.service
sleep 2

if systemctl is-active --quiet cert-monitor.service; then
  echo "    服务已启动"
else
  echo "    服务启动失败，最近日志：" >&2
  journalctl -u cert-monitor.service -n 30 --no-pager >&2 || true
  exit 1
fi

echo
echo "完成。常用命令："
echo "  systemctl status cert-monitor.service      查看状态"
echo "  systemctl restart cert-monitor.service     重启"
echo "  journalctl -u cert-monitor.service -f      看实时日志"
echo "  改配置：vi $CONFIG_FILE（或 vi $UNIT_FILE）后 systemctl restart cert-monitor.service"
echo "  卸载：sudo APP_DIR=$APP_DIR ./uninstall-service.sh"
