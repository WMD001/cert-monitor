#!/usr/bin/env bash
# Linux 一键安装脚本的自动化测试（不依赖 systemd、不需要 root、不需要联网）。
#
# 做法：把 systemctl / id / useradd / journalctl / chown 换成桩，
# 然后验证 install-systemd.sh 的分支判断、unit 文件渲染内容与 systemctl 调用顺序，
# 以及 install.sh 的命令行参数分支。
#
# 用法：
#   bash tests/linux-install-test.sh
#   GITHUB_TOKEN=<token> bash tests/linux-install-test.sh   # 额外测私有仓库克隆
#
# 退出码：0 = 全通过，1 = 有失败

set -uo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SANDBOX="${TMPDIR:-/tmp}/cert-monitor-install-test"
STUB_DIR="$SANDBOX/stubs"
APP_DIR="$SANDBOX/opt/cert-monitor"
UNIT_DIR="$SANDBOX/units"
ENV_FILE="$APP_DIR/cert-monitor.env"
LOG="$SANDBOX/stub.log"

PASS=0
FAIL=0

pass() { PASS=$((PASS + 1)); echo "  PASS  $1"; }
fail() { FAIL=$((FAIL + 1)); echo "  FAIL  $1"; }
check() { if [ "$2" = "$3" ]; then pass "$1"; else fail "$1（期望：$3，实际：$2）"; fi; }
contains() {
  if printf '%s' "$2" | grep -qF -- "$3"; then pass "$1"; else fail "$1（没找到：$3）"; fi
}
not_contains() {
  if printf '%s' "$2" | grep -qF -- "$3"; then fail "$1（不该出现：$3）"; else pass "$1"; fi
}

rm -rf "$SANDBOX"
mkdir -p "$STUB_DIR" "$APP_DIR/server/bin" "$APP_DIR/web/dist" "$APP_DIR/deploy" "$APP_DIR/scripts" \
         "$UNIT_DIR"

# ---------------------------------------------------------------- 造桩

cat > "$STUB_DIR/systemctl" <<'STUB'
#!/usr/bin/env bash
echo "systemctl $*" >> "${STUB_LOG:-/dev/null}"
exit 0
STUB

cat > "$STUB_DIR/id" <<'STUB'
#!/usr/bin/env bash
# 把 id -u 伪装成 root，其余转交真实 id
if [ "$1" = "-u" ]; then echo 0; exit 0; fi
exec /usr/bin/id "$@"
STUB

cat > "$STUB_DIR/useradd" <<'STUB'
#!/usr/bin/env bash
echo "useradd $*" >> "${STUB_LOG:-/dev/null}"
exit 0
STUB

cat > "$STUB_DIR/journalctl" <<'STUB'
#!/usr/bin/env bash
echo "journalctl $*" >> "${STUB_LOG:-/dev/null}"
exit 0
STUB

cat > "$STUB_DIR/chown" <<'STUB'
#!/usr/bin/env bash
# Windows/NTFS 上 chown 不可用，这里只记录调用
echo "chown $*" >> "${STUB_LOG:-/dev/null}"
exit 0
STUB

