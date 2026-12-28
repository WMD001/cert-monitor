#!/usr/bin/env bash
# 证书监控 —— Linux / macOS 一键安装并运行
#
# 一条命令搞定：补齐依赖 → 拉源码 → 装依赖 → 构建 → 注册 systemd 服务（或用自带守护脚本跑起来）。
#
# 依赖 Node.js（构建前端）与 Go（构建后端）两套工具链，脚本会在缺失时自动安装。
#
# 用法：
#   # 一键安装（推荐，root + systemd 会自动装成系统服务）
#   sudo bash install.sh
#
#   # 普通用户安装（用自带守护脚本跑，不需要 root）
#   bash install.sh
#
#   # 全新机器，一行命令拉取并跑起来
#   curl -fsSL https://raw.githubusercontent.com/WMD001/cert-monitor/main/install.sh | bash
#
#   # 已经 clone 下来了，在仓库目录里跑
#   git clone https://github.com/WMD001/cert-monitor.git && cd cert-monitor && bash install.sh
#
#   # 私有仓库：带 token 一行命令（脚本自己会去 clone）
#   curl -fsSL -H "Authorization: token $GITHUB_TOKEN" \
#     https://raw.githubusercontent.com/WMD001/cert-monitor/main/install.sh | bash
#
# 选项：
#   --dir <路径>       安装目录（默认 root+systemd 用 /opt/cert-monitor，普通用户用 ~/cert-monitor）
#   --port <端口>      服务端口，默认 3000
#   --host <地址>      监听地址，默认 127.0.0.1（内网访问用 0.0.0.0）
#   --user <账户名>    systemd 服务账户，默认 certmon
#   --token <token>    私有仓库的访问 token（也可用 GITHUB_TOKEN / GH_TOKEN 环境变量）
#   --no-start         只安装不启动
#   --no-systemd       强制不用 systemd，用自带守护脚本
#   --systemd          强制用 systemd（默认自动探测）
#   --no-auto-deps     不自动安装系统依赖（缺什么直接报错）
#   --uninstall        卸载（保留数据目录）
#   -h, --help         显示本帮助
#
# 环境变量：REPO_URL / BRANCH / PORT / HOST / INSTALL_DIR / SERVICE_USER / GITHUB_TOKEN / GH_TOKEN
#
# 说明：公开仓库可以直接一行命令装；私有仓库的 raw 文件需要鉴权，
#       得带 token，或用「先 clone 再跑脚本」的方式。

set -euo pipefail

# ================================================================ 配置

APP_NAME="cert-monitor"
REPO_URL="${REPO_URL:-https://github.com/WMD001/cert-monitor.git}"
BRANCH="${BRANCH:-main}"
PORT="${PORT:-3000}"
HOST="${HOST:-127.0.0.1}"
SERVICE_USER="${SERVICE_USER:-certmon}"
REPO_TOKEN="${GITHUB_TOKEN:-${GH_TOKEN:-}}"

# Node.js 最低版本：22.13.0 起 node:sqlite 不再需要 --experimental-sqlite 标志
MIN_NODE_MAJOR=22
MIN_NODE_MINOR=13
# 自动安装 Node 时用的主版本号
NODE_INSTALL_MAJOR="${NODE_INSTALL_MAJOR:-22}"
NVM_VERSION="${NVM_VERSION:-v0.40.8}"

# Go 最低版本：与 server/go.mod 的 go 指令一致
MIN_GO_MAJOR=1
MIN_GO_MINOR=23

INSTALL_DIR=""
AUTO_DEPS=1
START_SERVICE=1
USE_SYSTEMD="auto"
UNINSTALL=0

# ================================================================ 输出

info() { echo "==> $*"; }
step() { echo "  -> $*"; }
warn() { echo "警告：$*" >&2; }
die() { echo "错误：$*" >&2; exit 1; }

