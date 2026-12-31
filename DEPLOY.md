# 部署手册（证书监控服务）

本项目是一个单进程部署的 HTTPS 证书监控系统：后端（Go 单二进制）同时托管前端（React 构建产物）。
本文件覆盖构建顺序、启动方式、YAML 配置与 MON_* 环境变量、备份恢复、日志轮转、数据保留与故障排查。

> 运行环境：**Go >= 1.23**（构建后端用）、**Node.js >= 22.13.0**（仅构建前端用）。
> 产出的服务端二进制运行时**只依赖操作系统**，不需要 Node.js，也不需要 CGO / gcc。
> 项目无 Docker 依赖，全部以本机进程方式运行。

---

## 1. 构建顺序（必须先构建再启动）

**后端启动时只有在 `web/dist` 存在时才会注册静态路由**，否则访问 `/` 会直接 404。
因此标准顺序是：

```powershell
# 在项目根目录
.\scripts\build-server.ps1       # 先构建 server\bin\cert-monitor.exe（Linux/macOS: ./scripts/build-server.sh）
cd web; npm ci; npm run build    # 再构建 web\dist
cd ..; .\scripts\run-server.ps1  # 最后启动后端
```

两步构建对应产物：

| 步骤 | 命令 | 产物 |
| --- | --- | --- |
| 后端 | `scripts/build-server.sh` / `.ps1`（`go build`） | `server/bin/cert-monitor`（Windows 上带 `.exe`） |
| 前端 | `cd web && npm ci && npm run build`（`vite build`） | `web/dist/` |

校验产物是否齐全：

```powershell
Test-Path .\server\bin\cert-monitor.exe   # 应为 True
Test-Path .\web\dist\index.html           # 应为 True
```

> 后端只有两个外部 Go 依赖（`modernc.org/sqlite` 与 `gopkg.in/yaml.v3`），首次构建会自动下载。
> 想完全脱离 npm 只编后端，直接用 `scripts/build-server.sh` / `.ps1`，
> 或 `go -C server build -o bin/cert-monitor ./cmd/cert-monitor`。

---

## 2. 启动方式

### 2.1 开发模式（前后端分离，带热更新）

在两个终端分别启动：

```powershell
go -C server run ./cmd/cert-monitor       # 后端，默认 http://127.0.0.1:7071
cd web; npm ci; npm run dev               # 前端 Vite（http://127.0.0.1:5173，代理 /api）
```

### 2.2 生产模式（单进程）

```powershell
.\scripts\build-server.ps1
cd web; npm ci; npm run build
cd ..; .\scripts\run-server.ps1
```

`run-server.ps1` / `run-server.sh` 直接启动 Go 二进制，后端同时提供 API 与前端静态资源，
访问 http://127.0.0.1:7071 即可。也可以直接运行 `.\server\bin\cert-monitor.exe`。

> 长期运行建议交给 systemd（Linux）或 Windows 计划任务托管，由它们负责崩溃重启与日志收集。

### 2.3 Windows 开机自启（可选）

```powershell
# 注册登录时自动启动的计划任务（可重复执行，重复执行即覆盖）
powershell -ExecutionPolicy Bypass -File .\scripts\install-task.ps1

# 卸载
powershell -ExecutionPolicy Bypass -File .\scripts\install-task.ps1 -Uninstall
```

任务使用任务计划程序（`Register-ScheduledTask`）注册为「登录时」触发，执行 `scripts\run-server.ps1`。
注册脚本会检查后端二进制与前端产物是否已构建，并以中文给出明确错误；重复执行不会产生重复任务。

### 2.4 Linux + systemd（Linux 机器上的推荐方式）

**systemd 提供进程守护与日志轮转**：崩溃自动重启由 `Restart=always` 负责，日志直接进 journald（不用自己切文件）。

> 服务器侧只部署源码与构建产物，不自动安装工具链或下载二进制包。
> 构建所需的 Go / Node.js 工具链与依赖请预先装在构建机上。

##### 第 1 步：构建产物并放到机器上

