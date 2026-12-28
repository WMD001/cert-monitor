# 证书监控 · Cert Monitor

自托管的 HTTPS 证书到期监控与提醒平台。持续探测目标站点的 TLS 证书，
识别过期、不受信、域名不匹配等问题，并通过邮件或 Webhook 主动推送提醒。

## 功能特性

**证书探测**

- TLS 握手抓取服务端证书链，采集主体、颁发者、序列号、SHA-256 指纹、
  生效/到期时间、公钥算法与长度、签名算法、协商出的 TLS 协议版本
- 六种状态判定：`正常` / `即将过期` / `已过期` / `证书链不受信` / `域名不匹配` / `无法连接`
- 自行构建证书验证路径（名称匹配 + AKID/SKI + 签名校验），能正确处理
  交叉签名链；不依赖语言运行时预构建的 `issuerCertificate` 顺序（它存在循环引用）
- 支持 SNI 指定与「指定解析 IP」，可监控内网证书与同 IP 多站点场景

**到期预警**

- 默认 30 / 15 / 7 / 3 天多级预警，每档推进单独提醒
- 每个监控项可覆盖预警阈值，且不会丢失更紧急的档位
- 检测频率随紧急程度自动提升：3 天内每小时、7 天内每 6 小时
- 通过指纹比对识别证书是否真的续期，避免把「30 天有效期的自动续期」误报为风险
- 支持手动到期提醒：为服务器、域名、云资源等设置到期日，复用同一套预警档位与通知链路

**调度与通知**

- 自研调度器：错峰 + 随机抖动，避免所有目标同一秒集中探测
- 并发池控制同时进行的 TLS 握手数量
- 通知渠道适配器接口，新增渠道不改核心逻辑
- 已实现：邮件（SMTP）、企业微信群机器人、通用 Webhook（可选 HMAC-SHA256 签名）
- 事件去重：仅在状态变化、档位推进或证书更新时产生事件，恢复后单独通知

**指标暴露**

- `/metrics` 输出 Prometheus 文本曝光格式 0.0.4，可被 Prometheus 直接抓取
- 暴露证书剩余天数、检测可达性、状态与严重级别等低基数指标，
  便于在 Grafana 里画到期趋势并配兜底告警
- 证书链、SAN、事件详情等结构化信息仍留在 SQLite，不在指标里冗余复制

**界面**

- 总览仪表盘：状态分布、需关注目标、最近事件
- 监控目标管理：增删改查、一键检测、状态筛选与搜索
- 批量导入：粘贴域名列表即可批量建项，带实时解析预览
- 详情页：证书信息、证书链可视化、采集历史、相关事件
- 事件中心：待处理 / 已处理筛选与确认
- 通知设置：渠道增删；新建时可先「测试」一条通知，确认能收到再保存

## 批量导入

在「监控目标」页点击「批量导入」，粘贴域名列表即可。解析由后端执行，
输入时实时显示预览（可导入 / 重复 / 无效各多少条），确认无误后再写入。

支持的写法：

| 写法 | 说明 |
|---|---|
| `example.com` | 每行一个域名，端口取默认值，名称取域名 |
| `example.com, example.org` | 逗号、中文逗号、分号、顿号、空格、制表符均可分隔 |
| `example.com:8443` | 指定端口 |
| `[::1]:8443` | IPv6 字面量加端口 |
| `https://example.com/` | 完整网址：协议、路径、查询串与结尾斜杠都会被忽略 |
| `https://example.com:8443/path` | 完整网址带端口 |
| `//example.com` | 协议相对地址 |
| `官网=www.example.cn` | 显式指定名称（用等号，避免与逗号分隔冲突） |
| `# 注释` | 以井号或双斜杠开头的行会被忽略，行内 `#` 之后的内容也会被忽略 |

规则说明：

- 名称默认取域名本身；除端口外，其余字段（检查周期、预警阈值、启用状态）统一使用导入时设定的默认值
- 域名会被归一化（转小写、去掉结尾的点），`example.com` 与 `EXAMPLE.COM.` 视为同一目标
- 同一批文本内的重复项会自动去重并单独列出
- 默认跳过系统中已存在的相同「域名 + 端口」，可在导入选项里关闭
- 单次上限 500 条，超出部分会被截断并提示
- 网址里的协议只用于校验（只接受 http/https），不参与端口推断：写了端口以条目为准，否则用导入时设定的默认端口