chmod +x "$STUB_DIR"/*

export PATH="$STUB_DIR:$PATH"
export STUB_LOG="$LOG"
export ALLOWED_APP_DIR_PREFIXES="$SANDBOX/opt"
export SYSTEMD_UNIT_DIR="$UNIT_DIR"

# ---------------------------------------------------------------- 准备被测脚本的依赖

# 用占位产物，不依赖仓库是否已经构建过（bin/ 与 dist/ 都是 gitignore 的，fresh clone 里没有）
printf '#!/bin/sh\necho "test placeholder"\n' > "$APP_DIR/server/bin/cert-monitor"
chmod +x "$APP_DIR/server/bin/cert-monitor"
printf '<!doctype html><html></html>\n' > "$APP_DIR/web/dist/index.html"
cp "$REPO_ROOT/deploy/"* "$APP_DIR/deploy/"
cp "$REPO_ROOT/scripts/backup.mjs" "$APP_DIR/scripts/"

# ---------------------------------------------------------------- 1. 语法检查

echo
echo "[1] shell 语法检查"
for f in install.sh deploy/install-systemd.sh deploy/install-service.sh deploy/uninstall-service.sh scripts/run-server.sh scripts/backup.sh; do
  if bash -n "$REPO_ROOT/$f" 2>/dev/null; then pass "$f 语法正确"; else fail "$f 有语法错误"; fi
done

# ---------------------------------------------------------------- 2. systemd 分支

echo
echo "[2] install-systemd.sh --with-timer"
OUT="$(cd "$REPO_ROOT" && APP_DIR="$APP_DIR" SERVICE_USER=certmon BACKUP_KEEP=30 \
  bash deploy/install-systemd.sh --with-timer 2>&1)"
check "退出码为 0" "$?" "0"

UNIT="$(cat "$UNIT_DIR/cert-monitor.service" 2>/dev/null)"
BACKUP_UNIT="$(cat "$UNIT_DIR/cert-monitor-backup.service" 2>/dev/null)"
ENVFILE="$(cat "$ENV_FILE" 2>/dev/null)"
CALLS="$(cat "$LOG" 2>/dev/null)"

contains "主 unit 指向实际应用目录" "$UNIT" "WorkingDirectory=$APP_DIR"
contains "主 unit 用的是 Go 可执行文件" "$UNIT" "ExecStart=$APP_DIR/server/bin/cert-monitor"
contains "主 unit 指向应用目录内的 env 文件" "$UNIT" "EnvironmentFile=$ENV_FILE"
contains "主 unit 只放行 data 目录可写" "$UNIT" "ReadWritePaths=$APP_DIR/data"
contains "主 unit 使用服务账户" "$UNIT" "User=certmon"
not_contains "unit 里没有残留默认 env 路径" "$UNIT" "EnvironmentFile=/etc/cert-monitor"

contains "备份 unit 指向实际应用目录" "$BACKUP_UNIT" "WorkingDirectory=$APP_DIR"
contains "备份 unit 指向应用目录内的 env 文件" "$BACKUP_UNIT" "EnvironmentFile=$ENV_FILE"
contains "备份 unit 用了自定义保留份数" "$BACKUP_UNIT" "--keep 30"

if [ -f "$ENV_FILE" ]; then pass "env 文件位于应用目录内"; else fail "env 文件位于应用目录内（未找到：$ENV_FILE）"; fi
contains "env 文件里的 DATA_DIR 指向实际数据目录" "$ENVFILE" "DATA_DIR=$APP_DIR/data"

contains "调用了 daemon-reload" "$CALLS" "systemctl daemon-reload"
contains "调用了 enable" "$CALLS" "systemctl enable cert-monitor.service"
contains "调用了 restart" "$CALLS" "systemctl restart cert-monitor.service"
contains "调用了 is-active 检查" "$CALLS" "systemctl is-active --quiet cert-monitor.service"
contains "启用了备份 timer" "$CALLS" "systemctl enable --now cert-monitor-backup.timer"
contains "建了服务账户" "$CALLS" "useradd --system"

# ---------------------------------------------------------------- 3. install.sh 参数分支

echo
echo "[3] install.sh 命令行分支"

expect_fail() {
  local label="$1"; shift
  "$@" >/dev/null 2>&1
  if [ $? -ne 0 ]; then pass "$label 正确报错"; else fail "$label 应该失败却成功了"; fi
}

cd "$REPO_ROOT"
expect_fail "未知参数" bash install.sh --bogus
expect_fail "端口不是数字" bash install.sh --port abc
expect_fail "--dir 缺少取值" bash install.sh --dir
expect_fail "systemd 目录不在允许前缀下" bash install.sh --systemd --dir /home/someone/cert-monitor
expect_fail "systemd 目录在 /root 下" bash install.sh --systemd --dir /root/cert-monitor

if bash install.sh --help >/dev/null 2>&1; then pass "--help 正常输出"; else fail "--help 失败了"; fi
if bash install.sh --help 2>/dev/null | grep -q 'sudo bash install.sh'; then
  pass "--help 里写了 root 用法"
else
  fail "--help 里没写 root 用法"
fi

# ---------------------------------------------------------------- 4. 私有仓库克隆（可选）

echo
echo "[4] 私有仓库带 token 克隆"
TOKEN="${GITHUB_TOKEN:-${GH_TOKEN:-}}"
if [ -z "$TOKEN" ]; then
  echo "  SKIP  没有 GITHUB_TOKEN / GH_TOKEN，跳过"
else
  CLONE_DIR="$SANDBOX/cloned"
  mkdir -p "$SANDBOX/empty"
  if (cd "$SANDBOX/empty" && bash "$REPO_ROOT/install.sh" --no-start --no-systemd \
        --dir "$CLONE_DIR" --token "$TOKEN" >/dev/null 2>&1); then
    pass "带 token 克隆成功"
    [ -d "$CLONE_DIR/.git" ] && pass "克隆保留了 .git（便于后续 git pull 升级）" \
      || fail "克隆没有保留 .git"
  else
    fail "带 token 克隆失败"
  fi
fi

# ---------------------------------------------------------------- 汇总

echo
echo "结果：通过 $PASS 项，失败 $FAIL 项"
if [ "$FAIL" -eq 0 ]; then
  # 默认清掉沙箱；想保留现场排查就设 KEEP_SANDBOX=1
  if [ "${KEEP_SANDBOX:-0}" != "1" ]; then
    rm -rf "$SANDBOX"
  else
    echo "沙箱保留在：$SANDBOX"
  fi
  exit 0
fi
echo "沙箱保留在：$SANDBOX"
exit 1