print_help() {
  # 用 here-doc 内嵌：管道执行（curl | bash）时 $0 不可靠，这里不依赖任何外部文件
  cat <<'EOF'
证书监控 —— Linux / macOS 一键安装脚本

用法：
  sudo bash install.sh                     一键安装（root + systemd 会装成系统服务）
  bash install.sh                          普通用户安装（自带守护脚本）
  bash install.sh --help                   显示本帮助

选项：
  --dir <路径>       安装目录（默认 root+systemd 用 /opt/cert-monitor，普通用户用 ~/cert-monitor）
  --port <端口>      服务端口，默认 3000
  --host <地址>      监听地址，默认 127.0.0.1（内网访问用 0.0.0.0）
  --user <账户名>    systemd 服务账户，默认 certmon
  --token <token>    私有仓库访问 token（也可用 GITHUB_TOKEN / GH_TOKEN）
  --no-start         只安装不启动
  --no-systemd       强制不用 systemd
  --systemd          强制用 systemd（默认自动探测）
  --no-auto-deps     不自动安装系统依赖
  --uninstall        卸载（保留数据目录）

环境变量：REPO_URL / BRANCH / PORT / HOST / INSTALL_DIR / SERVICE_USER / GITHUB_TOKEN / GH_TOKEN
EOF
}

# ================================================================ 参数解析

while [ $# -gt 0 ]; do
  case "$1" in
    --dir) [ $# -ge 2 ] || die "--dir 缺少路径"; INSTALL_DIR="$2"; shift 2 ;;
    --port) [ $# -ge 2 ] || die "--port 缺少端口"; PORT="$2"; shift 2 ;;
    --host) [ $# -ge 2 ] || die "--host 缺少地址"; HOST="$2"; shift 2 ;;
    --user) [ $# -ge 2 ] || die "--user 缺少账户名"; SERVICE_USER="$2"; shift 2 ;;
    --token) [ $# -ge 2 ] || die "--token 缺少取值"; REPO_TOKEN="$2"; shift 2 ;;
    --no-start) START_SERVICE=0; shift ;;
    --no-systemd) USE_SYSTEMD="no"; shift ;;
    --systemd) USE_SYSTEMD="yes"; shift ;;
    --no-auto-deps) AUTO_DEPS=0; shift ;;
    --uninstall) UNINSTALL=1; shift ;;
    -h|--help) print_help; exit 0 ;;
    *) die "未知参数：$1（用 --help 查看用法）" ;;
  esac
done

case "$PORT" in
  ''|*[!0-9]*) die "端口必须是数字：$PORT" ;;
esac

# ================================================================ 基础探测

IS_ROOT=0
[ "$(id -u)" -eq 0 ] && IS_ROOT=1

PKG="none"
if command -v apt-get >/dev/null 2>&1; then PKG="apt"
elif command -v dnf >/dev/null 2>&1; then PKG="dnf"
elif command -v yum >/dev/null 2>&1; then PKG="yum"
elif command -v zypper >/dev/null 2>&1; then PKG="zypper"
elif command -v apk >/dev/null 2>&1; then PKG="apk"
elif command -v pacman >/dev/null 2>&1; then PKG="pacman"
fi

HAS_SYSTEMD=0
command -v systemctl >/dev/null 2>&1 && HAS_SYSTEMD=1

# systemd 服务只允许装在 /opt 或 /srv 下（unit 里 ProtectHome=true 会挡住家目录）
if [ "$USE_SYSTEMD" = "auto" ]; then
  if [ "$IS_ROOT" -eq 1 ] && [ "$HAS_SYSTEMD" -eq 1 ]; then USE_SYSTEMD="yes"; else USE_SYSTEMD="no"; fi
fi

# ================================================================ 安装目录

if [ -z "$INSTALL_DIR" ]; then
  if [ "$USE_SYSTEMD" = "yes" ]; then
    INSTALL_DIR="/opt/$APP_NAME"
  else
    INSTALL_DIR="$HOME/$APP_NAME"
  fi
fi