在构建机（已预装 Go >= 1.23、Node.js >= 22.13.0）上构建：

```bash
./scripts/build-server.sh
(cd web && npm ci && npm run build)   # 产出 server/bin/cert-monitor 与 web/dist
```

服务器上只拉取源码，并放入构建产物：

```bash
sudo mkdir -p /opt/cert-monitor
sudo git clone https://github.com/WMD001/cert-monitor.git /opt/cert-monitor
sudo cp <构建机>/server/bin/cert-monitor /opt/cert-monitor/server/bin/cert-monitor
sudo cp -r <构建机>/web/dist /opt/cert-monitor/web/dist
```

> 缺 `web/dist` 时后端不会注册静态路由，访问 `/` 会 404。
> `/opt/cert-monitor` 仅为示例路径，应用目录可以是任意绝对路径；`install-systemd.sh`
> 默认以执行时的当前目录为应用目录，也可用 `APP_DIR=` 显式指定。

##### 第 2 步：装成 systemd 服务

```bash
cd /opt/cert-monitor
sudo ./deploy/install-systemd.sh                 # 建账户、生成 unit、授权数据目录、启用并启动
sudo ./deploy/install-systemd.sh --with-timer    # 顺带装每日凌晨 3 点的备份定时任务（systemd timer）
```

脚本做的事：

| 步骤 | 说明 |
| --- | --- |
| 前置检查 | `server/bin/cert-monitor` 与 `web/dist/index.html` 存在、`APP_DIR` 为绝对路径 |
| 服务账户 | 建系统账户 `certmon`（nologin 登录） |
| 数据目录 | 建 `$APP_DIR/data` 并授权给该账户 |
| YAML 配置 | 从模板生成 `$APP_DIR/cert-monitor.yml`（`mon_data_dir: data`）；已存在则保留，仅清理指向应用目录外的路径覆盖，权限 640 |
| unit 文件 | 在 `$APP_DIR/systemd/` 生成 unit 并按实际目录改写路径，用 `systemctl link` 注册；`/etc/systemd/system` 下只由 systemd 建立指向该文件的软链 |
| 备份定时 | `--with-timer` 时在 `$APP_DIR/systemd/` 生成备份 unit/timer 并启用 |

所有配置文件与数据均位于应用目录 `$APP_DIR` 内；卸载时只解除 systemd 注册，不删除应用目录中的文件。

卸载：`sudo ./deploy/install-systemd.sh --uninstall`（停服务、解除 systemd 注册，**保留应用目录内的 unit、cert-monitor.yml 与数据**）。

##### 第 3 步：改配置

```bash
sudo vi /opt/cert-monitor/cert-monitor.yml
sudo systemctl restart cert-monitor.service
```

#### 用 Release 压缩包安装（无需 Go / Node）

