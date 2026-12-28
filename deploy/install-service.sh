#!/usr/bin/env bash
# Linux 服务安装脚本（适用于发布压缩包解压后的目录，不联网拉取任何内容）。
#
# 把当前架构压缩包内的 Linux 二进制、前端静态资源、cert-monitor.yml、
# systemd unit 与数据目录全部安装到 APP_DIR，并用 systemctl link 指向
# 应用目录内的 unit 启用服务。
# /etc/systemd/system 下仅由 systemctl 建立指向应用目录 unit 的软链接。
# 运行时只需操作系统，不依赖 Node.js / Go / gcc。
#
# 用法：
#   sudo ./install-service.sh
#   sudo APP_DIR=/srv/cert-monitor ./install-service.sh
#
# 可用环境变量覆盖：
#   APP_DIR=/opt/cert-monitor             安装目录（默认在 /opt 或 /srv 下）
#   SERVICE_USER=certmon                  服务账户名（不存在时自动创建）
#   ALLOWED_APP_DIR_PREFIXES="/opt /srv"  允许的 APP_DIR 前缀（对应 unit 的 ProtectHome）

set -euo pipefail

APP_DIR="${APP_DIR:-/opt/cert-monitor}"
SERVICE_USER="${SERVICE_USER:-certmon}"
ALLOWED_APP_DIR_PREFIXES="${ALLOWED_APP_DIR_PREFIXES:-/opt /srv}"
UNIT_DIR="$APP_DIR/systemd"
UNIT_FILE="$UNIT_DIR/cert-monitor.service"
CONFIG_FILE="$APP_DIR/cert-monitor.yml"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [ "$(id -u)" -ne 0 ]; then
  echo "请用 root 运行：sudo $0" >&2
  exit 1
fi

if ! command -v systemctl >/dev/null 2>&1; then
  echo "未找到 systemctl，本脚本仅支持 systemd 发行版（Debian/Ubuntu/RHEL 等）" >&2
  exit 1
fi

# 校验安装目录：unit 带 ProtectHome=true，家目录下的路径服务读不到
DIR_OK=0
for prefix in $ALLOWED_APP_DIR_PREFIXES; do
  case "$APP_DIR" in "$prefix"/*) DIR_OK=1; break ;; esac
done
if [ "$DIR_OK" -ne 1 ]; then
  echo "安装目录必须位于 $ALLOWED_APP_DIR_PREFIXES 之下（当前：$APP_DIR）。" >&2
  echo "如需自定义目录，请同时设置 ALLOWED_APP_DIR_PREFIXES 并确认 unit 的 ProtectHome 策略。" >&2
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
SRC_BIN="$SCRIPT_DIR/bin/cert-monitor"
if [ ! -f "$SRC_BIN" ]; then
  echo "缺少二进制：$SRC_BIN" >&2
  exit 1
fi
if [ ! -f "$SCRIPT_DIR/web/dist/index.html" ]; then
  echo "缺少前端产物：$SCRIPT_DIR/web/dist/index.html" >&2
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

echo "==> 安装目录 $APP_DIR（$EXPECTED_ARCH）"
mkdir -p "$APP_DIR/server/bin" "$APP_DIR/web" "$APP_DIR/data"

# 停止旧服务再覆盖文件，避免正在运行的二进制被替换
if systemctl list-unit-files cert-monitor.service >/dev/null 2>&1; then
  systemctl stop cert-monitor.service 2>/dev/null || true
fi

install -m 755 "$SRC_BIN" "$APP_DIR/server/bin/cert-monitor"
rm -rf "$APP_DIR/web/dist"
cp -R "$SCRIPT_DIR/web/dist" "$APP_DIR/web/dist"

# ---------------------------------------------------------------- 服务账户
echo "==> 准备服务账户 $SERVICE_USER"
if ! id "$SERVICE_USER" >/dev/null 2>&1; then
  useradd --system --home-dir "$APP_DIR" --shell /usr/sbin/nologin "$SERVICE_USER"
  echo "    已创建系统账户"
else
  echo "    账户已存在"
fi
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
  echo "    已生成（按需修改 mon_host / mon_port / mon_base_url 后重启服务）"
fi
chmod 640 "$CONFIG_FILE"
chown root:"$SERVICE_USER" "$CONFIG_FILE"

# ---------------------------------------------------------------- systemd unit（生成在应用目录内）
echo "==> 在应用目录生成 systemd unit：$UNIT_DIR"
mkdir -p "$UNIT_DIR"
EXEC_START="$APP_DIR/server/bin/cert-monitor"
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
ProtectHome=true
ProtectKernelTunables=true
ProtectControlGroups=true
RestrictSUIDSGID=true
ReadWritePaths=$APP_DIR/data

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
