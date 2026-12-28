#!/usr/bin/env bash
# 从 systemd 中卸载 cert-monitor 服务（适用于 install-service.sh 安装的实例）。
#
# 默认解除 systemd 注册，保留应用目录内的 unit、cert-monitor.yml、服务账户与数据目录
# （含数据库与备份），避免误删监控数据；需要彻底清理时按提示手动删除。
#
# 用法：
#   sudo ./uninstall-service.sh
#
# 可用环境变量覆盖：
#   APP_DIR=<脚本所在目录>   安装目录（仅用于卸载提示）

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_DIR="${APP_DIR:-$SCRIPT_DIR}"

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
echo "==> 解除 systemd 注册（unit 软链接；应用目录内的 unit 文件保留）"
systemctl unlink cert-monitor.service 2>/dev/null || true

systemctl daemon-reload
echo
echo "卸载完成。应用目录 $APP_DIR（含 systemd/ unit、cert-monitor.yml 与 data 数据目录）及服务账户已保留。"
echo "如需彻底清除，请手动删除应用目录与服务账户。"
