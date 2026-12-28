#!/usr/bin/env bash
# Linux 服务化脚本的自动化测试（不依赖 systemd、不需要 root、不需要联网）。
#
# 做法：把 systemctl / id / useradd / journalctl / chown 换成桩，
# 然后验证 install-systemd.sh 的分支判断、unit 文件渲染内容与 systemctl 调用顺序，
# 并校验部署脚本不会自动从网络下载工具链或依赖。
#
# 用法：
#   bash tests/linux-install-test.sh
#
# 退出码：0 = 全通过，1 = 有失败

set -uo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SANDBOX="${TMPDIR:-/tmp}/cert-monitor-install-test"
STUB_DIR="$SANDBOX/stubs"
APP_DIR="$SANDBOX/opt/cert-monitor"
UNIT_DIR="$APP_DIR/systemd"
CONFIG_FILE="$APP_DIR/cert-monitor.yml"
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

# ---------------------------------------------------------------- 准备被测脚本的依赖

# 用占位产物，不依赖仓库是否已经构建过（bin/ 与 dist/ 都是 gitignore 的，fresh clone 里没有）
printf '#!/bin/sh\necho "test placeholder"\n' > "$APP_DIR/server/bin/cert-monitor"
chmod +x "$APP_DIR/server/bin/cert-monitor"
printf '<!doctype html><html></html>\n' > "$APP_DIR/web/dist/index.html"
cp "$REPO_ROOT/deploy/"* "$APP_DIR/deploy/"

# ---------------------------------------------------------------- 1. 语法检查

echo
echo "[1] shell 语法检查"
for f in deploy/install-systemd.sh deploy/install-service.sh deploy/uninstall-service.sh scripts/build-server.sh scripts/run-server.sh scripts/backup.sh; do
  if bash -n "$REPO_ROOT/$f" 2>/dev/null; then pass "$f 语法正确"; else fail "$f 有语法错误"; fi
done

# ---------------------------------------------------------------- 2. systemd 分支

echo
echo "[2] install-systemd.sh --with-timer"
OUT="$(cd "$REPO_ROOT" && APP_DIR="$APP_DIR" SERVICE_USER=certmon MON_BACKUP_KEEP=30 \
  bash deploy/install-systemd.sh --with-timer 2>&1)"
check "退出码为 0" "$?" "0"

UNIT="$(cat "$UNIT_DIR/cert-monitor.service" 2>/dev/null)"
BACKUP_UNIT="$(cat "$UNIT_DIR/cert-monitor-backup.service" 2>/dev/null)"
CONFIGFILE="$(cat "$CONFIG_FILE" 2>/dev/null)"
CALLS="$(cat "$LOG" 2>/dev/null)"

contains "主 unit 指向实际应用目录" "$UNIT" "WorkingDirectory=$APP_DIR"
contains "主 unit 用的是 Go 可执行文件" "$UNIT" "ExecStart=$APP_DIR/server/bin/cert-monitor"
contains "主 unit 指向应用目录内的 YAML 配置" "$UNIT" "Environment=MON_CONFIG_FILE=$CONFIG_FILE"
contains "主 unit 只放行 data 目录可写" "$UNIT" "ReadWritePaths=$APP_DIR/data"
contains "主 unit 使用服务账户" "$UNIT" "User=certmon"
not_contains "unit 里没有残留 EnvironmentFile" "$UNIT" "EnvironmentFile="
not_contains "unit 不限制家目录下的应用目录" "$UNIT" "ProtectHome="

contains "备份 unit 指向实际应用目录" "$BACKUP_UNIT" "WorkingDirectory=$APP_DIR"
contains "备份 unit 指向应用目录内的 YAML 配置" "$BACKUP_UNIT" "Environment=MON_CONFIG_FILE=$CONFIG_FILE"
contains "备份 unit 调用 Go 二进制的 backup 子命令" "$BACKUP_UNIT" "ExecStart=$APP_DIR/server/bin/cert-monitor backup"
not_contains "备份 unit 不依赖 Node.js" "$BACKUP_UNIT" "/usr/bin/node"
not_contains "备份 unit 不硬编码 --keep" "$BACKUP_UNIT" "--keep"

