# 部署手册（证书监控服务）

本项目是一个单进程部署的 HTTPS 证书监控系统：后端（Go 单二进制）同时托管前端（React 构建产物）。
本文件覆盖构建顺序、启动方式、环境变量、备份恢复、日志轮转、数据保留与故障排查。

> 运行环境：**Go >= 1.23**（构建后端用）、**Node.js >= 22.13.0**（构建前端与跑备份 / 守护脚本用）。
> 产出的服务端二进制运行时**只依赖操作系统**，不需要 Node.js，也不需要 CGO / gcc。
> 项目无 Docker 依赖，全部以本机进程方式运行。

---

## 1. 构建顺序（必须先构建再启动）

**后端启动时只有在 `web/dist` 存在时才会注册静态路由**，否则访问 `/` 会直接 404。
因此标准顺序是：

```powershell
# 在项目根目录
npm install
npm run build          # 先构建 server/bin/cert-monitor 与 web/dist
npm start              # 再启动后端
```

`npm run build` 等价于依次执行：

| 工作区 | 命令 | 产物 |
| --- | --- | --- |
| `server` | `go build ./cmd/cert-monitor` | `server/bin/cert-monitor`（Windows 上带 `.exe`） |
| `web` | `vite build` | `web/dist/` |

校验产物是否齐全：

```powershell
Test-Path .\server\bin\cert-monitor.exe   # 应为 True
Test-Path .\web\dist\index.html           # 应为 True
```

> 后端只有一个外部依赖（`modernc.org/sqlite`，纯 Go 实现），首次构建会自动下载。
> 想完全脱离 npm 只编后端，用 `npm run build:server`（等价于 `node scripts/build-server.mjs`），
> 或直接 `go -C server build -o bin/cert-monitor ./cmd/cert-monitor`。

---

## 2. 启动方式

### 2.1 开发模式（前后端分离，带热更新）

```powershell
npm run dev
```

- 后端：`go run ./cmd/cert-monitor`，默认 http://127.0.0.1:7071
- 前端：Vite 开发服务器（默认 http://127.0.0.1:5173），接口反向代理到后端

### 2.2 生产模式（单进程）

```powershell
npm run build
npm start
```

等价于 `node scripts/run-server.mjs`（守护脚本）拉起 `server/bin/cert-monitor`。
后端同时提供 API 与前端静态资源，访问 http://127.0.0.1:7071 即可。

> 想跳过 Node 守护脚本直接跑二进制也可以：
> `.\server\bin\cert-monitor.exe`（Linux 上是 `./server/bin/cert-monitor`）。
> 守护脚本负责崩溃自动重启 + 日志按天切分 + pid 文件，机器上直接跑二进制则这三样都没有。

### 2.3 守护脚本（推荐用于长期运行）

守护脚本负责三件事：**进程守护**（崩溃自动重启）、**日志按天切分**、**pid 文件**。

```powershell
# 前台运行守护进程（Ctrl+C 停止）
.\scripts\run-server.ps1

# 后台运行，立即返回
.\scripts\run-server.ps1 -Detach

# 查看运行状态
.\scripts\run-server.ps1 -Status

# 停止服务
.\scripts\run-server.ps1 -Stop
```

Linux / macOS：

```bash
./scripts/run-server.sh            # 前台
./scripts/run-server.sh --detach   # 后台
./scripts/run-server.sh --status
./scripts/run-server.sh --stop
```

守护行为说明：

- 子进程退出后自动重启，**重启间隔至少 10 秒并逐次增大**（10s → 20s → 40s → 80s → 160s → 最长 5 分钟），
  避免崩溃循环把磁盘写满；进程连续稳定运行超过 5 分钟后退避重新从 10 秒开始。
- 守护脚本本身是 Node 写的（`scripts/run-server.mjs`），但**被守护的服务是 Go 可执行文件**，
  启动前会检查 `web/dist` 与 `server/bin/cert-monitor`，缺失时直接报错并提示先执行 `npm run build`。
- pid 文件：`data/server.pid`（JSON，含守护进程 pid 与服务进程 pid），停止/查看状态都基于它。

### 2.4 Windows 开机自启（可选）

```powershell
# 注册登录时自动启动的计划任务（可重复执行，重复执行即覆盖）
powershell -ExecutionPolicy Bypass -File .\scripts\install-task.ps1

# 卸载
powershell -ExecutionPolicy Bypass -File .\scripts\install-task.ps1 -Uninstall
```

