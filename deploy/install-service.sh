#!/usr/bin/env bash
# Linux 服务安装脚本（适用于发布压缩包解压后的目录，不联网拉取任何内容）。
#
# 把压缩包内的 Linux 二进制、前端静态资源、env 配置与数据目录全部安装到 APP_DIR，
# 仅在 /etc/systemd/system 写入 systemd unit（systemctl 接管的必需位置），
# 并启用启动 cert-monitor.service。
# 运行时只需操作系统，不依赖 Node.js / Go / gcc。
#
# 用法：
#   sudo ./install-service.sh
#   sudo APP_DIR=/srv/cert-monitor ./install-service.sh
#
# 可用环境变量覆盖：
#   APP_DIR=/opt/cert-monitor             安装目录（默认在 /opt 或 /srv 下）
#   SERVICE_USER=certmon                  服务账户名（不存在时自动创建）
#   SYSTEMD_UNIT_DIR=/etc/systemd/system  unit 文件目录（systemd 要求）
#   ALLOWED_APP_DIR_PREFIXES="/opt /srv"  允许的 APP_DIR 前缀（对应 unit 的 ProtectHome）

set -euo pipefail

APP_DIR="${APP_DIR:-/opt/cert-monitor}"
SERVICE_USER="${SERVICE_USER:-certmon}"
SYSTEMD_UNIT_DIR="${SYSTEMD_UNIT_DIR:-/etc/systemd/system}"
ALLOWED_APP_DIR_PREFIXES="${ALLOWED_APP_DIR_PREFIXES:-/opt /srv}"
UNIT_FILE="$SYSTEMD_UNIT_DIR/cert-monitor.service"
ENV_FILE="$APP_DIR/cert-monitor.env"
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

# 按 CPU 架构选择对应的 Linux 二进制
case "$(uname -m)" in
  x86_64|amd64) BIN_ARCH=amd64 ;;
  aarch64|arm64) BIN_ARCH=arm64 ;;
  *)
    echo "不支持的 CPU 架构：$(uname -m)（发布包仅包含 amd64 / arm64）" >&2
    exit 1 ;;
esac
SRC_BIN="$SCRIPT_DIR/bin/cert-monitor-$BIN_ARCH"
if [ ! -f "$SRC_BIN" ]; then
  echo "缺少二进制：$SRC_BIN" >&2
  exit 1
fi
if [ ! -f "$SCRIPT_DIR/web/dist/index.html" ]; then
  echo "缺少前端产物：$SCRIPT_DIR/web/dist/index.html" >&2
  exit 1
fi
if [ ! -f "$SCRIPT_DIR/cert-monitor.env.example" ]; then
  echo "缺少配置模板：$SCRIPT_DIR/cert-monitor.env.example" >&2
  exit 1
fi
if ! head -c 4 "$SRC_BIN" | grep -q $'\x7fELF'; then
  echo "二进制格式不是 Linux ELF：$SRC_BIN" >&2
  exit 1
fi

echo "==> 安装目录 $APP_DIR（$BIN_ARCH）"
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

# ---------------------------------------------------------------- env 文件（保持在应用目录内）
echo "==> 准备环境变量文件 $ENV_FILE"
if [ -f "$ENV_FILE" ]; then
  echo "    已存在，保持配置并核对数据路径"
  if ! grep -qFx "DATA_DIR=$APP_DIR/data" "$ENV_FILE"; then
    if grep -qE '^DATA_DIR=' "$ENV_FILE"; then
      sed -i "s|^DATA_DIR=.*|DATA_DIR=$APP_DIR/data|" "$ENV_FILE"
    else
      printf 'DATA_DIR=%s/data\n' "$APP_DIR" >> "$ENV_FILE"
    fi
    echo "    已将 DATA_DIR 修正为 $APP_DIR/data"
  fi
  # 禁止 DB_PATH 指向应用目录外（避免数据库被写到其他位置）
  if grep -qE '^DB_PATH=' "$ENV_FILE" && ! grep -qE "^DB_PATH=$APP_DIR/" "$ENV_FILE"; then
    sed -i '/^DB_PATH=/d' "$ENV_FILE"
    echo "    已移除指向应用目录外的 DB_PATH 覆盖"
  fi
else
  sed "s|^DATA_DIR=.*|DATA_DIR=$APP_DIR/data|" "$SCRIPT_DIR/cert-monitor.env.example" > "$ENV_FILE"
  echo "    已生成（按需修改 HOST / PORT / BASE_URL 后重启服务）"
fi
chmod 640 "$ENV_FILE"
chown root:"$SERVICE_USER" "$ENV_FILE"

# ---------------------------------------------------------------- systemd unit
echo "==> 安装 systemd unit"
mkdir -p "$SYSTEMD_UNIT_DIR"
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
EnvironmentFile=$ENV_FILE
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
echo "  改配置：vi $ENV_FILE && systemctl restart cert-monitor.service"
echo "  卸载：sudo ./uninstall-service.sh"