if [ "$USE_SYSTEMD" = "yes" ]; then
  # systemd 服务只允许装在这些前缀下（unit 里 ProtectHome=true 会挡住家目录）
  # 容器 / 自定义目录的场景可以覆盖这个列表
  ALLOWED_APP_DIR_PREFIXES="${ALLOWED_APP_DIR_PREFIXES:-/opt /srv}"
  DIR_OK=0
  for prefix in $ALLOWED_APP_DIR_PREFIXES; do
    case "$INSTALL_DIR" in "$prefix"/*) DIR_OK=1; break ;; esac
  done
  if [ "$DIR_OK" -ne 1 ]; then
    echo "错误：systemd 服务要求安装目录位于 $ALLOWED_APP_DIR_PREFIXES 之下（当前：$INSTALL_DIR）。" >&2
    echo "请改用 --dir /opt/$APP_NAME，或加 --no-systemd 用自带守护脚本。" >&2
    exit 1
  fi
fi

# ================================================================ 卸载

if [ "$UNINSTALL" -eq 1 ]; then
  info "卸载证书监控"
  if [ "$HAS_SYSTEMD" -eq 1 ]; then
    if [ -x "deploy/install-systemd.sh" ]; then
      chmod +x deploy/install-systemd.sh 2>/dev/null || true
      APP_DIR="$INSTALL_DIR" ./deploy/install-systemd.sh --uninstall || true
    else
      systemctl disable --now cert-monitor.service 2>/dev/null || true
      rm -f /etc/systemd/system/cert-monitor.service \
            /etc/systemd/system/cert-monitor-backup.service \
            /etc/systemd/system/cert-monitor-backup.timer 2>/dev/null || true
      systemctl daemon-reload 2>/dev/null || true
    fi
  fi
  if [ -x "scripts/run-server.sh" ]; then
    ./scripts/run-server.sh --stop 2>/dev/null || true
  fi
  info "卸载完成。应用目录与数据库仍然保留，如需彻底清理请手动删除。"
  exit 0
fi

# ================================================================ 依赖

pkg_install() {
  case "$PKG" in
    apt)
      DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1 || true
      DEBIAN_FRONTEND=noninteractive apt-get install -y -qq "$@" ;;
    dnf) dnf install -y -q "$@" ;;
    yum) yum install -y -q "$@" ;;
    zypper) zypper --non-interactive install -y "$@" ;;
    apk) apk add --no-cache "$@" ;;
    pacman) pacman -Sy --noconfirm "$@" ;;
    *) die "未知的包管理器，无法自动安装：$*" ;;
  esac
}

node_version_ok() {
  command -v node >/dev/null 2>&1 || return 1
  local major minor
  major="$(node -p 'process.versions.node.split(".")[0]' 2>/dev/null || echo 0)"
  minor="$(node -p 'process.versions.node.split(".")[1]' 2>/dev/null || echo 0)"
  [ "$major" -gt "$MIN_NODE_MAJOR" ] && return 0
  [ "$major" -eq "$MIN_NODE_MAJOR" ] && [ "$minor" -ge "$MIN_NODE_MINOR" ] && return 0
  return 1
}

go_version_ok() {
  command -v go >/dev/null 2>&1 || return 1
  local raw major minor
  raw="$(go env GOVERSION 2>/dev/null || true)"
  [ -n "$raw" ] || return 1
  raw="${raw#go}"
  major="${raw%%.*}"
  minor="$(printf '%s' "$raw" | cut -d. -f2)"
  [ -n "$major" ] && [ -n "$minor" ] || return 1
  [ "$major" -gt "$MIN_GO_MAJOR" ] && return 0
  [ "$major" -eq "$MIN_GO_MAJOR" ] && [ "$minor" -ge "$MIN_GO_MINOR" ] && return 0
  return 1
}

# 安装 Go 工具链：从 go.dev 拉官方 tarball。
# root 装到 /usr/local/go，普通用户装到 ~/.local/go。
install_go() {
  step "安装 Go 工具链"

  local os arch
  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) die "当前系统（$(uname -s)）无法自动安装 Go，请手动安装 >= ${MIN_GO_MAJOR}.${MIN_GO_MINOR}" ;;
  esac
  case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) die "当前架构（$(uname -m)）无法自动安装 Go，请手动安装 >= ${MIN_GO_MAJOR}.${MIN_GO_MINOR}" ;;
  esac

  local version tarball tmp target
  version="$(curl -fsSL 'https://go.dev/VERSION?m=text' 2>/dev/null | head -n1 || true)"
  [ -n "$version" ] || die "获取 Go 最新版本失败，请手动安装 Go >= ${MIN_GO_MAJOR}.${MIN_GO_MINOR}"

  tarball="${version}.${os}-${arch}.tar.gz"
  tmp="$(mktemp -d)"
  step "下载 $tarball"
  curl -fsSL "https://go.dev/dl/${tarball}" -o "$tmp/go.tgz" || die "Go 下载失败，请检查网络"

  if [ "$IS_ROOT" -eq 1 ]; then
    target="/usr/local/go"
    rm -rf "$target"
    tar -C /usr/local -xzf "$tmp/go.tgz" || die "解压 Go 失败"
    export PATH="/usr/local/go/bin:$PATH"
  else
    target="$HOME/.local/go"
    mkdir -p "$HOME/.local"
    rm -rf "$target"
    tar -C "$HOME/.local" -xzf "$tmp/go.tgz" || die "解压 Go 失败"
    export PATH="$HOME/.local/go/bin:$PATH"
  fi
  rm -rf "$tmp"

  go_version_ok || die "Go 安装后仍不满足要求（需要 >= ${MIN_GO_MAJOR}.${MIN_GO_MINOR}）"
  step "Go $(go env GOVERSION) 安装完成"
}

install_node_with_nvm() {
  step "安装 nvm 并用它装 Node.js ${NODE_INSTALL_MAJOR}.x"
  export NVM_DIR="${NVM_DIR:-$HOME/.nvm}"
  if [ ! -s "$NVM_DIR/nvm.sh" ]; then
    curl -fsSL "https://raw.githubusercontent.com/nvm-sh/nvm/${NVM_VERSION}/install.sh" | bash >/dev/null 2>&1 \
      || die "nvm 安装脚本下载失败，请检查网络"
  fi
  # nvm 的脚本在 set -u 下会报未绑定变量，这里临时关掉
  set +u
  # shellcheck disable=SC1090
  . "$NVM_DIR/nvm.sh"
  set -u
  nvm install "$NODE_INSTALL_MAJOR" >/dev/null || die "nvm 安装 Node.js 失败"
  nvm use "$NODE_INSTALL_MAJOR" >/dev/null || true
  nvm alias default "$NODE_INSTALL_MAJOR" >/dev/null 2>&1 || true
}

install_node_with_nodesource() {
  step "用 NodeSource 安装 Node.js ${NODE_INSTALL_MAJOR}.x"
  case "$PKG" in
    apt)
      curl -fsSL "https://deb.nodesource.com/setup_${NODE_INSTALL_MAJOR}.x" | bash - \
        || die "NodeSource 安装脚本执行失败"
      DEBIAN_FRONTEND=noninteractive apt-get install -y -qq nodejs ;;
    dnf|yum)
      curl -fsSL "https://rpm.nodesource.com/setup_${NODE_INSTALL_MAJOR}.x" | bash - \
        || die "NodeSource 安装脚本执行失败"
      pkg_install nodejs ;;
    zypper) pkg_install nodejs ;;
    *) die "当前发行版没有可用的 NodeSource 源（包管理器：$PKG）" ;;
  esac
}

ensure_deps() {
  info "检查运行环境"

  # git：拉源码用
  if ! command -v git >/dev/null 2>&1; then
    if [ "$AUTO_DEPS" -eq 1 ] && [ "$PKG" != "none" ]; then
      step "缺少 git，正在安装"
      pkg_install git || die "git 安装失败"
    else
      die "缺少 git，请先安装 git（Debian/Ubuntu: apt install git）"
    fi
  fi

  # curl：装 Node / 拉脚本用
  if ! command -v curl >/dev/null 2>&1; then
    if [ "$AUTO_DEPS" -eq 1 ] && [ "$PKG" != "none" ]; then
      step "缺少 curl，正在安装"
      pkg_install curl || die "curl 安装失败"
    else
      die "缺少 curl，请先安装 curl"
    fi
  fi

  # Node.js
  if node_version_ok; then
    step "Node $(node --version)"
  else
    if [ "$AUTO_DEPS" -eq 0 ]; then
      die "未找到满足要求的 Node.js（需要 >= ${MIN_NODE_MAJOR}.${MIN_NODE_MINOR}.0）"
    fi
    if command -v node >/dev/null 2>&1; then
      warn "当前 Node 版本过低：$(node --version)"
    else
      warn "未找到 Node.js"
    fi
    if [ "$IS_ROOT" -eq 1 ] && [ "$PKG" != "none" ]; then
      # 先试发行版自带包（版本可能够用），不够再走 NodeSource
      step "尝试用系统包管理器安装 nodejs"
      pkg_install nodejs >/dev/null 2>&1 || true
      if ! node_version_ok; then
        install_node_with_nodesource
      fi
    else
      install_node_with_nvm
    fi
    node_version_ok || die "Node.js 安装后仍不满足要求（需要 >= ${MIN_NODE_MAJOR}.${MIN_NODE_MINOR}.0）"
    step "Node $(node --version) 安装完成"
  fi

  command -v npm >/dev/null 2>&1 || die "未找到 npm"

  # Go：后端已改为 Go 实现，构建需要一个 >= 1.23 的工具链
  if go_version_ok; then
    step "Go $(go env GOVERSION)"
  else
    if [ "$AUTO_DEPS" -eq 0 ]; then
      die "未找到满足要求的 Go 工具链（需要 >= ${MIN_GO_MAJOR}.${MIN_GO_MINOR}）"
    fi
    if command -v go >/dev/null 2>&1; then
      warn "当前 Go 版本过低：$(go env GOVERSION 2>/dev/null || echo 未知)"
    else
      warn "未找到 Go 工具链"
    fi
    install_go
  fi
}

# ================================================================ 取得源码

# 带 token 跑 git：token 放进 GIT_ASKPASS 脚本的环境变量，不出现在命令行参数里
git_authed() {
  if [ -z "$REPO_TOKEN" ]; then
    git "$@"
    return
  fi
  local askpass
  askpass="$(mktemp)"
  cat > "$askpass" <<'ASKPASS'
#!/bin/sh
case "$1" in
  *sername*) printf '%s\n' 'x-access-token' ;;
  *assword*) printf '%s\n' "$CERT_MONITOR_GIT_TOKEN" ;;
  *) printf '%s\n' "$CERT_MONITOR_GIT_TOKEN" ;;
esac
ASKPASS
  chmod +x "$askpass"
  CERT_MONITOR_GIT_TOKEN="$REPO_TOKEN" GIT_ASKPASS="$askpass" GIT_TERMINAL_PROMPT=0 git "$@"
  local code=$?
  rm -f "$askpass"
  return $code
}

is_source_dir() {
  [ -f "$1/package.json" ] && [ -d "$1/server" ] && [ -d "$1/web" ]
}

clone_repo() {
  local target="$1"
  if [ -d "$target/.git" ]; then
    info "更新已有源码 $target"
    git_authed -C "$target" pull --ff-only || die "git pull 失败（本地有未提交改动？）"
  else
    info "拉取源码到 $target"
    mkdir -p "$target"
    git_authed clone --depth 1 --branch "$BRANCH" "$REPO_URL" "$target" \
      || die "git clone 失败。私有仓库请提供 token：--token <token> 或 GITHUB_TOKEN=<token>"
  fi
}

copy_source() {
  local src="$1" dst="$2"
  info "复制源码到 $dst"
  mkdir -p "$dst"
  if command -v tar >/dev/null 2>&1; then
    (cd "$src" && tar -cf - --exclude=./node_modules --exclude=./data .) | (cd "$dst" && tar -xf -)
  else
    cp -a "$src/." "$dst/"
    rm -rf "$dst/node_modules"
  fi
}

if is_source_dir "$(pwd)"; then
  info "当前目录就是项目源码"
  SOURCE_DIR="$(pwd)"
  SRC_ABS="$(cd "$SOURCE_DIR" && pwd)"
  DST_ABS="$(cd "$INSTALL_DIR" 2>/dev/null && pwd || printf '%s' "$INSTALL_DIR")"
  if [ "$USE_SYSTEMD" = "yes" ] && [ "$SRC_ABS" != "$DST_ABS" ]; then
    copy_source "$SOURCE_DIR" "$INSTALL_DIR"
    SOURCE_DIR="$INSTALL_DIR"
  fi
else
  SOURCE_DIR="$INSTALL_DIR"
  clone_repo "$INSTALL_DIR"
fi

cd "$SOURCE_DIR"

# ================================================================ 安装依赖与构建

info "安装依赖（npm ci）"
if [ -f package-lock.json ]; then
  npm ci --no-audit --no-fund || npm install --no-audit --no-fund
else
  npm install --no-audit --no-fund
fi

info "构建（前端产物必须先于后端启动，否则访问 / 会 404）"
npm run build

for artifact in "server/bin/cert-monitor" "web/dist/index.html"; do
  [ -f "$SOURCE_DIR/$artifact" ] || die "构建产物缺失：$artifact（构建过程可能出错了，请看上面的输出）"
done

if [ "$START_SERVICE" -eq 0 ]; then
  info "已按要求跳过启动"
  echo
  echo "手动启动方式："
  if [ "$USE_SYSTEMD" = "yes" ]; then
    echo "  systemctl start cert-monitor.service"
  else
    echo "  ./scripts/run-server.sh --detach"
  fi
  exit 0
fi

# ================================================================ 启动

if [ "$USE_SYSTEMD" = "yes" ]; then
  info "注册 systemd 服务"
  chmod +x deploy/install-systemd.sh 2>/dev/null || true
  APP_DIR="$SOURCE_DIR" SERVICE_USER="$SERVICE_USER" ./deploy/install-systemd.sh --with-timer
  START_MODE="systemd"
else
  info "启动服务（自带守护脚本）"
  chmod +x scripts/run-server.sh 2>/dev/null || true
  export PORT HOST
  ./scripts/run-server.sh --detach
  START_MODE="daemon"
fi

# ================================================================ 健康自检

info "健康检查"
HEALTH=""
for _ in 1 2 3 4 5 6 7 8 9 10; do
  HEALTH="$(node -e "
    const http = require('node:http');
    const req = http.get({ host: '127.0.0.1', port: ${PORT}, path: '/api/health', timeout: 4000 }, (res) => {
      let body = '';
      res.on('data', (c) => { body += c; });
      res.on('end', () => process.stdout.write(res.statusCode === 200 ? body : ''));
    });
    req.on('error', () => {});
    req.on('timeout', () => req.destroy());
  " 2>/dev/null || true)"
  [ -n "$HEALTH" ] && break
  sleep 1
done

# ================================================================ 汇总

echo
if [ -n "$HEALTH" ]; then
  info "安装完成，服务运行正常"
  echo "  健康检查：$HEALTH"
else
  warn "安装完成，但健康检查没通过，请按下面的日志命令确认原因"
fi
echo
echo "  访问地址：http://127.0.0.1:$PORT"
if [ "$HOST" = "0.0.0.0" ]; then
  LAN_IP="$(hostname -I 2>/dev/null | awk '{print $1}')"
  [ -n "$LAN_IP" ] && echo "  内网地址：http://${LAN_IP}:$PORT"
fi
echo
if [ "$START_MODE" = "systemd" ]; then
  echo "常用命令："
  echo "  systemctl status cert-monitor.service     查看状态"
  echo "  systemctl restart cert-monitor.service    重启"
  echo "  journalctl -u cert-monitor.service -f     实时日志"
  echo "  改配置：vi ${SYSTEMD_ENV_DIR:-/etc/cert-monitor}/cert-monitor.env && systemctl restart cert-monitor.service"
  echo "  卸载：bash install.sh --uninstall"
else
  echo "常用命令："
  echo "  ./scripts/run-server.sh --status          查看状态"
  echo "  ./scripts/run-server.sh --stop            停止服务"
  echo "  tail -f data/logs/server-$(date +%F).log  实时日志"
fi

if [ "$HOST" = "0.0.0.0" ]; then
  echo
  echo "提示：服务监听在 0.0.0.0，若内网其他人访问不了，检查防火墙："
  echo "  Debian/Ubuntu: sudo ufw allow ${PORT}/tcp"
  echo "  RHEL/CentOS:   sudo firewall-cmd --add-port=${PORT}/tcp --permanent && sudo firewall-cmd --reload"
fi
