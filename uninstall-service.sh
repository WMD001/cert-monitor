#!/usr/bin/env bash
# 从 systemd 中卸载 cert-monitor 服务（适用于 install-service.sh 安装的实例）。
#
# 默认保留应用目录内的 env 配置、服务账户与数据目录（含数据库与备份），
# 避免误删监控数据；需要彻底清理时按提示手动删除。
#
# 用法：
#   sudo ./uninstall-service.sh
#
# 可用环境变量覆盖（需与安装时一致）：
#   SYSTEMD_UNIT_DIR=/etc/systemd/system  unit 文件目录
#   APP_DIR=/opt/cert-monitor             安装目录（仅用于卸载提示）
#   LEGACY_ENV_DIR=/etc/cert-monitor      旧版外部 env 目录（若存在则顺手清理）

set -euo pipefail

SYSTEMD_UNIT_DIR="${SYSTEMD_UNIT_DIR:-/etc/systemd/system}"
APP_DIR="${APP_DIR:-/opt/cert-monitor}"
LEGACY_ENV_DIR="${LEGACY_ENV_DIR:-/etc/cert-monitor}"
UNIT_FILE="$SYSTEMD_UNIT_DIR/cert-monitor.service"
LEGACY_ENV_FILE="$LEGACY_ENV_DIR/cert-monitor.env"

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
# 兼容清理旧版安装写在应用目录外的 env 文件；新安装不会在 /etc 下生成文件
if [ -f "$LEGACY_ENV_FILE" ]; then
  echo "==> 清理旧版外部环境变量文件：$LEGACY_ENV_FILE"
  rm -f "$LEGACY_ENV_FILE"
  rmdir "$LEGACY_ENV_DIR" 2>/dev/null || true
fi

systemctl daemon-reload
echo
echo "卸载完成。应用目录 $APP_DIR（含 env 配置与 data 数据目录）及服务账户已保留。"
echo "如需彻底清除，请手动删除应用目录与服务账户。"
