#!/usr/bin/env bash
# 证书监控 —— 一键安装并运行
#
# 用法：
#   # 已经 clone 下来了，直接在仓库目录里跑（私有仓库推荐）
#   gh repo clone WMD001/cert-monitor ~/cert-monitor
#   cd ~/cert-monitor && ./install.sh
#
#   # 全新机器，且仓库为公开时，一行命令拉取并跑起来
#   curl -fsSL https://raw.githubusercontent.com/WMD001/cert-monitor/main/install.sh | bash
#
#   # 指定安装目录
#   INSTALL_DIR=/opt/cert-monitor ./install.sh
#
#   # 只装不跑（装成 systemd 服务）
#   ./install.sh --no-start
#
# 可用环境变量：
#   INSTALL_DIR   安装目录，默认 ~/cert-monitor
#   PORT          服务端口，默认 3000
#   HOST          监听地址，默认 127.0.0.1（内网访问用 0.0.0.0）
#   REPO_URL      源码仓库地址
#   BRANCH        拉取的分支，默认 main

set -euo pipefail

REPO_URL="${REPO_URL:-https://github.com/WMD001/cert-monitor.git}"
BRANCH="${BRANCH:-main}"
INSTALL_DIR="${INSTALL_DIR:-$HOME/cert-monitor}"
PORT="${PORT:-3000}"
HOST="${HOST:-127.0.0.1}"
START_SERVICE=1
USE_SYSTEMD=auto

for arg in "$@"; do
  case "$arg" in
    --no-start) START_SERVICE=0 ;;
    --systemd) USE_SYSTEMD=yes ;;
    --no-systemd) USE_SYSTEMD=no ;;
    -h|--help)
      sed -n '2,25p' "$0"
      exit 0 ;;
    *)
      echo "未知参数：$arg（用 --help 查看用法）" >&2
      exit 1 ;;
  esac
done

info() { echo "==> $*"; }
fail() { echo "错误：$*" >&2; exit 1; }

# ---------------------------------------------------------------- 环境检查
info "检查运行环境"

if ! command -v node >/dev/null 2>&1; then
  fail "未找到 node，请先安装 Node.js（要求 >= 22.13.0，node:sqlite 从该版本起无需 --experimental-sqlite 标志）"
fi

NODE_VERSION="$(node --version)"
NODE_MAJOR="${NODE_VERSION#v}"; NODE_MAJOR="${NODE_MAJOR%%.*}"
NODE_MINOR="$(node -p 'process.versions.node.split(".")[1]')"
if [ "$NODE_MAJOR" -lt 22 ] || { [ "$NODE_MAJOR" -eq 22 ] && [ "$NODE_MINOR" -lt 13 ]; }; then
  fail "Node 版本过低：$NODE_VERSION，需要 >= 22.13.0"
fi
echo "    Node $NODE_VERSION"

if ! command -v npm >/dev/null 2>&1; then
  fail "未找到 npm"
fi

# ---------------------------------------------------------------- 取得源码
if [ -f "package.json" ] && [ -d "server" ] && [ -d "web" ]; then
  info "当前目录就是项目源码，跳过拉取"
  PROJECT_DIR="$(pwd)"
else
  info "拉取源码到 $INSTALL_DIR"
  if command -v git >/dev/null 2>&1; then
    if [ -d "$INSTALL_DIR/.git" ]; then
      git -C "$INSTALL_DIR" pull --ff-only
    else
      mkdir -p "$INSTALL_DIR"
      git clone --depth 1 --branch "$BRANCH" "$REPO_URL" "$INSTALL_DIR"
    fi
  else
    fail "需要 git 才能拉取源码，请先安装 git"
  fi
  PROJECT_DIR="$INSTALL_DIR"
fi

cd "$PROJECT_DIR"

# ---------------------------------------------------------------- 安装依赖
info "安装依赖"
if [ -f package-lock.json ]; then
  npm ci --no-audit --no-fund || npm install --no-audit --no-fund
else
  npm install --no-audit --no-fund
fi

# ---------------------------------------------------------------- 构建
info "构建（前端产物必须先于后端启动，否则访问 / 会 404）"
npm run build

# ---------------------------------------------------------------- 启动
if [ "$START_SERVICE" -eq 0 ]; then
  info "已按要求跳过启动"
  exit 0
fi

if [ "$USE_SYSTEMD" = "auto" ]; then
  if command -v systemctl >/dev/null 2>&1 && [ "$(id -u)" -eq 0 ]; then
    USE_SYSTEMD=yes
  else
    USE_SYSTEMD=no
  fi
fi

if [ "$USE_SYSTEMD" = "yes" ]; then
  info "装成 systemd 服务"
  chmod +x deploy/install-systemd.sh scripts/*.sh 2>/dev/null || true
  APP_DIR="$PROJECT_DIR" ./deploy/install-systemd.sh --with-cron
  echo
  echo "完成。访问 http://$(hostname -I 2>/dev/null | awk '{print $1}' || echo 127.0.0.1):$PORT"
  echo "查看日志：journalctl -u cert-monitor.service -f"
  exit 0
fi

info "启动服务"
export PORT HOST
if [ -x scripts/run-server.sh ]; then
  chmod +x scripts/run-server.sh
  scripts/run-server.sh --detach
  echo
  echo "完成。访问 http://127.0.0.1:$PORT"
  echo "查看状态：./scripts/run-server.sh --status"
  echo "查看日志：tail -f $PROJECT_DIR/data/logs/server-$(date +%F).log"
  echo "停止服务：./scripts/run-server.sh --stop"
else
  npm start &
  echo
  echo "完成。访问 http://127.0.0.1:$PORT"
fi