## 手动到期提醒

除 TLS 证书探测外，还可以给服务器、域名、云资源等任意资产设置「手动到期提醒」：

- 新建监控项时把「监控类型」选为「手动设置到期时间」，填写名称、资产标识与到期日期即可；
  不发起 TLS 握手，也不产生证书采集记录，因此不受内网地址限制。
- 沿用默认 30/15/7/3 天多级预警与自定义「到期预警提前天数」，事件、确认、邮件 /
  企业微信 / Webhook 通知与证书监控共用一套流程。
- 修改到期日期后会立即重检：到期日提前时保留已触发档位，仍可逐级提醒；
  到期日推迟时清空旧档位，避免继续按旧日期告警。
- 通过 API 创建时传 `check_type: "manual"` 与 `manual_expires_at: "YYYY-MM-DD"`
  （也接受 ISO 8601，统一归一为当天 UTC 零点）。

## 配置导出与导入

两个地方都能导出 JSON，导出后从侧边抽屉里直接复制或下载成文件。

**监控目标**：「监控目标」页 → 「导出」。只导出**配置项**（名称、域名、端口、SNI、
解析 IP、监控类型、手动到期日期、检查周期、预警阈值、启用状态），不含检测结果——
那些是探测出来的，导出去既没法回灌也没用。

**通知渠道**：「通知设置」页 → 「导出」/「导入」。

| | 说明 |
|---|---|
| 默认导出 | **剔除**密码、签名密钥、机器人 key。适合留档与分享，但导回去后这些字段是空的 |
| 包含敏感字段 | 勾选后带上真实密钥，用于换机迁移。导出文件含密钥，别发到群里或提交进仓库 |
| 导入 | 粘贴 JSON 或选 JSON 文件。导入前会先给预览（几条、分别是什么类型）再确认 |
| 合并导入 | 同名渠道用文件里的配置覆盖，不同名的新增 |
| 覆盖全部 | 先清空当前所有渠道，再写入文件里的（会二次确认） |

导入是**原子**的：只要有一条不合法，整份文件都不会写入，后端会指出是第几条、为什么。
脱敏导出的文件里若残留 `***` 占位符，会被明确拦下并提示改用「包含敏感字段」重新导出。

## 技术栈

| 层 | 选型 | 说明 |
|---|---|---|
| 后端 | Go 1.23+（标准库 `net/http`） | 单二进制，编译后零运行时依赖 |
| 数据库 | `modernc.org/sqlite` | 纯 Go 实现的 SQLite 驱动，**不需要 CGO / gcc** |
| 证书解析 | `crypto/tls` + `crypto/x509` | 标准库提供链与指纹校验 |
| 前端 | React 19 + Vite 8 | TypeScript，无 UI 框架依赖 |
| 通知 | `net/smtp` + `net/http` | 标准库自实现 SMTP 认证与 Webhook 签名 |

> 后端只有一个外部依赖（`modernc.org/sqlite`），其余全部用 Go 标准库。
> 需要 **Go >= 1.23**（与 `server/go.mod` 的 `go` 指令一致），开发环境使用 Go 1.26.1 验证。
> 运行时不需要 Node.js；Node 只在**构建前端**与**跑运维脚本**（备份 / 守护）时用到。

## 目录结构