if [ -f "$CONFIG_FILE" ]; then pass "YAML 配置位于应用目录内"; else fail "YAML 配置位于应用目录内（未找到：$CONFIG_FILE）"; fi
contains "YAML 里的 mon_data_dir 为应用目录内相对路径" "$CONFIGFILE" "mon_data_dir: data"
not_contains "YAML 未写死 /opt/cert-monitor" "$CONFIGFILE" "/opt/cert-monitor"
contains "YAML 里的 mon_backup_keep 采用安装时的保留份数" "$CONFIGFILE" "mon_backup_keep: 30"

UNIT_FILE="$UNIT_DIR/cert-monitor.service"
if [ -f "$UNIT_FILE" ]; then pass "主 unit 文件位于应用目录内"; else fail "主 unit 文件位于应用目录内（未找到：$UNIT_FILE）"; fi
contains "通过 systemctl link 注册应用目录内的 unit" "$CALLS" "systemctl link $UNIT_FILE"
contains "调用了 daemon-reload" "$CALLS" "systemctl daemon-reload"
contains "调用了 enable" "$CALLS" "systemctl enable cert-monitor.service"
contains "调用了 restart" "$CALLS" "systemctl restart cert-monitor.service"
contains "调用了 is-active 检查" "$CALLS" "systemctl is-active --quiet cert-monitor.service"
contains "启用了备份 timer" "$CALLS" "systemctl enable --now cert-monitor-backup.timer"
contains "建了服务账户" "$CALLS" "useradd --system"
not_contains "没有写系统 crontab" "$CALLS" "crontab"

# ---------------------------------------------------------------- 3. 禁止自动拉取源码之外的东西与写外部配置

echo
echo "[3] 部署脚本不包含自动下载动作或应用目录外的配置写入"

for f in deploy/install-systemd.sh deploy/install-service.sh deploy/uninstall-service.sh scripts/run-server.sh; do
  if grep -vE '^[[:space:]]*(#|echo)' "$REPO_ROOT/$f" | grep -qE '(^|[^[:alnum:]_])(curl|wget|apt-get|apt|dnf|yum|apk|pacman|zypper|npm|go install|Invoke-WebRequest|irm)([^[:alnum:]_]|$)'; then
    fail "$f 含自动安装/下载命令"
  else
    pass "$f 不自动下载工具链或依赖"
  fi
  if grep -vE '^[[:space:]]*(#|echo)' "$REPO_ROOT/$f" | grep -qE '(^|[^[:alnum:]_])(crontab|/etc/cert-monitor|/etc/systemd/system|/opt/cert-monitor)([^[:alnum:]_]|$)'; then
    fail "$f 含应用目录外的配置路径或 crontab"
  else
    pass "$f 不写应用目录外的配置文件"
  fi
done

if grep -q '/opt/cert-monitor' "$REPO_ROOT/deploy/cert-monitor.yml.example" "$REPO_ROOT/deploy/cert-monitor.service" "$REPO_ROOT/deploy/cert-monitor-backup.service"; then
  fail "配置模板与 unit 模板未写死 /opt/cert-monitor"
else
  pass "配置模板与 unit 模板未写死 /opt/cert-monitor"
fi

if find "$REPO_ROOT/scripts" -maxdepth 1 -name '*.mjs' | grep -q .; then
  fail "scripts/ 下已无 Node(.mjs) 脚本"
else
  pass "scripts/ 下已无 Node(.mjs) 脚本"
fi

# ---------------------------------------------------------------- 4. Release 包就地安装、数据复用与卸载

echo
echo "[4] install-service.sh 与 uninstall-service.sh"
RELEASE_DIR="$SANDBOX/release-pkg"
mkdir -p "$RELEASE_DIR/server/bin" "$RELEASE_DIR/web/dist"
printf '\x7fELF fake binary' > "$RELEASE_DIR/server/bin/cert-monitor"
chmod 755 "$RELEASE_DIR/server/bin/cert-monitor"
printf '<!doctype html><html></html>\n' > "$RELEASE_DIR/web/dist/index.html"
cp "$REPO_ROOT/deploy/cert-monitor.yml.example" "$RELEASE_DIR/"
cp "$REPO_ROOT/deploy/install-service.sh" "$REPO_ROOT/deploy/uninstall-service.sh" "$RELEASE_DIR/"