从 [Releases](https://github.com/WMD001/cert-monitor/releases) 按 CPU 架构获取
`cert-monitor-linux-amd64.tar.gz` 或 `cert-monitor-linux-arm64.tar.gz` 并上传到服务器：

```bash
tar -xzf cert-monitor-linux-amd64.tar.gz   # 解出 cert-monitor-linux-amd64/，即应用目录
cd cert-monitor-linux-amd64
cp cert-monitor.yml.example cert-monitor.yml
./server/bin/cert-monitor                  # 直接运行：数据写在 ./data/
# 或交给 systemd 接管（默认就地安装，沿用上面的配置与数据）：
sudo ./install-service.sh
# 也可指定其他应用目录：sudo APP_DIR=/srv/cert-monitor ./install-service.sh
```

每个包只含对应架构的一个 Linux 静态二进制（已带执行权限），包内目录结构与运行目录一致。
脚本校验二进制架构与本机一致，自动创建 `certmon` 账户，在应用目录内生成 unit 与 `data/`，
再用 `systemctl link` 指向应用目录内的 unit 启用启动；运行时不需要 Node.js / Go / gcc。
默认配置的 `mon_data_dir: data` 相对配置文件所在目录解析，因此直接运行二进制与 systemd 服务
使用同一套 `cert-monitor.yml` 和 `data/`，已有配置与数据库不会被覆盖。
`/etc/systemd/system` 下只由 systemctl 建立软链接，不写配置文件。
仓库中对应脚本为 `deploy/install-service.sh` 与 `deploy/uninstall-service.sh`。

卸载：`sudo ./uninstall-service.sh`（停服并解除 systemd 注册，保留应用目录内的 unit、cert-monitor.yml 与数据）。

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

- **日志不用自己管**：stdout/stderr 进 journald，轮转由 journald 负责，不会再在 `data/logs/` 下生成按天切分的日志文件。
- **文件权限**：`ProtectSystem=strict` 让整个系统只读，只有 `data` 目录可写。
  升级后如果新加了要写盘的目录，记得同步改 unit 里的 `ReadWritePaths=`。
- **不要用 root 跑**：unit 里固定用 `certmon` 账户，手动启动时也建议使用普通账户。
- **防火墙**：只在本机访问不用管；要给内网同事用，按需放行端口
  （`sudo firewall-cmd --add-port=7071/tcp --permanent && sudo firewall-cmd --reload`，
  Debian/Ubuntu 用 `sudo ufw allow 7071/tcp`）。
- **SELinux**（RHEL/CentOS/Fedora）：若日志里出现权限拒绝，
  `sudo semanage fcontext -a -t var_lib_t '/opt/cert-monitor/data(/.*)?' && sudo restorecon -Rv /opt/cert-monitor/data`。
- **备份**：`--with-timer` 装的定时任务等价于每天凌晨 3 点执行
  `/opt/cert-monitor/server/bin/cert-monitor backup`，
  备份落在 `$APP_DIR/data/backups/`，保留份数由 `cert-monitor.yml` 的 `mon_backup_keep`（默认 14）控制。恢复步骤见第 4 节。

---

## 3. 配置文件与变量清单

运行时只有一个配置文件 `$APP_DIR/cert-monitor.yml`。配置优先级由低到高：

**二进制内置默认值 < `cert-monitor.yml` < `MON_*` 环境变量**

所有名称统一带 `mon` 前缀：YAML 键为小写 `mon_*`，对应环境变量为其大写形式（`mon_port` ↔ `MON_PORT`）。
systemd 部署时 unit 通过 `Environment=MON_CONFIG_FILE=$APP_DIR/cert-monitor.yml` 指定配置文件；
直接运行二进制时默认读取当前目录或可执行文件所在目录的 `cert-monitor.yml`（也可用 `MON_CONFIG_FILE` 指定）。
配置中的相对路径（如模板中的 `mon_data_dir: data`）一律相对配置文件所在目录解析，与启动时的工作目录无关。
修改 YAML 后需重启服务才会生效。

| YAML 键 / 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `mon_port` / `MON_PORT` | `7071` | 后端监听端口 |
| `mon_host` / `MON_HOST` | `127.0.0.1` | 监听地址；需要内网访问时设为 `0.0.0.0` |
| `mon_data_dir` / `MON_DATA_DIR` | `<配置文件所在目录>/data` | 数据目录（数据库与备份都在这里） |
| `mon_db_path` / `MON_DB_PATH` | `<mon_data_dir>/cert-monitor.db` | SQLite 数据库文件路径 |
| `mon_log_level` / `MON_LOG_LEVEL` | `info` | 日志级别（`fatal`/`error`/`warn`/`info`/`debug`/`trace`/`silent`），低于该级别的日志不输出 |
| `mon_log_file` / `MON_LOG_FILE` | `<mon_data_dir>/logs/cert-monitor.log` | 运行日志文件路径；相对路径相对配置文件目录解析；设为 `off` 或 `none` 关闭文件输出 |
| `mon_log_max_size_mb` / `MON_LOG_MAX_SIZE_MB` | `10` | 单个日志文件大小上限（MB），超过后轮转 |
| `mon_log_max_backups` / `MON_LOG_MAX_BACKUPS` | `5` | 轮转保留的历史日志份数（`.1` ~ `.N`） |
| `mon_base_url` / `MON_BASE_URL` | 空 | 对外可访问的站点根地址，用于通知消息里附带回到面板的链接，例如 `http://127.0.0.1:7071`；留空则不带链接 |
| `mon_allow_private_targets` / `MON_…` | `true` | 是否允许检测内网/私网地址；对外开放时应设为 `false` |
| `mon_cors_origins` / `MON_…` | 空 | 允许跨域访问的来源白名单，多个用逗号分隔；留空即完全关闭 CORS |
| `mon_retention_certificates_days` / `MON_…` | `180` | 证书采集记录保留天数；`0` 或负数表示不清理 |
| `mon_retention_events_days` / `MON_…` | `90` | 事件记录保留天数；`0` 或负数表示不清理 |
| `mon_retention_notification_logs_days` / `MON_…` | `30` | 推送日志保留天数；`0` 或负数表示不清理 |
| `mon_retention_cleanup_interval_ms` / `MON_…` | `21600000`（6 小时） | 历史数据清理的执行间隔（毫秒） |
| `mon_email_timeout_ms` / `MON_…` | `15000` | 邮件渠道的连接与收发超时 |
| `mon_backup_keep` / `MON_BACKUP_KEEP` | `14` | `cert-monitor backup` 保留份数（systemd timer 与包装脚本均生效，`--keep` 可单次覆盖） |
| `MON_CONFIG_FILE` | 自动查找 | 显式指定 `cert-monitor.yml` 路径 |

构建前端时另有 `BASE_PATH`（默认 `/`）与 `VITE_API_BASE`（默认 `/api`）两个 Vite 变量，
仅在构建阶段生效，不属于运行时配置。

临时覆盖示例（PowerShell）：

```powershell
$env:MON_PORT = '3100'
$env:MON_HOST = '0.0.0.0'
$env:MON_BASE_URL = 'http://192.168.1.10:3100'
$env:MON_RETENTION_EVENTS_DAYS = '180'
.\scripts\run-server.ps1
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

# 指定输出路径（默认就在应用目录的 data\backups 下）
.\scripts\backup.ps1 -Out .\data\backups\cert-monitor-2026-12-25.db
```

Linux / macOS：

```bash
./scripts/backup.sh
./scripts/backup.sh --keep 30
./scripts/backup.sh --out ./data/backups/cert-monitor-manual.db
```

也可以直接调用 Go 后端的 `backup` 子命令（零额外依赖）：

```bash
./server/bin/cert-monitor backup --keep 30 --out ./data/backups/cert-monitor-manual.db
```

子命令要点：

- 用 `VACUUM INTO` 生成一致性快照；服务运行中（库被占用）也能正常备份。
- 备份完成后立即做 `PRAGMA integrity_check` 校验，并打印表数量与监控项条数。
- 自动清理旧备份，只保留最近 N 份（按文件名时间戳排序，只删 `cert-monitor-<时间戳>.db` 命名的文件）；
  未传 `--keep` 时读取 `mon_backup_keep` / `MON_BACKUP_KEEP`。
- 目标文件已存在时会报错退出（`VACUUM INTO` 不允许覆盖），不会破坏已有文件。

备份文件清单示例：

```
data/backups/cert-monitor-20261225-151834.db   53 KB   完整性 ok
```

### 4.3 从备份恢复（**必须先停服**）

> **恢复前必须停止服务**，否则运行中的进程会继续写 WAL / 持有文件句柄，
> 恢复出来的库会被旧数据覆盖，甚至损坏。

```powershell
# 1) 停服（二选一：systemd 环境用 systemctl stop cert-monitor.service）
Get-NetTCPConnection -LocalPort 7071 -State Listen | ForEach-Object { Stop-Process -Id $_.OwningProcess }

# 2) 备份当前库（保险起见，可选）
.\scripts\backup.ps1 -Out .\data\backups\before-restore.db

# 3) 用备份覆盖数据库文件，并清掉残留的 WAL/SHM
$backup = '.\data\backups\cert-monitor-20261225-151834.db'
Copy-Item $backup '.\data\cert-monitor.db' -Force
Remove-Item '.\data\cert-monitor.db-wal','.\data\cert-monitor.db-shm' -ErrorAction SilentlyContinue

# 4) 重启
.\scripts\run-server.ps1
```

Linux / macOS 的对应命令：

```bash
sudo systemctl stop cert-monitor.service   # 或结束占用 7071 端口的进程
cp data/backups/cert-monitor-20261225-151834.db data/cert-monitor.db
rm -f data/cert-monitor.db-wal data/cert-monitor.db-shm
./scripts/run-server.sh
```

> 注意：第 3 步中删除 `-wal` / `-shm` 是必须的——
> 旧 WAL 里残留的数据与恢复出来的库不一致，会让数据库回到「备份之前」的状态。

---

## 5. 日志位置与轮转策略

后端把日志同时写到控制台（`debug`/`info` → stdout，`warn`/`error`/`fatal` → stderr）与运行日志文件，
两处都受 `mon_log_level` 控制：

| 运行方式 | 控制台 / 宿主日志 | 运行日志文件 |
| --- | --- | --- |
| Linux systemd（推荐） | `journalctl -u cert-monitor.service`（journald 轮转） | `<数据目录>/logs/cert-monitor.log`（应用内按大小轮转） |
| Windows / 手动前台运行 | 启动终端或任务计划程序输出重定向 | 同上 |

- 日志文件默认启用，路径为 `$APP_DIR/data/logs/cert-monitor.log`（或 `mon_data_dir` 下的 `logs/`）。
- 单个文件超过 `mon_log_max_size_mb`（默认 10MB）后轮转为 `.1`，旧备份依次后移，最多保留
  `mon_log_max_backups`（默认 5）份；超出份数的最旧文件自动删除。
- 不需要文件日志时设置 `mon_log_file: off`（或环境变量 `MON_LOG_FILE=off`），仅保留 stdout/stderr。
- 启动日志会打印实际加载的配置文件与日志文件路径，方便确认生效位置。

查看日志：

```bash
journalctl -u cert-monitor.service -f
journalctl -u cert-monitor.service -p err --since today
tail -f /opt/cert-monitor/data/logs/cert-monitor.log
```

日志级别由 `mon_log_level` 控制，默认 `info`；想减少请求日志可设为 `warn` 或 `error`。

---

## 6. 数据保留策略

历史表只增不减，服务内置清理任务：**启动时先清理一次，之后每 6 小时执行一次**；
清理失败只记录日志，**不会影响调度与检测**（异常被捕获并打印到错误日志）。

| 表 | 依据字段 | 默认保留 | 环境变量 |
| --- | --- | --- | --- |
| `certificates`（证书采集记录） | `fetched_at` | 180 天 | `mon_retention_certificates_days` |
| `events`（事件记录） | `created_at` | 90 天 | `mon_retention_events_days` |
| `notification_logs`（推送日志） | `created_at` | 30 天 | `mon_retention_notification_logs_days` |

- 天数设为 **0 或负数** 表示**不清理**该表（永久保留）。
- 清理间隔：`mon_retention_cleanup_interval_ms`，默认 6 小时（21600000 毫秒）。
- 手动触发一次清理：把间隔调小后重启，或直接执行下面的 SQL：

```bash
# 服务停止后用 sqlite3 执行 SQL
sqlite3 data/cert-monitor.db "DELETE FROM certificates WHERE fetched_at < datetime('now','-180 days');"
```

> 也可以直接用后端自带的清理逻辑：把 `mon_retention_cleanup_interval_ms` 调小后重启，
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
| **端口被占用**（启动报 `address already in use`） | `Get-NetTCPConnection -LocalPort 7071 -State Listen` 查出占用进程；改 `cert-monitor.yml` 的 `mon_port`（或 `MON_PORT`），或结束旧进程。systemd 会反复重启失败的进程，先 `systemctl stop cert-monitor.service` 再处理。 |
| **前端 404**（`/` 打不开，接口正常） | 99% 是没构建前端：确认 `web/dist/index.html` 存在；不存在则在 `web/` 下执行 `npm run build` 后重启。静态路由只在启动时注册一次，后构建前端需要重启服务。 |
| **数据库打不开 / 无写权限** | 检查 `mon_data_dir`、`mon_db_path` 指向的目录是否存在且当前账户可写；Windows 上确认数据目录未被杀毒软件锁定。首次运行会自动建库。 |
| **证书检测全部失败（unreachable）** | 检查目标端口是否可达（`Test-NetConnection example.com -Port 443`）；容器/虚拟机内 `mon_allow_private_targets` 是否需要调整；代理环境下 TLS 握手会被拦截；查看 `journalctl -u cert-monitor.service -p err` 里的具体错误。 |
| **错误为 `dial tcp x.x.x.x:443: connect: permission denied`** | 这是服务进程被系统策略拒绝出站连接（非目标不可达、也非数据库权限）。先确认 `getenforce` 与 `ausearch -m avc -ts recent \| grep cert-monitor`；SELinux  enforcing 下需给服务放行 `name_connect` 或设置合适的 `SELinuxContext`，其次检查 `iptables -S OUTPUT` / `nft list ruleset` 中按 UID 限制的规则；临时以 root 直跑二进制验证是否为运行账户差异。 |
| **检测到证书但状态异常** | 确认域名与证书匹配（`hostname_matches`）、证书链是否受信；自签名证书会被判为不可信，属于预期行为。 |
| **通知没发出去** | 在「通知渠道」里用「测试发送」按钮验证；查看 `notification_logs` 表里的 `status`/`error` 字段；Webhook 地址需要外网可达。 |
| **磁盘占用持续增长** | 确认保留策略生效（`mon_retention_*_days` 未被设成 0）；确认 journald 日志轮转正常；必要时手动执行备份并清理旧备份。 |
| **服务进程莫名退出** | 看 `journalctl -u cert-monitor.service -n 100`；systemd 会自动重启（`Restart=always`）。频繁重启说明有崩溃，请看 `-p err` 日志。 |
| **备份不完整 / 恢复后数据缺失** | 备份必须用 `VACUUM INTO`（`cert-monitor backup` 已封装），不要手工复制 `.db`；恢复前必须停服，并删除残留的 `-wal`/`-shm` 文件。 |
| **启动报「缺少前端构建产物」** | 先在 `web/` 目录执行 `npm ci && npm run build`，并确认 `web/dist/index.html` 存在，再启动。 |
| **日志太吵** | 把 `mon_log_level` 设成 `warn` 或 `error`。每条 HTTP 请求会记一行 info，Prometheus 抓 `/metrics` 也会被记下来。 |
| **改了配置没生效** | 启动日志第一行会打印实际加载的配置文件路径；确认改的是该文件，且改完执行了 `systemctl restart cert-monitor.service`（配置不会热加载）。`MON_*` 环境变量优先级高于 YAML。 |

---

## 9. 安装脚本自测

`tests/linux-install-test.sh` 可以在**没有 systemd、不需要 root、不需要联网**的机器上
验证 Linux 部署脚本的逻辑——它把 `systemctl` / `id` / `useradd` / `journalctl` / `chown`
换成桩，然后检查：

- 所有保留 shell 脚本的语法
- `install-systemd.sh --with-timer` 在应用目录生成的 unit 与 `cert-monitor.yml`
  （`MON_CONFIG_FILE` 路径、可写目录、服务账户、`ExecStart` 路径）与 `systemctl link` / `enable` 调用顺序
- Release 包 `install-service.sh` 与两个卸载脚本的行为（单架构二进制、unit 与 YAML 配置保留在应用目录内）
- 部署脚本不包含 `curl` / `wget` / 包管理器 / `npm` 等自动下载与安装动作，
  也不包含 `crontab` 或 `/etc` 下的配置文件路径

```bash
bash tests/linux-install-test.sh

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