```
monitor/
├── server/                      后端（Go，单二进制）
│   ├── cmd/cert-monitor/         程序入口
│   └── internal/
│       ├── collector/            TLS 采集 + 证书链校验（tls.go / oid.go）
│       ├── config/               环境变量配置
│       ├── domain/               领域模型与状态机（types.go / evaluator.go）
│       ├── httpapi/              REST API（路由、schema、参数校验）
│       ├── lib/                  批量导入解析、网络地址判定、参数与时间工具
│       ├── logging/              分级日志
│       ├── notifier/             邮件 / Webhook / 企业微信适配器与派发
│       ├── scheduler/            错峰调度与并发池
│       ├── service/              检测编排（采集→评估→事件→通知）
│       └── store/                数据层（迁移 + 仓储 + 指标 + 保留策略）
├── web/                         前端（React 19 + Vite 8）
│   ├── src/pages/                总览 / 监控目标 / 详情 / 事件 / 设置
│   └── src/components/           布局、徽标、弹窗、批量导入
├── deploy/                      Linux 部署件（所有服务化脚本与 unit 模板）
│   ├── install-systemd.sh        源码部署：建账户、生成 env、装 unit、启用服务
│   ├── install-service.sh        Release 包部署：安装二进制、web/dist、env 并接管服务
│   ├── uninstall-service.sh      Release 包卸载：停服并移除 unit（保留应用目录）
│   ├── cert-monitor.service      主服务 unit 模板
│   ├── cert-monitor-backup.service / .timer   每日备份定时任务
│   └── cert-monitor.env.example  环境变量模板
├── scripts/                     构建后端、备份、守护启动、Windows 开机自启
├── tests/                       Linux 安装脚本沙箱自测
├── install.sh / install.ps1     Linux / Windows 源码一键安装入口
├── package.json                 npm workspaces 脚本入口（仅 web 工作区）
├── README.md / DEPLOY.md        使用说明与部署手册
└── dist/release/                本地打包的 Linux Release 产物（不纳入版本控制）
```

> 两种 Linux 安装方式：
> - **源码安装**：`install.sh` → 调用 `deploy/install-systemd.sh`，会安装 Go/Node 并编译源码。
> - **Release 包安装**：下载 `cert-monitor-linux.tar.gz`，解压后运行包内的 `install-service.sh`；
>   运行时不依赖 Node.js / Go / gcc，env 与数据全部位于应用目录。
> 两种方式都把 `cert-monitor.env` 与 `data/` 放在应用目录（默认 `/opt/cert-monitor`），
> 仅在 `/etc/systemd/system` 写入 unit 文件供 systemctl 接管。

## 快速开始

```bash
# 安装依赖（npm workspaces，一次装齐前端；后端是 Go，不需要 npm 装依赖）
npm install

# 开发模式：后端 :7071（go run）+ 前端 :5173（Vite 代理 /api 到后端）
npm run dev

# 构建：后端编译到 server/bin/cert-monitor，前端产物到 web/dist
npm run build

# 生产运行：单进程同时提供 API 与前端页面
npm start

# 单元测试（后端 Go 单测 + 前端渠道表单逻辑）+ 静态检查
npm test
npm run typecheck
```

启动后访问 <http://127.0.0.1:7071>。

> 只跑后端：`npm run dev:server`（等价于 `go -C server run ./cmd/cert-monitor`）。
> 只构建后端：`npm run build:server`（等价于 `node scripts/build-server.mjs`）。

长期运行、备份恢复、日志轮转与开机自启等运维操作见 [DEPLOY.md](DEPLOY.md)。

## 一键安装

### Linux / macOS

在**全新的 Linux 服务器**上（Debian / Ubuntu / RHEL / CentOS / Fedora / openSUSE / Arch / Alpine），
一条命令搞定：装依赖 → 拉源码 → 构建 → 注册 systemd 服务 → 自检。

```bash
sudo bash install.sh
```

脚本会自己处理这些事，**不需要你手工准备任何东西**：

| 步骤 | 说明 |
|---|---|
| 装系统依赖 | 缺 `git` / `curl` 会用发行版的包管理器自动装（apt / dnf / yum / zypper / apk / pacman） |
| 装 Node.js | 缺 Node 或版本低于 **22.13.0** 时自动装：root 用系统包或 NodeSource，普通用户用 nvm。Node 只用于构建前端与跑运维脚本 |
| 装 Go | 缺 Go 或版本低于 **1.23** 时自动装官方 tarball：root 装 `/usr/local/go`，普通用户装 `~/.local/go` |
| 拉源码 | 公开仓库直接 clone；私有仓库可加 `--token` / `GITHUB_TOKEN`；已有源码目录则跳过，在原地更新 |
| 装依赖 | 有 lockfile 用 `npm ci`，失败回退 `npm install` |
| 构建 | **必须先构建**：`npm run build` 依次编译后端（`server/bin/cert-monitor`）与前端（`web/dist`）。后端启动时若找不到 `web/dist` 就不注册静态路由，访问 `/` 会 404 |
| 注册服务 | root + systemd → 装成 `cert-monitor.service`（专用账户 `certmon`、日志进 journald、崩溃自动重启） |
| 装备份定时 | 顺带启用 `cert-monitor-backup.timer`，每天凌晨 3 点做一次一致性备份 |
| 健康自检 | 装完自动请求 `/api/health`，打印服务实际状态 |