# 默认就地安装：解压目录即应用目录，不改 APP_DIR
OUT="$(bash "$RELEASE_DIR/install-service.sh" 2>&1)"
check "install-service.sh 默认就地安装退出码为 0" "$?" "0"
REL_UNIT="$RELEASE_DIR/systemd/cert-monitor.service"
REL_CONFIG="$RELEASE_DIR/cert-monitor.yml"
REL_DATA="$RELEASE_DIR/data"
if grep -qE '(chmod (755|\+x) "\$DST_BIN"|install -m 755)' "$REPO_ROOT/deploy/install-service.sh"; then
  pass "安装脚本为二进制设置执行权限"
else
  fail "安装脚本为二进制设置执行权限"
fi
if [ -f "$REL_UNIT" ]; then pass "Release unit 位于应用目录内"; else fail "Release unit 位于应用目录内（未找到：$REL_UNIT）"; fi
REL_UNIT_CONTENT="$(cat "$REL_UNIT" 2>/dev/null)"
contains "Release unit 指向应用目录内的 YAML" "$REL_UNIT_CONTENT" "Environment=MON_CONFIG_FILE=$REL_CONFIG"
not_contains "Release unit 无 EnvironmentFile" "$REL_UNIT_CONTENT" "EnvironmentFile="
not_contains "Release unit 不限制家目录" "$REL_UNIT_CONTENT" "ProtectHome="
contains "Release unit 指向应用目录内的数据目录" "$REL_UNIT_CONTENT" "ReadWritePaths=$REL_DATA"
contains "Release 安装通过 systemctl link 注册" "$(cat "$LOG")" "systemctl link $REL_UNIT"
if [ -f "$REL_CONFIG" ]; then pass "Release YAML 配置位于应用目录内"; else fail "Release YAML 配置位于应用目录内（未找到：$REL_CONFIG）"; fi
contains "Release YAML 的 mon_data_dir 为相对路径" "$(cat "$REL_CONFIG" 2>/dev/null)" "mon_data_dir: data"

# 已有配置与数据时再次安装：必须沿用，不重建到别处、不覆盖
printf 'existing-db-sentinel\n' > "$REL_DATA/cert-monitor.db"
printf 'mon_port: 8123\nmon_data_dir: data\n' > "$REL_CONFIG"
: > "$LOG"
OUT="$(bash "$RELEASE_DIR/install-service.sh" 2>&1)"
check "已有数据再次安装退出码为 0" "$?" "0"
if [ "$(cat "$REL_DATA/cert-monitor.db")" = "existing-db-sentinel" ]; then pass "已有数据库保持不变"; else fail "已有数据库保持不变"; fi
contains "已有配置保持不变" "$(cat "$REL_CONFIG")" "mon_port: 8123"
contains "已有数据时 unit 仍指向同一应用目录" "$(cat "$REL_UNIT")" "Environment=MON_CONFIG_FILE=$REL_CONFIG"

: > "$LOG"
OUT="$(bash "$RELEASE_DIR/uninstall-service.sh" 2>&1)"
check "uninstall-service.sh 退出码为 0" "$?" "0"
contains "卸载时解除 systemd 注册" "$(cat "$LOG")" "systemctl unlink cert-monitor.service"
if [ -f "$REL_UNIT" ] && [ -f "$REL_CONFIG" ] && [ -f "$REL_DATA/cert-monitor.db" ]; then pass "卸载保留应用目录内的 unit、YAML 与数据"; else fail "卸载保留应用目录内的 unit、YAML 与数据"; fi

: > "$LOG"
OUT="$(APP_DIR="$APP_DIR" bash "$REPO_ROOT/deploy/install-systemd.sh" --uninstall 2>&1)"
check "install-systemd.sh --uninstall 退出码为 0" "$?" "0"
contains "源码部署卸载时解除 systemd 注册" "$(cat "$LOG")" "systemctl unlink cert-monitor.service"
if [ -f "$UNIT_FILE" ] && [ -f "$CONFIG_FILE" ]; then pass "源码部署卸载保留应用目录内的 unit 与 YAML"; else fail "源码部署卸载保留应用目录内的 unit 与 YAML"; fi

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
