#!/usr/bin/env bash
# 从 systemd 中卸载 cert-monitor 服务（适用于 install-service.sh 安装的实例）。
#
# 默认保留环境变量文件、服务账户与数据目录（含数据库与备份），
# 避免误删监控数据；需要彻底清理时按提示手动删除。
#
# 用法：
#   sudo ./uninstall-service.sh
#
# 可用环境变量覆盖（需与安装时一致）：
#   SYSTEMD_UNIT_DIR=/etc/systemd/system  unit 文件目录
#   SYSTEMD_ENV_DIR=/etc/cert-monitor      环境变量文件目录

set -euo pipefail

SYSTEMD_UNIT_DIR="${SYSTEMD_UNIT_DIR:-/etc/systemd/system}"
SYSTEMD_ENV_DIR="${SYSTEMD_ENV_DIR:-/etc/cert-monitor}"
UNIT_FILE="$SYSTEMD_UNIT_DIR/cert-monitor.service"
ENV_FILE="$SYSTEMD_ENV_DIR/cert-monitor.env"

if [ "$(id -u)" -ne 0 ]; then
  echo "请用 root 运行：sudo $0" >&2
  exit 1
fi

if ! command -v systemctl >/dev/null 2>&1; then
  echo "未找到 systemctl，本脚本仅支持 systemd 发行版" >&2
  exit 1
fi

echo "==> 停止并禁用服务"
systemctl disable --now cert-monitor.service 2>/dev/null || true

echo "==> 删除 unit 文件：$UNIT_FILE"
rm -f "$UNIT_FILE"
if [ -f "$ENV_FILE" ]; then
  echo "==> 删除环境变量文件：$ENV_FILE"
  rm -f "$ENV_FILE"
fi
rmdir "$SYSTEMD_ENV_DIR" 2>/dev/null || true

systemctl daemon-reload
echo
echo "卸载完成。服务账户与安装目录内的数据目录（默认 /opt/cert-monitor/data）已保留。"
echo "如需彻底清除，请手动删除安装目录与服务账户。"