任务使用任务计划程序（`Register-ScheduledTask`）注册为「登录时」触发，执行 `scripts\run-server.ps1`。
注册脚本会检查 node 是否可用、后端二进制与前端产物是否已构建，并以中文给出明确错误；重复执行不会产生重复任务。

### 2.5 Linux + systemd（Linux 机器上的推荐方式）

Linux 上不要用 `run-server.sh` 那套自带守护的脚本——**systemd 本身就提供进程守护与日志轮转**，
用它更干净：崩溃自动重启由 `Restart=always` 负责，日志直接进 journald（不用自己切文件）。

#### 一条命令搞定（推荐）

```bash
sudo bash install.sh
```

这一条命令包含下面「第 1～3 步」的全部内容：自动补齐 git / curl / Node.js / Go、拉源码、
`npm ci`、构建、建服务账户、在应用目录生成 env、装 unit、授权数据目录、启用并启动服务、
启用每日备份定时任务，最后自动做一次 `/api/health` 自检。

私有仓库要先 clone（见 README「私有仓库怎么装」）；公开仓库直接一行命令即可：

```bash
curl -fsSL https://raw.githubusercontent.com/WMD001/cert-monitor/main/install.sh | bash
```

或先 clone 再跑：

```bash
git clone https://github.com/WMD001/cert-monitor.git ~/cert-monitor
cd ~/cert-monitor && sudo bash install.sh
```

常用参数：

```bash
sudo bash install.sh --port 3100        # 换端口
sudo bash install.sh --host 0.0.0.0      # 允许内网访问
sudo bash install.sh --dir /srv/cert-monitor   # 换安装目录
sudo bash install.sh --no-systemd        # 不用 systemd，用自带守护脚本
sudo bash install.sh --uninstall         # 卸载（保留数据）
```

#### 手工分步（需要自己控制每一步时）

##### 第 1 步：把项目放到机器上

```bash
sudo mkdir -p /opt/cert-monitor
sudo cp -r <本地项目目录>/. /opt/cert-monitor/
cd /opt/cert-monitor
sudo npm install
sudo npm run build          # 必须先构建：缺 web/dist 时访问 / 会 404
```

> 构建需要 Go >= 1.23（没有的话 `install.sh` 会自动装）与 Node.js >= 22.13.0（构建前端用）。
> 应用目录必须在 `/opt` 或 `/srv` 下面。unit 里开了 `ProtectHome=true`，
> 家目录（`/home/*`、`/root/*`）下的路径服务读不到。
> 确实要放别处时，可以用 `ALLOWED_APP_DIR_PREFIXES` 环境变量放宽这个限制。

##### 第 2 步：装成 systemd 服务

```bash
cd /opt/cert-monitor
sudo ./deploy/install-systemd.sh                 # 建账户、放 unit、授权数据目录、启用并启动
sudo ./deploy/install-systemd.sh --with-timer    # 顺带装每日凌晨 3 点的备份定时任务（systemd timer）
sudo ./deploy/install-systemd.sh --with-cron     # 顺带装每日备份定时任务（老式 crontab）
```

脚本做的事：

| 步骤 | 说明 |
| --- | --- |
| 前置检查 | Node 版本 >= 22.13.0（备份脚本用）、`server/bin/cert-monitor` 与 `web/dist/index.html` 存在、应用目录在允许的前缀下 |
| 服务账户 | 建系统账户 `certmon`（nologin 登录） |
| 数据目录 | 建 `/opt/cert-monitor/data` 并授权给该账户 |
| 环境变量 | 生成应用目录内的 `$APP_DIR/cert-monitor.env`（已存在则保留并校正数据路径），权限 640 |
| unit 文件 | 装到 `/etc/systemd/system/cert-monitor.service`，路径按实际目录改写 |
| 备份定时 | `--with-timer` 时启用 `cert-monitor-backup.timer`；`--with-cron` 时加一条 `0 3 * * *` 的 crontab |

卸载：`sudo ./deploy/install-systemd.sh --uninstall`（停服务、删 unit，**保留应用目录内的 env 与数据**）。

##### 第 3 步：改配置

```bash
sudo vi /opt/cert-monitor/cert-monitor.env
sudo systemctl restart cert-monitor.service
```

#### 用 Release 压缩包安装（无需 Go / Node）