常用参数：

```bash
sudo bash install.sh --port 3100              # 换端口
sudo bash install.sh --host 0.0.0.0            # 允许内网访问
sudo bash install.sh --dir /srv/cert-monitor   # 换安装目录（systemd 模式需在 /opt 或 /srv 下）
sudo bash install.sh --no-systemd              # 不用 systemd，用自带守护脚本（普通用户也能跑）
sudo bash install.sh --no-start                # 只装不启动
sudo bash install.sh --uninstall               # 卸载（保留数据）
sudo bash install.sh --help                    # 完整帮助
```

装完之后的日常操作：

```bash
systemctl status cert-monitor.service           # 看状态
systemctl restart cert-monitor.service          # 重启
journalctl -u cert-monitor.service -f           # 实时日志
sudo vi /opt/cert-monitor/cert-monitor.env      # 改配置（换过目录则用对应应用目录，改完记得 restart）
```

安装脚本本身有自测（不需要 systemd、不需要 root、不需要联网）：

```bash
bash tests/linux-install-test.sh
```

### Release 压缩包安装（Linux，免构建工具）

不想装 Go / Node、也不想编译源码时，直接从 [Releases](https://github.com/WMD001/cert-monitor/releases)
下载 `cert-monitor-linux.tar.gz`：

```bash
tar -xzf cert-monitor-linux.tar.gz
cd cert-monitor-linux
sudo ./install-service.sh
```

包内已包含按架构选择的 Linux 二进制（amd64 / arm64）、`web/dist`、env 模板与安装/卸载脚本。
脚本会自动创建 `certmon` 系统账户，把二进制、前端、env 与数据目录**全部装到应用目录**
（默认 `/opt/cert-monitor`，可用 `APP_DIR=/srv/cert-monitor` 覆盖），只在 `/etc/systemd/system`
写入 unit 文件并启用服务。安装后访问 <http://127.0.0.1:7071>。

卸载：`sudo ./uninstall-service.sh`（停服并移除 unit，保留应用目录内的配置与数据）。
仓库中对应的脚本位于 `deploy/install-service.sh` 与 `deploy/uninstall-service.sh`。

### Windows

```powershell
powershell -ExecutionPolicy Bypass -File .\install.ps1 -Port 3100
```

详见 [DEPLOY.md](DEPLOY.md)。

### 一行命令（跨平台）

本仓库是**公开仓库**，`raw.githubusercontent.com` 可以直接拉，所以最省事的就是一行命令：

```bash
# Linux / macOS
curl -fsSL https://raw.githubusercontent.com/WMD001/cert-monitor/main/install.sh | bash
```

```powershell
# Windows
irm https://raw.githubusercontent.com/WMD001/cert-monitor/main/install.ps1 | iex
```

### 先 clone 再跑脚本

想先看看代码、或需要改配置再装，就先 clone（脚本检测到当前目录已经是源码时会跳过拉取这一步）：

```bash
git clone https://github.com/WMD001/cert-monitor.git ~/cert-monitor
cd ~/cert-monitor && sudo bash install.sh
```

```powershell
git clone https://github.com/WMD001/cert-monitor.git $env:USERPROFILE\cert-monitor
cd $env:USERPROFILE\cert-monitor
powershell -ExecutionPolicy Bypass -File .\install.ps1
```

### 私有仓库怎么装

如果哪天把这个仓库改回私有，`raw.githubusercontent.com` 拉私有文件就需要鉴权了，
一行命令得带上 token（token 权限只要 `repo` 即可）：

```bash
# Linux / macOS：脚本自己负责 clone
curl -fsSL -H "Authorization: token $GITHUB_TOKEN" \
  https://raw.githubusercontent.com/WMD001/cert-monitor/main/install.sh | bash
```

```powershell
# Windows
irm -Headers @{ Authorization = "token $env:GITHUB_TOKEN" } `
  https://raw.githubusercontent.com/WMD001/cert-monitor/main/install.ps1 | iex
```

没有 token 时，就用上面的「先 clone 再跑脚本」方式（私有仓库需要先配好 GitHub 凭据）。

## 环境变量

| 变量 | 默认值 | 说明 |
|---|---|---|
| `HOST` | `127.0.0.1` | 监听地址。内网访问设为 `0.0.0.0` |
| `PORT` | `7071` | 监听端口 |
| `DATA_DIR` | `<repo>/data` | 数据目录 |
| `DB_PATH` | `<DATA_DIR>/cert-monitor.db` | SQLite 文件路径 |
| `DEFAULT_PORT` | `443` | 新建监控项的默认端口 |
| `DEFAULT_FREQUENCY_MINUTES` | `1440` | 默认检查周期（分钟） |
| `CHECK_CONCURRENCY` | `10` | 并发检测数上限 |
| `CHECK_TIMEOUT_MS` | `10000` | 单目标握手超时 |
| `SCHEDULER_TICK_MS` | `30000` | 调度扫描间隔 |
| `ALLOW_PRIVATE_TARGETS` | `true` | 是否允许监控内网地址 |
| `CORS_ORIGINS` | 空 | 允许跨域的来源白名单，逗号分隔。默认关闭跨域 |
| `EMAIL_TIMEOUT_MS` | `15000` | 邮件渠道的连接与收发超时 |
| `RETENTION_CERTIFICATES_DAYS` | `180` | 证书采集记录保留天数，`0` 表示不清理 |
| `RETENTION_EVENTS_DAYS` | `90` | 事件记录保留天数，`0` 表示不清理 |
| `RETENTION_NOTIFICATION_LOGS_DAYS` | `30` | 推送日志保留天数，`0` 表示不清理 |
| `RETENTION_CLEANUP_INTERVAL_MS` | `21600000` | 清理任务执行间隔（6 小时） |
| `BASE_URL` | 空 | 对外可访问的站点根地址，用于在通知消息里附带回链 |
| `BASE_PATH` | `/` | 构建前端时的资源根路径，挂在子路径下时用（如 `/cert-monitor/`） |
| `VITE_API_BASE` | `/api` | 前端调用接口的根路径，子路径部署时可覆盖 |
| `LOG_LEVEL` | `info` | 日志级别（`fatal`/`error`/`warn`/`info`/`debug`/`trace`/`silent`），低于该级别的日志不输出 |

## API

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | 健康检查 |
| GET | `/metrics` | Prometheus 指标（文本曝光格式 0.0.4） |
| GET | `/api/dashboard/summary` | 仪表盘汇总 |
| GET/POST | `/api/monitors` | 监控项列表 / 新建 |
| POST | `/api/monitors/bulk/preview` | 批量导入解析预览（不写入） |
| POST | `/api/monitors/bulk` | 批量导入 |
| GET/PATCH/DELETE | `/api/monitors/:id` | 监控项详情 / 修改 / 删除 |
| POST | `/api/monitors/:id/check` | 立即检测一次 |
| GET | `/api/monitors/:id/certificates` | 证书采集历史 |
| GET | `/api/events` | 事件列表（可按 `monitorId`、`acknowledged` 过滤） |
| POST | `/api/events/:id/ack` | 确认事件 |
| GET/POST | `/api/channels` | 通知渠道列表 / 新建 |
| PATCH/DELETE | `/api/channels/:id` | 修改 / 删除渠道 |
| POST | `/api/channels/test` | 用未保存的配置发送测试通知（不写入渠道与推送日志） |
| POST | `/api/channels/:id/test` | 用已保存的渠道发送测试通知（写入推送日志） |
| GET | `/api/channels/export` | 导出渠道配置（`?includeSecrets=true` 时含真实密钥） |
| POST | `/api/channels/import` | 导入渠道配置（`mode` 取 `merge` 或 `replace`） |

## 状态判定规则

多个问题可能同时存在（如证书既不受信又将在 2 天后过期）。系统会收集所有候选项，
按「严重级别优先、同级按状态权重」选出主状态，避免常驻问题掩盖紧急问题。

| 状态 | 判定条件 | 级别 |
|---|---|---|
| `expired` | 到期时间早于当前时间 | 严重 |
| `hostname_mismatch` | 证书 SAN/CN 不包含监控域名 | 严重 |
| `untrusted_chain` | 链无法回溯到系统受信任的根，或为自签名 | 警告 |
| `expiring_soon` | 命中预警档位（≤3 天为严重，≤15 天为警告，其余提示） | 按档位 |
| `unreachable` | 端口不通、DNS 失败或握手失败 | 严重 |
| `healthy` | 以上均不成立 | 提示 |

## Prometheus 指标

后端在根路径暴露 `/metrics`，输出 Prometheus 文本曝光格式 0.0.4
（`Content-Type: text/plain; version=0.0.4; charset=utf-8`），
可直接被 Prometheus 抓取，也能在 Grafana 里画证书到期趋势图。

设计原则：**只暴露「数值 + 低基数标签」**。证书链、SAN 列表、事件详情这类结构化信息
仍然留在 SQLite 里，不在指标里冗余复制。

| 指标 | 类型 | 标签 | 含义 |
|---|---|---|---|
| `cert_monitors` | gauge | — | 监控项总数 |
| `cert_monitors_enabled` | gauge | — | 已启用的监控项数 |
| `cert_monitors_by_status` | gauge | `status` | 按状态统计的监控项数（6 状态 + `unchecked`） |
| `cert_events` | gauge | `type` | 按事件类型统计的事件数 |
| `cert_events_unacknowledged` | gauge | — | 尚未确认的事件数 |
| `cert_notification_logs` | gauge | `status`, `channel_type` | 按推送结果与渠道类型统计的通知记录数 |
| `cert_monitor_up` | gauge | `id`, `host`, `port`, `name`, `enabled` | 上次检测是否成功（1 成功，0 失败或从未检测） |
| `cert_days_remaining` | gauge | 同上 | 证书剩余天数，**负数表示已过期** |
| `cert_expires_at_timestamp_seconds` | gauge | 同上 | 证书到期时间的 Unix 时间戳 |
| `cert_last_check_timestamp_seconds` | gauge | 同上 | 上次检测时间的 Unix 时间戳 |
| `cert_status` | gauge | 同上 + `status` | 当前状态，one-hot：当前状态为 1，其余为 0 |
| `cert_severity` | gauge | 同上 + `severity` | 当前严重级别，one-hot |

几个约定：

- **状态用 one-hot 表达**，所以 `count(cert_status) by (status)`、
  `cert_status{status="expired"} == 1` 这类查询可以直接写。
- **`cert_monitor_up` 的口径是「能不能拿到证书」**：`expired`、
  `untrusted_chain`、`hostname_mismatch` 都说明握手成功拿到了证书，仍记 1；
  只有 `unreachable` 与从未检测记 0。
- **取不到值就不产出样本**。从未检测或无法连接时不会出现 `cert_days_remaining`，
  让这条时间序列在 Prometheus 里自然过期，而不是写一个假的 0。
- **`name` 是展示用标签**，改名会产生新的时间序列；`id` 是稳定标识。

Prometheus 抓取配置示例：

```yaml
scrape_configs:
  - job_name: cert-monitor
    static_configs:
      - targets: ['127.0.0.1:7071']
```

告警规则示例（放进 Prometheus 的 `rule_files`）：

```yaml
groups:
  - name: cert-monitor
    rules:
      - alert: CertificateExpiringSoon
        expr: cert_days_remaining < 15 and cert_days_remaining >= 0
        for: 1h
        labels:
          severity: warning
        annotations:
          summary: '{{ $labels.name }} ({{ $labels.host }}) 证书将在 {{ $value | humanizeDuration }} 后到期'
      - alert: CertificateUnreachable
        expr: cert_monitor_up == 0
        for: 10m
```

> 本项目自己的通知渠道（企业微信 / 邮件 / Webhook）依然更精细，
> 它能识别「指纹没变」这种假续期；Prometheus 规则适合作为补充看板与兜底告警。

## 通知渠道

在「通知设置」页添加渠道，支持三类：

### 企业微信群机器人

1. 在目标企业微信群里「添加群机器人」，复制生成的 webhook 地址
2. 把**完整地址**直接粘贴进「机器人 Webhook 地址」输入框
   （如 `https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=xxxx`），
   系统会自动从地址里取出 `key` 参数；只填 key 也能用
3. 消息类型默认 Markdown，可按下面的方式自定义模板

实现上有两点需要留意：

- **企业微信在业务失败时同样返回 HTTP 200**，错误信息在响应体的 `errcode` 里。
  因此适配器会解析 `errcode` 判断成败，只看 HTTP 状态码会把失败误当成功。
  常见错误码已内置中文提示（如 93000 无效 key、45009 超出频率限制）。
- 消息中的引用块字段必须连续（中间不能有空行），否则企业微信会把引用拆成多段。
  这条规则有单元测试守着。

频率限制为每个机器人每分钟 20 条。

#### 自定义消息模板

Markdown 模式下可以编辑模板，用 `{{占位符}}` 引用字段：

| 占位符 | 含义 | | 占位符 | 含义 |
|---|---|---|---|---|
| `{{title}}` | 事件标题 | | `{{expires_at}}` | 证书到期时间 |
| `{{monitor_name}}` | 监控名称 | | `{{days_remaining}}` | 剩余天数 |
| `{{host}}` | 域名或 IP | | `{{fingerprint}}` | 证书指纹 |
| `{{port}}` | 端口 | | `{{occurred_at}}` | 事件发生时间 |
| `{{status}}` | 状态（中文） | | `{{message}}` | 检测结论 |
| `{{status_raw}}` | 状态（英文标识） | | `{{link}}` | 监控详情页链接 |
| `{{severity}}` | 严重级别（中文） | | `{{status_color}}` | 企业微信字体颜色 |
| `{{severity_raw}}` | 严重级别（英文标识） | | | |

规则：

- **某一行的占位符取到空值时，这一行整体不显示**。
  例如 `> **到期时间**：{{expires_at}}` 在没有到期时间时会自然消失，而不是留下一行空标签。
- 未识别的占位符原样保留，拼错时不会静默丢内容。
- 模板留空则使用默认模板；界面上提供占位符快捷按钮和「恢复默认模板」。
- 模板按渠道保存，不同的群可以用不同版式。

### 邮件（SMTP）

填写 SMTP 主机、端口、账号、发件人与收件人。465 端口通常需要勾选 SSL 直连。

### 通用 Webhook

以 JSON POST 推送事件详情，填写回调地址即可。配置密钥后会附带
`X-Cert-Monitor-Signature: sha256=<签名>` 请求头，接收方可据此验签。

### 消息里的回链

设置环境变量 `BASE_URL`（如 `http://127.0.0.1:7071`）后，企业微信消息底部会附带
「查看监控详情」链接，直接跳转到对应监控项。留空则不附带。

## 安全

本项目定位为**本机 / 内网自用**，未内置登录鉴权。若后续要开放给外部用户，
必须先补上认证，并注意：

- 监控器会主动连接任意地址，等价于一个开放的网络探测器。
  `ALLOW_PRIVATE_TARGETS=false` 可禁止解析到内网与保留地址，
  但仅对填写的 `resolve_ip` 生效，域名解析结果需在 DNS 层面管控。
- 通知渠道中的 SMTP 密码、Webhook 密钥与企业微信机器人 key 存储在 SQLite 中，
  接口返回时会被脱敏为 `***`，但数据库文件本身需按敏感文件保管。
- Webhook 签名算法为 HMAC-SHA256，请求头 `X-Cert-Monitor-Signature`，
  接收方可据此验签。

## 已知限制

- 探测方式是 TLS 握手，不覆盖 OCSP 吊销状态与 CT 日志透明度。
- 不做主动的 HTTP 探测，端口连通性以外的问题（如后端服务异常）无法发现。
- 单实例调度，未做分布式锁；多副本部署会重复检测与重复通知。
- 证书链展示为验证路径，其中可能包含系统信任库补齐的签发者，
  不完全等于服务器实际下发的链长度。
