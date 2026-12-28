# Node 后端脚本待改造清单

目标：后端与运维辅助能力全部收敛到 Go（辅以 shell / PowerShell 薄包装），彻底移除后端侧的 Node 脚本与根目录 npm 编排；前端 `web/` 的 React + Vite 构建仍保留 Node。

## 一、Node 脚本清单与功能映射

| # | 文件 | 原功能 | 替代方案 | 状态 |
|---|------|--------|----------|------|
| 1 | `scripts/backup.mjs` | 用 `node:sqlite` 只读打开 SQLite，执行 `VACUUM INTO` 生成一致性快照；`PRAGMA integrity_check` 校验；按 `mon_backup_keep` / `MON_BACKUP_KEEP` / `--keep` 清理旧备份；导出 `loadYamlConfig()` 供 `run-server.mjs` 使用 | Go 后端新增 `cert-monitor backup` 子命令（复用 `modernc.org/sqlite` 与 `config.Load`），兼容 `--out` / `--db` / `--keep`；`mon_backup_keep` 纳入 Go 配置体系 | 已完成（已删除） |
| 2 | `scripts/run-server.mjs` | 守护进程：子进程异常退出后指数退避重启（10s→5min）、连续运行 300s 重置退避；stdout/stderr 按天切分到 `data/logs/`；按 `mon_log_keep_days` / `MON_LOG_KEEP_DAYS` 清理旧日志；`data/server.pid` 与 `--detach` / `--stop` / `--status` | 移除 Node 守护逻辑；Linux 由 systemd `Restart=always` + journald 负责重启与日志，Windows 由计划任务 + `run-server.ps1` 直接拉起 Go 二进制 | 已完成（已删除） |
| 3 | `scripts/build-server.mjs` | 检查 Go >= 1.23.0，执行 `go -C server build -trimpath -ldflags '-s -w' -o server/bin/cert-monitor[.exe] ./cmd/cert-monitor`，支持 `--debug` | 新增 `scripts/build-server.sh` 与 `scripts/build-server.ps1` 实现相同逻辑 | 已完成（已删除） |
| 4 | `scripts/backup.sh` | Linux/macOS 备份包装脚本，硬编码 `KEEP=14` 并透传 `--keep` / `--out` / `--db` | 改为调用 Go 二进制 `backup` 子命令，不再硬编码 `--keep`，让配置生效 | 已完成 |
| 5 | `scripts/backup.ps1` | Windows 备份包装脚本，硬编码 `-Keep 14` 并透传 `-Out` / `-DbPath` | 改为调用 Go 二进制 `backup` 子命令，不再硬编码 `--keep` | 已完成 |
| 6 | `scripts/run-server.sh` | 调用 `run-server.mjs` 的 Linux 包装脚本，处理 `--log-keep-days` | 改为直接启动 Go 二进制 | 已完成 |
| 7 | `scripts/run-server.ps1` | 调用 `run-server.mjs` 的 Windows 包装脚本 | 改为直接启动 Go 二进制 | 已完成 |
| 8 | `scripts/install-task.ps1` | 注册 Windows 登录自启计划任务，执行 `run-server.ps1`，前置检查 Node | 去掉 Node 前置检查，直接启动 Go 二进制 | 已完成 |
| 9 | `package.json`（根目录） | npm workspaces 编排 `dev`（concurrently 同启 Go+Web）、`build:server`、`start`、`test:server`、`typecheck:server` 等 | 删除根目录 npm 编排；改为 `scripts/build-server.*` 与文档中的 Go/Web 分列命令 | 已完成（已删除） |
| 10 | `package-lock.json`（根目录） | 根目录 workspace 锁文件 | 删除；在 `web/` 生成独立 `web/package-lock.json` | 已完成（已删除） |

## 二、受影响的配置、部署与文档

| 文件 | 涉及内容 | 改造要点 | 状态 |
|------|----------|----------|------|
| `deploy/cert-monitor-backup.service` | `ExecStart=/usr/bin/node ... backup.mjs --keep 14` | 改为 `cert-monitor backup`，去掉硬编码 `--keep`，保留 `MON_CONFIG_FILE` 使其读取 `mon_backup_keep` | 已完成 |
| `deploy/install-systemd.sh` | 强制检查 Node >= 22.13.0、写入 `NODE_BIN`、渲染 `/usr/bin/node` 与 `--keep 14` | 移除 Node 检查与渲染；把安装时的 `MON_BACKUP_KEEP` 写入生成的 `cert-monitor.yml` | 已完成 |
| `tests/linux-install-test.sh` | 复制 `backup.mjs`、断言备份 unit 的 `node` 与 `--keep 30` | 同步新断言，不再依赖 Node，并断言 `scripts/` 无 `.mjs` 文件 | 已完成 |
| `server/internal/config/config.go` | 未纳管 `mon_backup_keep` | 新增 `BackupKeep` 字段（默认 14）与 `mon_backup_keep` 键，补充单测 | 已完成 |
| `server/go.mod` | `gopkg.in/yaml.v3` 误标 `// indirect` | 改为直接依赖 | 已完成 |
| `README.md` / `DEPLOY.md` | Node 运行时要求、Node 脚本调用示例、`monitor/` 目录名 | 更新为纯 Go 后端命令与配置口径 | 已完成 |

## 三、已删除清单

- `scripts/backup.mjs`
- `scripts/run-server.mjs`
- `scripts/build-server.mjs`
- `package.json`（根目录）
- `package-lock.json`（根目录）

保留：`web/package.json`、`web/package-lock.json`（仅前端构建需要 Node）。