从 [Releases](https://github.com/WMD001/cert-monitor/releases) 下载 `cert-monitor-linux.tar.gz`：

```bash
tar -xzf cert-monitor-linux.tar.gz
cd cert-monitor-linux
sudo ./install-service.sh
# 自定义应用目录：sudo APP_DIR=/srv/cert-monitor ./install-service.sh
```

脚本按 CPU 架构选用包内 amd64 / arm64 的 Linux 静态二进制，自动创建 `certmon` 账户，
把二进制、`web/dist`、env 配置与 `data/` 全部放进应用目录，仅把 unit 写到
`/etc/systemd/system/cert-monitor.service` 并启用启动；运行时不需要 Node.js / Go / gcc。
仓库中对应脚本为 `deploy/install-service.sh` 与 `deploy/uninstall-service.sh`。

卸载：`sudo ./uninstall-service.sh`（停服并移除 unit，保留应用目录内的 env 与数据）。

#### 日常运维命令

```bash
systemctl status cert-monitor.service         # 状态
systemctl restart cert-monitor.service        # 重启
journalctl -u cert-monitor.service -f         # 实时日志
journalctl -u cert-monitor.service -p err     # 只看错误
journalctl -u cert-monitor.service --since today
systemctl list-timers cert-monitor-backup.timer   # 备份定时任务状态
systemctl start cert-monitor-backup.service       # 立刻手动备份一次
```

#### 几个 Linux 特有的注意点

- **日志不用自己管**：走 systemd 时 stdout/stderr 进 journald，轮转由 journald 负责，
  `data/logs/` 不会再产生文件（那套按天切分只在用 `run-server.sh` 自带守护时才生效）。
- **文件权限**：`ProtectSystem=strict` 让整个系统只读，只有 `data` 目录可写。
  升级后如果新加了要写盘的目录，记得同步改 unit 里的 `ReadWritePaths=`。
- **不要用 root 跑**：unit 里固定用 `certmon` 账户。手动 `npm start` 时也建议用普通账户。
- **防火墙**：只在本机访问不用管；要给内网同事用，按需放行端口
  （`sudo firewall-cmd --add-port=7071/tcp --permanent && sudo firewall-cmd --reload`，
  Debian/Ubuntu 用 `sudo ufw allow 7071/tcp`）。
- **SELinux**（RHEL/CentOS/Fedora）：若日志里出现权限拒绝，
  `sudo semanage fcontext -a -t var_lib_t '/opt/cert-monitor/data(/.*)?' && sudo restorecon -Rv /opt/cert-monitor/data`。
- **备份**：`--with-timer` 装的定时任务等价于每天凌晨 3 点执行
  `/usr/bin/node /opt/cert-monitor/scripts/backup.mjs --keep 14`，
  备份落在 `data/backups/`，只保留最近 14 份。恢复步骤见第 4 节。

---

## 3. 环境变量清单

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `PORT` | `7071` | 后端监听端口 |
| `HOST` | `127.0.0.1` | 监听地址；需要内网访问时设为 `0.0.0.0` |
| `DATA_DIR` | `<仓库>/data` | 数据目录（日志、备份、pid 文件都在这里） |
| `DB_PATH` | `<DATA_DIR>/cert-monitor.db` | SQLite 数据库文件路径 |
| `LOG_LEVEL` | `info` | 日志级别（`fatal`/`error`/`warn`/`info`/`debug`/`trace`/`silent`），语义与原 pino 版本一致。低于该级别的日志不输出 |
| `BASE_URL` | 空 | 对外可访问的站点根地址，用于通知消息里附带回到面板的链接，例如 `http://127.0.0.1:7071`；留空则不带链接 |
| `ALLOW_PRIVATE_TARGETS` | `true` | 是否允许检测内网/私网地址；对外开放时应设为 `false` |
| `CORS_ORIGINS` | 空 | 允许跨域访问的来源白名单，多个用逗号分隔；留空即完全关闭 CORS |
| `RETENTION_CERTIFICATES_DAYS` | `180` | 证书采集记录保留天数；`0` 或负数表示不清理 |
| `RETENTION_EVENTS_DAYS` | `90` | 事件记录保留天数；`0` 或负数表示不清理 |
| `RETENTION_NOTIFICATION_LOGS_DAYS` | `30` | 推送日志保留天数；`0` 或负数表示不清理 |
| `RETENTION_CLEANUP_INTERVAL_MS` | `21600000`（6 小时） | 历史数据清理的执行间隔（毫秒） |
| `EMAIL_TIMEOUT_MS` | `15000` | 邮件渠道的连接与收发超时 |
| `BASE_PATH` | `/` | **构建时**变量：前端资源根路径，挂在子路径下时用（如 `/cert-monitor/`） |
| `VITE_API_BASE` | `/api` | **构建时**变量：前端调用接口的根路径，子路径部署时可覆盖 |

另有脚本专用变量：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `BACKUP_KEEP` | `14` | 备份保留份数（等价于 `--keep`） |
| `LOG_KEEP_DAYS` | `30` | 日志保留天数（等价于 `--log-keep-days`） |

示例（PowerShell）：

```powershell
$env:PORT = '3100'
$env:HOST = '0.0.0.0'
$env:BASE_URL = 'http://192.168.1.10:3100'
$env:RETENTION_EVENTS_DAYS = '180'
npm start
```

---

## 4. 备份与恢复

### 4.1 为什么不能只复制 `.db` 文件

数据库跑在 **WAL 模式**下：已提交的数据可能还留在 `cert-monitor.db-wal` 里，
只复制 `cert-monitor.db` 会得到一份**落后于线上**的文件（甚至丢掉刚产生的记录）。
要拿到一致快照，只有两种正确做法：

1. `VACUUM INTO '目标文件'`（本项目脚本采用的方式，产出**单文件**自洽快照）；
2. 同时复制 `.db`、`-wal`、`-shm` 三个文件（恢复时必须放在一起，且顺序要一致）。

> 结论：**不要用文件复制的方式做备份**，请使用下面的备份脚本。

### 4.2 执行备份

```powershell
# 默认备份到 data\backups\cert-monitor-<YYYYMMDD-HHmmss>.db，保留最近 14 份
.\scripts\backup.ps1

# 保留最近 30 份
.\scripts\backup.ps1 -Keep 30

# 指定输出路径
.\scripts\backup.ps1 -Out D:\backup\cert-monitor-2026-12-25.db
```

Linux / macOS：

```bash
./scripts/backup.sh
./scripts/backup.sh --keep 30
./scripts/backup.sh --out /var/backups/cert-monitor.db
```

也可以直接调用 Node 脚本（零依赖，`scripts/backup.mjs`）：

```bash
node scripts/backup.mjs --keep 30 --out /path/to/backup.db
```

脚本要点：

- 以**只读**方式打开线上库，用 `VACUUM INTO` 生成一致性快照；服务运行中（库被占用）也能正常备份。
- 备份完成后立即做 `PRAGMA integrity_check` 校验，并打印表数量与监控项条数。
- 自动清理旧备份，只保留最近 N 份（按文件名时间戳排序，只删 `cert-monitor-<时间戳>.db` 命名的文件）。
- 目标文件已存在时会报错退出（`VACUUM INTO` 不允许覆盖），不会破坏已有文件。

备份文件清单示例：

```
data/backups/cert-monitor-20261225-151834.db   53 KB   完整性 ok
```

### 4.3 从备份恢复（**必须先停服**）

> **恢复前必须停止服务**，否则运行中的进程会继续写 WAL / 持有文件句柄，
> 恢复出来的库会被旧数据覆盖，甚至损坏。

```powershell
# 1) 停服（二选一）
.\scripts\run-server.ps1 -Stop
# 或直接结束占用端口的进程
Get-NetTCPConnection -LocalPort 7071 -State Listen | ForEach-Object { Stop-Process -Id $_.OwningProcess }

# 2) 备份当前库（保险起见，可选）
.\scripts\backup.ps1 -Out D:\backup\before-restore.db

# 3) 用备份覆盖数据库文件，并清掉残留的 WAL/SHM
$backup = 'D:\workspace_owner\monitor\data\backups\cert-monitor-20261225-151834.db'
Copy-Item $backup '.\data\cert-monitor.db' -Force
Remove-Item '.\data\cert-monitor.db-wal','.\data\cert-monitor.db-shm' -ErrorAction SilentlyContinue

# 4) 重启
npm start
```

Linux / macOS 的对应命令：

```bash
./scripts/run-server.sh --stop
cp data/backups/cert-monitor-20261225-151834.db data/cert-monitor.db
rm -f data/cert-monitor.db-wal data/cert-monitor.db-shm
npm start
```

> 注意：第 3 步中删除 `-wal` / `-shm` 是必须的——
> 旧 WAL 里残留的数据与恢复出来的库不一致，会让数据库回到「备份之前」的状态。

---

## 5. 日志位置与轮转策略

| 内容 | 位置 |
| --- | --- |
| 守护脚本运行时的日志 | `data/logs/server-YYYY-MM-DD.log` |
| 错误与堆栈 | `data/logs/server-error-YYYY-MM-DD.log` |
| 旧版直连重定向的日志 | `data/server.log`、`data/server-error.log`（不再增长，历史文件可自行删除） |

轮转规则：

- **按天切分**：文件名带日期，跨天时守护进程自动切换到新日期的文件，旧文件保留不动。
- **按级别分流**：后端的 `debug`/`info` 走 stdout（落进 `server-*.log`），
  `warn`/`error`/`fatal` 走 stderr（落进 `server-error-*.log`）。
- **自动清理**：超过保留天数的旧日志会被删除，默认 **30 天**；只匹配 `server-<日期>.log` /
  `server-error-<日期>.log` 两种命名，其它文件一律不动。
- 自定义保留天数：

```powershell
.\scripts\run-server.ps1 -LogKeepDays 14
```

```bash
./scripts/run-server.sh --log-keep-days 14
```

查看日志：

```powershell
Get-Content .\data\logs\server-2026-12-25.log -Encoding UTF8 -Tail 100
Get-Content .\data\logs\server-error-2026-12-25.log -Encoding UTF8 -Tail 100
```

> 提示：Windows PowerShell 5.1 读取 UTF-8 日志请显式加 `-Encoding UTF8`，否则中文会显示为乱码。

---

## 6. 数据保留策略

历史表只增不减，服务内置清理任务：**启动时先清理一次，之后每 6 小时执行一次**；
清理失败只记录日志，**不会影响调度与检测**（异常被捕获并打印到错误日志）。

| 表 | 依据字段 | 默认保留 | 环境变量 |
| --- | --- | --- | --- |
| `certificates`（证书采集记录） | `fetched_at` | 180 天 | `RETENTION_CERTIFICATES_DAYS` |
| `events`（事件记录） | `created_at` | 90 天 | `RETENTION_EVENTS_DAYS` |
| `notification_logs`（推送日志） | `created_at` | 30 天 | `RETENTION_NOTIFICATION_LOGS_DAYS` |

- 天数设为 **0 或负数** 表示**不清理**该表（永久保留）。
- 清理间隔：`RETENTION_CLEANUP_INTERVAL_MS`，默认 6 小时（21600000 毫秒）。
- 手动触发一次清理：把间隔调小后重启，或直接执行下面的 SQL：

```bash
# 用仓库里自带的备份脚本触发一次清理，或直接用 sqlite3 执行 SQL
sqlite3 data/cert-monitor.db "DELETE FROM certificates WHERE fetched_at < datetime('now','-180 days');"
```

> 也可以直接用后端自带的清理逻辑：把 `RETENTION_CLEANUP_INTERVAL_MS` 调小后重启，
> 或在服务已停止时用 `sqlite3` 命令执行上面的 SQL。

---

## 7. 健康探针

```bash
curl http://127.0.0.1:7071/api/health
```

返回示例：

```json
{ "ok": true, "database": "ok", "time": "2026-12-25T07:19:29.314Z", "version": "0.1.0" }
```

- `ok: true` 表示服务存活**且数据库可用**，可直接用作存活/就绪探针。
- 数据库异常时返回 **HTTP 503** 且 `ok: false`、`database: "error"`，带上 `detail` 说明原因。
- PowerShell：`Invoke-RestMethod http://127.0.0.1:7071/api/health`
- 监控告警示例：`if ((Invoke-WebRequest http://127.0.0.1:7071/api/health -UseBasicParsing).StatusCode -ne 200) { alert }`

---

## 8. 故障排查清单

| 现象 | 排查步骤 |
| --- | --- |
| **端口被占用**（启动报 `address already in use`） | `Get-NetTCPConnection -LocalPort 7071 -State Listen` 查出占用进程；改 `PORT` 环境变量，或结束旧进程。守护脚本会反复重启失败的进程，先 `-Stop` 再处理。 |
| **前端 404**（`/` 打不开，接口正常） | 99% 是没构建前端：确认 `web/dist/index.html` 存在；不存在则执行 `npm run build` 后重启。静态路由只在启动时注册一次，后构建前端需要重启服务。 |
| **数据库打不开 / 无写权限** | 检查 `DATA_DIR`、`DB_PATH` 指向的目录是否存在且当前账户可写；Windows 上确认数据目录未被杀毒软件锁定。首次运行会自动建库。 |
| **证书检测全部失败（unreachable）** | 检查目标端口是否可达（`Test-NetConnection example.com -Port 443`）；容器/虚拟机内 `ALLOW_PRIVATE_TARGETS` 是否需要调整；代理环境下 TLS 握手会被拦截；查看 `data/logs/server-error-*.log` 里的具体错误。 |
| **检测到证书但状态异常** | 确认域名与证书匹配（`hostname_matches`）、证书链是否受信；自签名证书会被判为不可信，属于预期行为。 |
| **通知没发出去** | 在「通知渠道」里用「测试发送」按钮验证；查看 `notification_logs` 表里的 `status`/`error` 字段；Webhook 地址需要外网可达。 |
| **磁盘占用持续增长** | 确认保留策略生效（`RETENTION_*` 未被设成 0）；确认日志在按天切分（用守护脚本启动）；必要时手动执行备份脚本并清理 `data/logs/`。 |
| **服务进程莫名退出** | 看 `data/logs/server-YYYY-MM-DD.log` 末尾；守护脚本会自动重启（首次间隔 10 秒，之后递增）。频繁重启说明有崩溃，请看 `server-error-*.log`。 |
| **备份不完整 / 恢复后数据缺失** | 备份必须用 `VACUUM INTO`（脚本已封装），不要手工复制 `.db`；恢复前必须停服，并删除残留的 `-wal`/`-shm` 文件。 |
| **守护脚本报「未找到前端构建产物」** | 先在项目根目录执行 `npm run build`（会同时编译后端二进制），再启动。 |
| **日志太吵** | 把 `LOG_LEVEL` 设成 `warn` 或 `error`。Go 版每条 HTTP 请求会记一行 info（与原 pino 版本一致），Prometheus 抓 `/metrics` 也会被记下来。 |

---

## 9. 安装脚本自测

`tests/linux-install-test.sh` 可以在**没有 systemd、不需要 root、不需要联网**的机器上
验证 Linux 安装脚本的逻辑——它把 `systemctl` / `id` / `useradd` / `journalctl` / `chown`
换成桩，然后检查：

- 所有 shell 脚本的语法
- `install-systemd.sh --with-timer` 渲染出来的 unit 内容（应用目录、env 文件路径、
  可写目录、服务账户、`ExecStart` 路径）与 `systemctl` 调用顺序
- `install.sh` 的参数校验分支（未知参数、非法端口、systemd 目录不在允许前缀下等）

```bash
bash tests/linux-install-test.sh

# 想连私有仓库克隆一起测（会真的走一次 git clone）：
GITHUB_TOKEN=<token> bash tests/linux-install-test.sh

# 想保留沙箱现场排查：
KEEP_SANDBOX=1 bash tests/linux-install-test.sh
```

---

## 10. 配置导入导出

面板上「监控目标」和「通知设置」都有导出入口，导出的是 JSON，格式说明见 README。

对应的接口：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/channels/export` | 导出渠道配置。**默认剔除**密码、签名密钥、机器人 key |
| GET | `/api/channels/export?includeSecrets=true` | 同上，但带真实密钥，用于换机迁移 |
| POST | `/api/channels/import` | 导入渠道配置。请求体 `{ channels: [...], mode: "merge" \| "replace" }` |

### 安全提醒

**这两个接口都没有鉴权**（本项目定位是本机 / 内网自用，没做登录）。因此：

- `GET /api/channels` 列表接口返回的配置里，敏感字段一直是 `***`；
- 但 `GET /api/channels/export?includeSecrets=true` **会返回真实密钥**。

也就是说，只要能访问到这个端口，就能把 SMTP 密码和机器人 key 全部取走。
所以：

- 不要把服务监听地址改成 `0.0.0.0` 后直接暴露到公网；
- 内网共享时用防火墙限制来源 IP；
- 含密钥的导出文件用完及时删掉，别提交进代码仓库。

`mode=replace` 会先清空现有渠道再写入，属于不可逆操作，界面上有二次确认。
导入是**原子**的：任何一条不合法，整份文件都不会写入，错误信息会指出是第几条、为什么。


