# cert-monitor · HTTPS 证书与资产到期监控

自托管、单进程部署的到期监控与提醒平台。后端用 Go 编译成单个静态二进制，  
同时托管 React 前端页面；持续探测 TLS 证书链，也支持为服务器、域名、云资源  
手动设置到期日，通过邮件 / 企业微信群机器人 / Webhook 主动提醒。

## 目录

- [核心能力](#1-核心能力)
- [技术栈与运行要求](#2-技术栈与运行要求)
- [目录结构](#3-目录结构)
- [本地开发](#4-本地开发)
- [部署](#5-部署)
- [使用指南](#6-使用指南)
- [配置参考](#7-配置参考)
- [HTTP API](#8-http-api)
- [Prometheus 指标](#9-prometheus-指标)
- [安全与已知限制](#10-安全与已知限制)

---

## 1. 核心能力

### 监控与判定

- **TLS 探测**：握手抓取服务端证书链，采集主体、颁发者、序列号、SHA-256 指纹、  
  生效 / 到期时间、公钥算法与长度、签名算法及协商的 TLS 版本
- **六种状态**：`healthy`（正常）、`expiring_soon`（即将过期）、`expired`（已过期）、  
  `untrusted_chain`（证书链不受信）、`hostname_mismatch`（域名不匹配）、`unreachable`（无法连接）
- **自建验证路径**：完成名称匹配 + AKID/SKI + 签名校验，正确处理交叉签名链，  
  不依赖语言运行时预构建的 `issuerCertificate` 顺序
- **灵活目标**：支持 SNI 与「指定解析 IP」，可监控内网证书及同 IP 多站点场景
- **手动到期**：为任意非证书资产设置到期日，复用同一套预警档位与通知链路

### 预警与调度

- **多级预警**：默认 30 / 15 / 7 / 3 天逐级提醒，每个监控项可覆盖最高档阈值且不会丢失更紧急的档位
- **自动加密检测**：3 天内每小时、7 天内每 6 小时探测一次
- **真实续期识别**：通过指纹比对区分「确实换了新证书」与「短有效期自动续期」
- **错峰调度**：随机抖动避免集中探测，并发池限制同时进行的 TLS 握手数量

### 通知与可观测

- **三种渠道**：邮件（SMTP）、企业微信群机器人、通用 Webhook（可选 HMAC-SHA256 签名）
- **事件去重**：仅在状态变化、档位推进或证书更新时产生事件，恢复后单独通知
- **事件确认**：事件中心支持待处理 / 已处理筛选与人工确认
- **Prometheus**：`/metrics` 暴露低基数指标，便于画到期趋势与配兜底告警

### 界面

总览仪表盘（状态分布、需关注目标、最近事件）· 监控目标管理（增删改查、立即检测、筛选搜索、  
批量启用/暂停/删除与批量检测）· 批量导入（实时解析预览，导入后立即自动检测）  
· 详情页（证书信息、证书链可视化、采集历史、相关事件）· 事件中心 · 通知设置（增删渠道与发送测试通知）  
· 自定义 SVG 图标与无原生弹窗的交互（确认弹窗、右上角轻提示）

---

## 2. 技术栈与运行要求

| 层    | 选型                           | 说明                                   |
| ---- | ---------------------------- | ------------------------------------ |
| 后端   | Go 1.23+（标准库 `net/http`）     | 单二进制，含 HTTP 服务、定时检测与数据库备份子命令     |
| 数据库  | `modernc.org/sqlite`         | 纯 Go 实现的 SQLite 驱动，**不需要 CGO / gcc** |
| 配置   | `gopkg.in/yaml.v3`           | YAML 配置解析                              |
| 证书解析 | `crypto/tls` + `crypto/x509` | 标准库完成链构建与指纹校验                        |
| 前端   | React 19 + Vite 8            | TypeScript，无 UI 框架依赖                 |
| 通知   | `net/smtp` + `net/http`      | 标准库实现 SMTP 认证与 Webhook 签名            |

- 后端仅有两个外部 Go 依赖（`modernc.org/sqlite` 与 `gopkg.in/yaml.v3`），其余全部使用标准库；开发环境用 Go 1.26.1 验证。
- **运行时不需要 Node.js**：服务、定时备份均由 Go 单二进制提供；前端构建产物 `web/dist` 由后端进程同源托管（默认端口 `7071`）。
- **构建前端需要 Node.js >= 22.13.0**：仅用于 `web/` 的 Vite 构建与前端单测；后端构建由 `scripts/build-server.sh` / `.ps1` 调用 Go 完成。

---

## 3. 目录结构

```
cert-monitor/
├── server/                      后端（Go，单二进制）
│   ├── cmd/cert-monitor/         程序入口与 backup 子命令
│   └── internal/
│       ├── collector/            TLS 采集 + 证书链校验（tls.go / oid.go）
│       ├── config/               YAML + MON_* 环境变量配置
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
├── deploy/                      Linux 服务化脚本与 systemd 模板
│   ├── install-systemd.sh        源码部署：建账户、生成 yml、装 unit、启用服务
│   ├── install-service.sh        Release 包部署：安装二进制、web/dist、yml 并接管服务
│   ├── uninstall-service.sh      Release 包卸载：停服并移除 unit（保留应用目录）
│   ├── cert-monitor.service      主服务 unit 模板
│   ├── cert-monitor-backup.service / .timer   每日备份定时任务
│   └── cert-monitor.yml.example  YAML 配置模板
├── scripts/                     构建后端、备份与启动包装脚本、Windows 开机自启
├── tests/                       Linux 部署脚本沙箱自测
├── NODE_MIGRATION_TODO.md        Node 后端脚本清理与改造清单
├── README.md / DEPLOY.md        使用说明与部署手册
└── dist/release/                本地打包的 Linux Release 产物（不纳入版本控制）
```

---

## 4. 本地开发

前置：Go >= 1.23、Node.js >= 22.13.0（仅前端构建需要）。

```bash
# 后端
./scripts/build-server.sh                  # 构建 server/bin/cert-monitor（Windows: .\scripts\build-server.ps1）
go -C server run ./cmd/cert-monitor        # 开发模式启动后端 :7071
go -C server test ./...                    # 后端单测
go -C server vet ./...                     # 后端静态检查
./server/bin/cert-monitor backup           # 手动生成数据库备份

# 前端（独立 npm 项目）
cd web && npm ci && npm run dev            # 开发模式 :5173（Vite 代理 /api）
cd web && npm run build                    # 构建 web/dist
cd web && npm test && npm run typecheck    # 前端单测与类型检查
```

构建后端与前端产物后，执行 `./scripts/run-server.sh` 或直接运行 `./server/bin/cert-monitor`，  
单进程同时提供 API、定时检测与前端页面，访问 <http://127.0.0.1:7071>。

---

## 5. 部署

### 源码部署（systemd）

1. 在构建机上准备 Go >= 1.23 与 Node.js >= 22.13.0（仅前端构建需要），分别构建后端与前端：

```bash
./scripts/build-server.sh
(cd web && npm ci && npm run build)
```

1. 在服务器上克隆源码、放入构建产物、注册服务：

```bash
sudo mkdir -p /opt/cert-monitor
sudo git clone https://github.com/WMD001/cert-monitor.git /opt/cert-monitor
# 把构建好的 server/bin/cert-monitor 和 web/dist 复制到 /opt/cert-monitor 对应位置
cd /opt/cert-monitor
sudo ./deploy/install-systemd.sh
```

`install-systemd.sh` 默认以当前所在目录为应用目录，会创建 `certmon` 系统账户、
`$APP_DIR/data` 数据目录、`$APP_DIR/cert-monitor.yml` 配置文件与 `$APP_DIR/systemd/` 下的 unit，
再通过 `systemctl link` 注册并启用启动。  
可选参数：`--with-timer`（每日凌晨 3 点备份）、`--uninstall`（停服解除注册，保留配置与数据）。

> 若缺少 `web/dist`，后端不注册静态路由，访问 `/` 会 404。

### Release 压缩包部署（免构建工具）

从 [Releases](https://github.com/WMD001/cert-monitor/releases) 按 CPU 架构获取对应包
（`cert-monitor-linux-amd64.tar.gz` 或 `cert-monitor-linux-arm64.tar.gz`），上传到服务器并解压：

```bash
tar -xzf cert-monitor-linux-amd64.tar.gz   # 解出 cert-monitor-linux-amd64/，即应用目录
cd cert-monitor-linux-amd64
cp cert-monitor.yml.example cert-monitor.yml
./server/bin/cert-monitor                  # 直接运行：数据写在 ./data/
# 或交给 systemd 接管（默认就地安装，沿用上面的配置与数据）：
sudo ./install-service.sh
# 也可指定其他应用目录：sudo APP_DIR=/srv/cert-monitor ./install-service.sh
```

每个包只含对应架构的一个 Linux 静态二进制（已带执行权限）、`web/dist`、YAML 模板与安装 / 卸载脚本，
包内目录结构与运行目录一致。默认配置中 `mon_data_dir: data`，相对路径按配置文件所在目录解析，
因此直接运行二进制与 systemd 服务启动共用同一套 `cert-monitor.yml` 与 `data/`。
脚本校验二进制架构，通过 `systemctl link` 指向应用目录内的 unit 启用服务；已有配置和数据库会原样保留。  
卸载：`sudo ./uninstall-service.sh`（停服解除注册，保留应用目录内配置与数据）。  
仓库中对应脚本为 `deploy/install-service.sh` 与 `deploy/uninstall-service.sh`。

### 路径与日常运维

两种方式一致：`cert-monitor.yml`、`systemd/` 下的 unit 与 `data/` 都在应用目录内；
`/etc/systemd/system` 中仅由 systemctl 建立指向应用目录 unit 的软链；运行日志同时输出到 journald
与 `data/logs/cert-monitor.log`（按大小轮转，见下节日志配置）。

```bash
systemctl status cert-monitor.service           # 状态
systemctl restart cert-monitor.service          # 重启（改配置后执行）
journalctl -u cert-monitor.service -f           # 实时日志
sudo vi ./cert-monitor.yml                      # 在应用目录内改配置（改完 restart）
```

部署脚本自测（无需 systemd / root / 联网）：

```bash
bash tests/linux-install-test.sh
```

### Windows 本机运行

在已预装 Go / Node.js 的 Windows 机器上 clone 源码，按「本地开发」构建并运行 `.\scripts\run-server.ps1`；  
登录时自启可用 `scripts/install-task.ps1`（详见 [DEPLOY.md](DEPLOY.md)）。

---

## 6. 使用指南

### 监控目标与批量导入

新建监控项可填写：名称、域名 / IP、端口（默认 `443`）、SNI、指定解析 IP、  
检查周期（默认 `1440` 分钟）、到期预警提前天数与启用状态。

「监控目标」页 → 「批量导入」支持粘贴域名列表，输入时由后端解析并实时预览  
（可导入 / 重复 / 无效条数），确认后写入，并**立即自动发起一次后台检测**（弹窗内展示检测进度与结论）：

| 写法                                | 说明                         |
| --------------------------------- | -------------------------- |
| `example.com`                     | 每行一个域名，端口与名称取默认值           |
| `example.com, example.org`        | 逗号、中文逗号、分号、顿号、空格、制表符均可分隔   |
| `example.com:8443` / `[::1]:8443` | 指定端口（含 IPv6 字面量）           |
| `https://example.com:8443/path`   | 完整网址：协议、路径、查询串与结尾斜杠被忽略     |
| `//example.com`                   | 协议相对地址                     |
| `官网=www.example.cn`               | 用等号显式指定名称                  |
| `# 注释`                            | 井号或双斜杠开头的行、行内 `#` 之后内容会被忽略 |

规则：域名归一化（转小写、去结尾点）；批内重复自动去重；默认跳过系统已有相同「域名 + 端口」；  
单次上限 500 条；网址协议只做校验（仅 http/https），不参与端口推断。

「监控目标」列表支持勾选多条后**批量检测、批量启用、批量暂停、批量删除**；全选作用于当前筛选结果。  
批量检测在后台并发执行并显示进度条，完成后弹出结果摘要；批量删除使用页面内自定义确认弹窗，  
级联清理相关采集历史与事件；单次批量操作上限 500 条。页面所有确认操作均不再使用浏览器原生弹窗。

### 手动到期提醒

给服务器、域名、云资源等任意资产设置到期日：

- 新建时把「监控类型」选为「手动设置到期时间」，填写名称、资产标识与到期日期即可。  
  该类型不发起 TLS 握手、不产生证书采集记录，因此不受内网地址限制。
- 按**日历日差**计算剩余天数：到期日当天为 `0 天`（「目标今天到期」），  
  命中 3 天紧急档，次日零点之后才算过期 1 天。
- 沿用 30/15/7/3 档位、事件去重、确认流程与邮件 / 企微 / Webhook 通知。
- 修改到期日会立即重检：提前日期保留已触发档位以继续逐级提醒；推迟日期清空旧档位。
- API 创建：`{"name":"云服务器续费","host":"ecs-prod-01","check_type":"manual","manual_expires_at":"2027-03-01"}`  
  （也接受 ISO 8601，归一为当天 UTC 零点）。

### 状态判定规则

多个问题可能同时存在（如证书既不受信又将在 2 天后过期）。系统收集所有候选项，  
按「严重级别优先、同级按状态权重」选出主状态，避免常驻问题掩盖紧急问题。

| 状态                  | 判定条件                        | 级别  |
| ------------------- | --------------------------- | --- |
| `expired`           | 到期时间早于当前时间                  | 严重  |
| `hostname_mismatch` | 证书 SAN/CN 不包含监控域名           | 严重  |
| `untrusted_chain`   | 链无法回溯到系统受信任的根，或为自签名         | 警告  |
| `expiring_soon`     | 命中预警档位（≤3 天严重，≤15 天警告，其余提示） | 按档位 |
| `unreachable`       | 端口不通、DNS 失败或握手失败            | 严重  |
| `healthy`           | 以上均不成立                      | 提示  |

### 通知渠道

在「通知设置」页添加并测试渠道，支持三类：

- **企业微信群机器人**：粘贴完整 webhook 地址（自动提取 `key`）或直接填 key，  
  默认 Markdown。企业微信业务失败时仍返回 HTTP 200，适配器会解析响应体的 `errcode`  
  判断成败并给出中文提示；频率限制每个机器人每分钟 20 条。
- **邮件（SMTP）**：填写 SMTP 主机、端口、账号、发件人与收件人；465 端口通常需勾选 SSL 直连。
- **通用 Webhook**：以 JSON POST 推送事件详情；配置密钥后附带  
  `X-Cert-Monitor-Signature: sha256=<签名>` 请求头供接收方验签。

**自定义消息模板**（企业微信 Markdown 模式）使用 `{{占位符}}`：

| 占位符                | 含义         |   | 占位符                  | 含义       |
| ------------------ | ---------- | - | -------------------- | -------- |
| `{{title}}`        | 事件标题       |   | `{{expires_at}}`     | 到期时间     |
| `{{monitor_name}}` | 监控名称       |   | `{{days_remaining}}` | 剩余天数     |
| `{{host}}`         | 域名或资产标识    |   | `{{fingerprint}}`    | 证书指纹     |
| `{{port}}`         | 端口         |   | `{{occurred_at}}`    | 事件发生时间   |
| `{{status}}`       | 状态（中文）     |   | `{{message}}`        | 检测结论     |
| `{{status_raw}}`   | 状态（英文标识）   |   | `{{link}}`           | 监控详情页链接  |
| `{{severity}}`     | 严重级别（中文）   |   | `{{status_color}}`   | 企业微信字体颜色 |
| `{{severity_raw}}` | 严重级别（英文标识） |   |                      |          |

某一行占位符取到空值时整行不显示；未识别的占位符原样保留；留空使用默认模板。  
设置 `mon_base_url`（或 `MON_BASE_URL`，如 `http://127.0.0.1:7071`）后，企业微信消息底部会附带回链。

### 配置导出与导入

- **监控目标**：「导出」只输出配置项（含监控类型与手动到期日期），不含运行期检测结果。
- **通知渠道**：「导出 / 导入」支持默认脱敏导出（剔除密码、密钥、机器人 key）  
  与「包含敏感字段」导出（用于换机迁移）。导入为**原子**操作：有一条不合法则整份不写入；  
  「合并」按同名覆盖、不同名新增，「覆盖全部」会先清空再写入（需二次确认）。

---

## 7. 配置参考

运行时只有一个配置文件：`$APP_DIR/cert-monitor.yml`。配置优先级由低到高为：

**二进制内置默认值 < `cert-monitor.yml` < `MON_*` 环境变量**

所有名称统一带 `mon` 前缀，避免与系统或其他应用的变量重名。YAML 键为小写 `mon_*`，
对应的环境变量为其大写形式（如 `mon_port` ↔ `MON_PORT`）。
systemd 部署时 unit 通过 `MON_CONFIG_FILE` 指向应用目录内的 YAML；
直接运行二进制时默认读取当前目录或可执行文件所在目录的 `cert-monitor.yml`，
也可用 `MON_CONFIG_FILE` 显式指定。配置中的相对路径（如模板中的 `mon_data_dir: data`）
一律相对配置文件所在目录解析，与启动时的当前工作目录无关。

| YAML 键 / 环境变量（去掉 `mon_` → `MON_`） | 默认值                          | 说明                                                     |
| ---------------------------------------- | ---------------------------- | ------------------------------------------------------ |
| `mon_host` / `MON_HOST`                   | `127.0.0.1`                  | 监听地址；内网访问设为 `0.0.0.0`                                  |
| `mon_port` / `MON_PORT`                   | `7071`                       | 监听端口                                                   |
| `mon_data_dir` / `MON_DATA_DIR`           | `<配置文件所在目录>/data`       | 数据目录                                                   |
| `mon_db_path` / `MON_DB_PATH`             | `<mon_data_dir>/cert-monitor.db` | SQLite 文件路径                                          |
| `mon_default_port` / `MON_DEFAULT_PORT`   | `443`                        | 新建监控项的默认端口                                             |
| `mon_default_frequency_minutes` / `MON_…` | `1440`                       | 默认检查周期（分钟）                                             |
| `mon_check_concurrency` / `MON_…`         | `10`                         | 并发检测数上限                                                |
| `mon_check_timeout_ms` / `MON_…`          | `10000`                      | 单目标握手超时                                                |
| `mon_scheduler_tick_ms` / `MON_…`         | `30000`                      | 调度扫描间隔                                                 |
| `mon_allow_private_targets` / `MON_…`     | `true`                       | 是否允许监控内网地址                                             |
| `mon_cors_origins` / `MON_…`              | 空                            | 允许跨域的来源白名单，逗号分隔；默认关闭                                   |
| `mon_email_timeout_ms` / `MON_…`          | `15000`                      | 邮件渠道连接与收发超时                                            |
| `mon_retention_certificates_days` / `MON_…` | `180`                      | 证书采集记录保留天数，`0` 为不清理                                    |
| `mon_retention_events_days` / `MON_…`     | `90`                         | 事件记录保留天数，`0` 为不清理                                      |
| `mon_retention_notification_logs_days` / `MON_…` | `30`                   | 推送日志保留天数，`0` 为不清理                                      |
| `mon_retention_cleanup_interval_ms` / `MON_…` | `21600000`               | 清理任务间隔（6 小时）                                           |
| `mon_base_url` / `MON_BASE_URL`           | 空                            | 对外站点根地址，用于在通知消息里附带回链                                   |
| `mon_log_level` / `MON_LOG_LEVEL`         | `info`                       | `fatal`/`error`/`warn`/`info`/`debug`/`trace`/`silent` |
| `mon_log_file` / `MON_LOG_FILE`           | `<mon_data_dir>/logs/cert-monitor.log` | 运行日志文件路径；相对路径相对配置文件目录解析，设为 `off` / `none` 关闭文件输出（仅保留控制台/journald） |
| `mon_log_max_size_mb` / `MON_LOG_MAX_SIZE_MB` | `10`                     | 单个日志文件大小上限（MB），超过后轮转 |
| `mon_log_max_backups` / `MON_LOG_MAX_BACKUPS` | `5`                      | 轮转后保留的历史日志份数（`cert-monitor.log.1` … `.N`） |
| `mon_backup_keep` / `MON_BACKUP_KEEP`     | `14`                         | `cert-monitor backup` 保留份数（systemd timer 与包装脚本均生效，`--keep` 可单次覆盖） |
| `mon_web_dist` / `MON_WEB_DIST`           | `<仓库>/web/dist`             | 前端静态产物目录，存在时由后端同源托管                                     |

构建前端时另有 `BASE_PATH`（默认 `/`）与 `VITE_API_BASE`（默认 `/api`）两个 Vite 变量，
仅在 `web/` 下 `npm run build` 阶段生效，不属于运行时配置。

---


## 8. HTTP API

| 方法               | 路径                               | 说明                                     |
| ---------------- | -------------------------------- | -------------------------------------- |
| GET              | `/api/health`                    | 健康检查                                   |
| GET              | `/metrics`                       | Prometheus 指标（文本曝光格式 0.0.4）            |
| GET              | `/api/dashboard/summary`         | 仪表盘汇总                                  |
| GET/POST         | `/api/monitors`                  | 监控项列表 / 新建                             |
| POST             | `/api/monitors/bulk/preview`     | 批量导入解析预览（不写入）                          |
| POST             | `/api/monitors/bulk`             | 批量导入（响应带 `checkJobId`，已自动发起一次后台检测） |
| POST             | `/api/monitors/bulk/delete`      | 批量删除（`{"ids":[...]}`，上限 500）            |
| POST             | `/api/monitors/bulk/enabled`     | 批量启用/暂停（`{"ids":[...],"enabled":true}`）  |
| POST             | `/api/monitors/bulk/check`       | 发起批量检测任务（`{"ids":[...]}`，异步执行，返回 202 与 `job`） |
| GET              | `/api/monitors/bulk/check/:jobId` | 查询批量检测任务进度（返回 `job`，含逐项状态与汇总计数）  |
| GET/PATCH/DELETE | `/api/monitors/:id`              | 监控项详情 / 修改 / 删除                        |
| POST             | `/api/monitors/:id/check`        | 立即检测一次                                 |
| GET              | `/api/monitors/:id/certificates` | 证书采集历史                                 |
| GET              | `/api/events`                    | 事件列表（可按 `monitorId`、`acknowledged` 过滤） |
| POST             | `/api/events/:id/ack`            | 确认事件                                   |
| GET/POST         | `/api/channels`                  | 通知渠道列表 / 新建                            |
| PATCH/DELETE     | `/api/channels/:id`              | 修改 / 删除渠道                              |
| POST             | `/api/channels/test`             | 用未保存配置发送测试通知（不落库）                      |
| POST             | `/api/channels/:id/test`         | 用已保存渠道发送测试通知（写入推送日志）                   |
| GET              | `/api/channels/export`           | 导出渠道配置（`?includeSecrets=true` 含真实密钥）   |
| POST             | `/api/channels/import`           | 导入渠道配置（`mode` 取 `merge` 或 `replace`）   |

---

## 9. Prometheus 指标

`/metrics` 输出 Prometheus 文本曝光格式 0.0.4  
（`Content-Type: text/plain; version=0.0.4; charset=utf-8`），可被直接抓取。

设计原则：**只暴露「数值 + 低基数标签」**；证书链、SAN、事件详情等结构化信息留在 SQLite。

| 指标                                  | 类型    | 标签                                      | 含义                        |
| ----------------------------------- | ----- | --------------------------------------- | ------------------------- |
| `cert_monitors`                     | gauge | —                                       | 监控项总数                     |
| `cert_monitors_enabled`             | gauge | —                                       | 已启用监控项数                   |
| `cert_monitors_by_status`           | gauge | `status`                                | 按状态统计（6 状态 + `unchecked`） |
| `cert_events`                       | gauge | `type`                                  | 按事件类型统计                   |
| `cert_events_unacknowledged`        | gauge | —                                       | 未确认事件数                    |
| `cert_notification_logs`            | gauge | `status`, `channel_type`                | 按推送结果与渠道类型统计              |
| `cert_monitor_up`                   | gauge | `id`, `host`, `port`, `name`, `enabled` | 上次检测是否成功（1 成功，0 失败或未检测）   |
| `cert_days_remaining`               | gauge | 同上                                      | 剩余天数，负数表示已过期              |
| `cert_expires_at_timestamp_seconds` | gauge | 同上                                      | 到期时间 Unix 时间戳             |
| `cert_last_check_timestamp_seconds` | gauge | 同上                                      | 上次检测 Unix 时间戳             |
| `cert_status`                       | gauge | 同上 + `status`                           | 当前状态 one-hot              |
| `cert_severity`                     | gauge | 同上 + `severity`                         | 当前严重级别 one-hot            |

约定：

- `cert_monitor_up` 的口径是「能不能拿到证书」：`expired`、`untrusted_chain`、  
  `hostname_mismatch` 都说明握手成功，仍记 `1`；仅 `unreachable` 与从未检测记 `0`。
- 取不到值就不产出样本（如从未检测时无 `cert_days_remaining`），让序列自然过期。
- `name` 是展示用标签，改名会产生新时间序列；`id` 是稳定标识。

```yaml
# Prometheus 抓取配置
scrape_configs:
  - job_name: cert-monitor
    static_configs:
      - targets: ['127.0.0.1:7071']

# 告警规则示例
groups:
  - name: cert-monitor
    rules:
      - alert: CertificateExpiringSoon
        expr: cert_days_remaining < 15 and cert_days_remaining >= 0
        for: 1h
        labels:
          severity: warning
      - alert: CertificateUnreachable
        expr: cert_monitor_up == 0
        for: 10m
```

项目自带的通知渠道能识别「指纹没变」这类假续期，更适合精细提醒；Prometheus 规则用于补充看板与兜底。

---

## 10. 安全与已知限制

**安全**

- 定位为**本机 / 内网自用**，未内置登录鉴权；对外开放前必须先补认证。
- 监控器会主动连接任意地址，等价于开放的网络探测器。  
  `mon_allow_private_targets: false`（或 `MON_ALLOW_PRIVATE_TARGETS=false`）可禁止解析到内网与保留地址，但仅对显式填写的  
  `resolve_ip` 生效，域名解析结果需在 DNS 层面管控。
- SMTP 密码、Webhook 密钥与企微机器人 key 存在 SQLite 中，接口返回会脱敏为 `***`，  
  数据库文件本身需按敏感文件保管。

**已知限制**

- 探测方式为 TLS 握手，不覆盖 OCSP 吊销状态与 CT 日志透明度。
- 不做主动 HTTP 探测，端口连通性以外的问题（如后端服务异常）无法发现。
- 单实例调度，无分布式锁；多副本部署会重复检测与重复通知。
- 证书链展示为验证路径，可能包含系统信任库补齐的签发者，不完全等于服务器实际下发的链长度。

---

详细部署步骤、备份恢复、日志与故障排查见 [DEPLOY.md](DEPLOY.md)。

