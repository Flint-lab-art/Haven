# Haven 个人自托管服务监控与运维设计

版本：1.0
状态：方案设计
目标部署：Linux systemd 原生服务，Caddy 反向代理，2 GB 内存主机

## 1. 背景与目标

Haven 作为宿主机 systemd 服务运行，监控主机资源与同一台主机的 Docker 容器，并提供 HTTP(S) 服务探活、状态 API 和 Bark 通知。备份与受控自愈作为后续阶段。

设计目标：

- 管理单用户、单台 Linux 主机及其 Docker 服务，不引入多租户和远程 Agent。
- 原生读取主机 CPU、内存、磁盘、负载和 uptime；经 Docker Engine API 检查指定容器状态。
- 通过 HTTP(S) 检查业务可用性，和容器状态联合诊断。
- 备份明确选择的核心文件和数据到本机磁盘，支持压缩、保留策略和恢复。
- 通过 Bark 发送重要状态变化，避免重复告警。
- 公网访问经 Caddy 终止 TLS；Haven 自身不直接承担公网 TLS。
- 优先复用当前技术栈并控制常驻内存和后台工作量。

非目标：Kubernetes、跨主机监控、日志平台、复杂告警编排、云端备份、自动升级服务。

部署决策更新：Haven 不以 Docker 容器运行，使用 systemd 管理进程，以获得真实宿主机资源视角。Docker SDK 通过宿主机 Unix Socket 连接本机 Engine；该访问仅在明确授予 `docker` 组权限后可用，因为此组权限近似 root。Caddy 仍在宿主机或独立受信任环境中终止 TLS，并反代到 `127.0.0.1:8000`。

## 2. 关键决策

### 2.1 HTTP 检查与容器状态检查是互补的

只做 HTTP(S) 检查无法区分容器退出、应用未就绪、反向代理或 DNS 问题，也不能通过检查本身重启容器。只看 Docker 的 `running` 状态则不能证明应用能够处理请求。因此每个监控目标支持两层检查：

1. Docker 检查：容器是否存在、是否运行、是否处于 restarting / exited / unhealthy 状态；采集容器内置 healthcheck 结果。
2. 服务检查：对用户配置的 URL 发起 HTTP(S) 请求，检查连接、超时、状态码及可选响应文本。

Haven 直接以宿主机进程运行。默认先检查已配置容器状态；仅在容器运行时执行 URL 检查。URL 可填写本机发布端口地址，如 `http://127.0.0.1:8080/health`；不再依赖 Haven 加入 Compose 网络。若没有授予 Docker Socket 权限，可只做 HTTP 监控。

判断示例：容器停止是 `container_down`；容器运行但 URL 超时是 `endpoint_timeout`；容器运行且返回不符合预期是 `endpoint_unhealthy`。在告警中保留原因，便于判断是应用还是网络层问题。

### 2.2 Docker Socket 的权限边界

读取容器状态及重启容器需要访问 Docker Engine API。原生 systemd 服务可直接使用 `/var/run/docker.sock`，但 `docker` 组成员通常可通过 Docker API 取得宿主机 root 级能力。

本设计建议分阶段启用：

- 默认部署：不给 Haven `docker` 组权限，仅启用主机资源和 HTTP(S) 检查。
- Docker 监控部署：运维者明确将 Haven 用户加入 `docker` 组后，使用 SDK 读取指定容器状态；第一版不执行重启。
- 更强隔离的后续选项：使用受限 Docker Socket 代理，仅暴露容器读取和指定容器操作；需单独验证代理授权。

授予 Docker 组权限前，应确保管理界面仅经 Caddy HTTPS 访问，及时更新 Haven。Docker Socket 不经过 Caddy，也不对网络发布。

## 3. 总体架构

```mermaid
flowchart LR
    U[管理员浏览器] -->|HTTPS| C[Caddy]
    C -->|私有网络| H[Haven FastAPI]
    H --> W[APScheduler 轻量任务]
    W -->|HTTP(S) 探活| S[本机服务]
    H --> DB[(SQLite)]
    W -->|可选 Docker Engine API| D[Docker Engine]
    W -->|归档与校验| B[本地备份目录]
    W -->|HTTPS 推送| K[Bark]
```

主要组件：

- Web 前端：Vue 3 + TypeScript + Vite 单页应用，Chart.js 绘制资源历史图；生产静态产物由 FastAPI 同源提供，开发态由 Vite 提供 HMR 并代理 API。
- Web/API：FastAPI JSON API。
- 持久化：SQLite，保存配置、当前状态、状态转换事件、备份记录、登录会话及操作审计。
- 调度：APScheduler 3.x，执行到期健康检查与备份。任务执行必须避免重入，单机只运行一个 Haven 实例。
- HTTP 客户端：复用 `httpx`，为请求设置超时和连接限制。
- Docker 集成：Docker Python SDK 通过本机 Unix Socket 读取被监控容器状态；Haven 本身不在容器中运行。
- 通知：Bark HTTPS API，经统一通知服务发送。

Haven 由 systemd 绑定 loopback，Caddy 负责 TLS、域名和公网访问入口。受监控容器应将检查端口发布到宿主机 loopback 或可路由地址；容器运行状态则经 Docker Unix Socket 查询。

## 4. 功能设计

### 4.1 服务配置与健康检查

监控目标由 Web 页面配置，主要字段：

| 字段 | 说明 |
| --- | --- |
| 名称 | 用户可读名称，必填 |
| 启用 | 暂停或启用周期检查 |
| URL | 可选；HTTP 或 HTTPS，禁止非预期协议 |
| HTTP 方法 | 默认 GET；初期建议仅支持 GET |
| 期望状态码 | 默认 200，可配置一个或多个状态码 |
| 期望文本 | 可选，响应体限定读取大小后匹配 |
| 超时 | 默认 5 秒，范围建议 1-30 秒 |
| 检查间隔 | 默认 60 秒，范围建议 30 秒至 1 天 |
| 连续失败阈值 | 默认 2 次失败后判定异常 |
| Docker 容器名 | 可选；启用 Docker 集成后匹配精确容器名 |
| 自愈策略 | 默认关闭；仅白名单容器可启用重启策略 |

URL 检查安全：限制为 HTTP/HTTPS；默认拒绝 loopback、link-local、云元数据地址及解析到本机管理地址的任意用户输入目标，并支持明确配置的私有网络服务地址。跟随重定向默认关闭，或对每个重定向目标重新执行地址校验。限制响应读取体积，不记录敏感响应内容。由于监控确实需要访问内网服务，配置界面应明确显示目标地址和风险。

建议的判定流程：

1. 检查目标启用状态与调度时间，避免同一目标并发检查。
2. 若配置容器名，先查询容器；不存在、停止或 Docker Engine 不可用时分别记录原因，并按策略决定是否继续 URL 检查。
3. 若容器运行且配置了 URL，则发起 HTTP(S) 请求。
4. 失败次数达到阈值时将状态转为异常并产生一条事件；后续仍异常时只按提醒冷却策略重复通知。
5. 由正常转异常、异常原因变化、异常恢复时记录状态事件。恢复通知默认开启。

默认不存储完整指标时序，仅保存当前状态及状态转换历史，避免 SQLite 无界增长。事件默认保留 90 天，可配置；清理任务按批次删除旧事件。

### 4.2 备份

采用用户显式配置的路径清单，不自动猜测所有 Docker 数据。备份内容可包括：Compose YAML、`.env`（归档权限必须严格保护）、服务配置目录、SQLite 数据库、指定数据目录或停机/一致性钩子产出的数据库转储。

备份策略：

- 目的地为宿主机持久化目录，例如 `/srv/haven-backups`，以只读/读写挂载关系确保 Haven 只能写入备份位置。
- 生成带 UTC 时间戳的归档文件，使用 gzip 压缩；按文件大小和磁盘剩余空间在开始前检查容量。
- SQLite 备份使用 SQLite backup API 或在一致性事务中复制，不能在并发写入时裸拷贝数据库文件。
- Docker Volume 内容不能仅靠普通文件路径备份；初期只支持明确挂载到 Haven 的宿主机路径、显式导出任务，或用户手动提供的备份钩子。
- 默认每晚执行一次，保留最近 7 份；页面可调整时间、保留份数和内容清单。运行频率、保留数均需限制合理上下界。
- 归档完成后验证可读性及清单，记录大小、耗时、路径和结果。失败时保留失败记录并发 Bark 告警。
- 同一时刻只运行一个备份任务；支持手动触发、取消尚未开始的排队任务、下载归档和删除归档（需二次确认）。
- 本方案按用户选择不加密。`.env`、密钥和数据库备份将以明文形式保存在本机磁盘；限制目录权限并避免通过公网直接暴露归档下载。

恢复流程：暂停相关服务写入；在 Haven 页面选择归档并校验清单；下载或提取到临时目录；人工确认目标路径和覆盖项；恢复文件及权限；启动服务并执行探活。首版不自动覆盖正在使用的数据目录。设计验收应包含一次人工恢复演练。

### 4.3 Bark 通知

配置 Bark Server URL、设备 key 和可选分组。设备 key 作为密钥保存，页面只显示已配置状态，不回显完整值；日志中对 URL 路径中的 key 脱敏。发送使用 HTTPS、短超时和有限重试，不阻塞探活主任务。

通知事件建议：

- 监控目标首次进入异常状态：发送名称、原因、时间及管理页链接。
- 异常原因变化：发送一条更新，避免状态信息过期。
- 异常恢复：发送恢复及持续时间。
- 自愈尝试、成功或失败：每次操作写审计；通知按一次故障周期汇总，避免每轮重试都推送。
- 定时或手动备份失败；可选发送备份成功通知，默认关闭。
- Haven 自身启动、Bark 发送持续失败等系统级问题：只对持续故障告警并限频。

重复告警默认冷却 30 分钟，同一事件冷却期内计数并在下一条通知汇总失败次数。通知发送失败应记录本地状态，不递归触发通知告警；Bark 可用性本身在大盘显示。

### 4.4 自愈与操作审计

自愈首版只实现对显式绑定的容器执行 `restart`，不执行任意 shell、主机重启、删除容器或自动修改配置。启用条件：Docker 集成已开启、容器名称精确匹配白名单、该目标明确启用自愈、故障满足连续失败阈值、策略未处于冷却期。

建议默认策略：每个故障周期最多自动重启 1 次；重启后等待 30 秒再检查；同一目标每 30 分钟最多一次自动重启。连续失败仍存在时告警并停止自动尝试，等待人工介入。各项参数可配置但应设置硬上限。状态恢复后重置故障周期计数。

手动重启必须经认证并要求 CSRF 防护；页面显示目标容器及影响提示。审计记录操作者（单用户标识）、动作来源、目标、触发原因、时间、执行前后状态、Docker 返回结果及关联事件 ID。审计默认保留 180 天，禁止普通 UI 操作修改或删除。

Docker 返回重启成功只表示 API 接受了操作，不代表应用恢复；必须再次执行容器和 HTTP 检查，并分别记录操作结果与健康结果。

### 4.5 大盘页面

建议首版页面：

- **总览**：整体健康摘要、异常服务、最近变化、下次备份时间、最近备份结果、Bark/Docker 集成状态。
- **服务**：列表显示名称、容器运行状态（如已启用）、HTTP 状态、最近检查时间、持续时间；支持添加、编辑、停用、立即检查。
- **服务详情**：检查配置、最近状态转换、失败原因、最近自愈动作及冷却剩余时间。
- **备份**：备份计划、来源清单、执行历史、文件大小、手动触发、下载与恢复指引。
- **事件与审计**：按服务、事件类型、时间过滤异常、恢复和操作记录。
- **设置**：认证、Bark、Docker 模式、备份目录与保留、时区、数据保留策略。

首屏突出异常和下一步可执行动作，不做复杂图表；当前只存状态事件，不展示伪造的高频性能曲线。

### 4.6 主机资源监控

Haven 在宿主机 systemd 环境运行，使用 `psutil` 读取宿主机视角的实时数据，不依赖 Docker 容器统计：

- CPU 使用率和逻辑核心数。
- 内存总量、已用、可用及使用率。
- 根文件系统总量、已用、可用及使用率。
- 1/5/15 分钟 Load Average 和系统 uptime。
- 通过 `GET /api/v1/host` 提供给已认证的大盘，每 15 秒刷新。

第一版展示即时快照，不写入高频指标历史。指标采集失败应显示不可用，不应让 HTTP 服务探活停止。后续可增加阈值和采样历史，再提供趋势图及主机资源告警。

### 4.7 单用户 TOTP 登录

日常登录只使用 TOTP 动态验证码，不设置用户名和密码。首次启动必须有安全的绑定流程：服务生成随机 TOTP 秘钥并以一次性方式展示二维码/密钥，用户在认证器应用中添加后输入当前验证码确认绑定。绑定成功后立即使初始化流程失效。若服务已绑定，不再提供公开重置入口；恢复需要持有宿主机控制权，通过本地管理命令或删除指定认证状态后重新绑定，并记录恢复操作。

TOTP 是第二因素协议，单独使用时本质上是持有者凭证，不能提供密码之外的独立因素；因此保护重点是避免种子泄露、验证码暴力尝试和初始化劫持。绑定过程应要求初始化令牌（首次运行生成并仅打印一次，或从只读 Secret 文件提供），且初始化页面应仅从本机/受信任管理网络访问。公网开放前应先完成绑定。

成功验证后签发随机高熵会话 Cookie，只在数据库中保存其 SHA-256 哈希；Cookie 设置 `Secure`、`HttpOnly`、`SameSite=Strict`，限定路径及合理有效期。登录与 TOTP 校验端点按来源和账户限速，限制时间窗口容差，并防止同一时间步验证码重复使用。提供退出、会话过期与全局撤销功能。敏感写操作要求 CSRF Token。API Token 是供自动化使用的独立可选机制，只保存哈希且可单独撤销，不作为网页登录的必需项。

### 4.8 状态查询 API

API 版本前缀建议 `/api/v1`。管理 API 与状态 API 默认都需要认证；状态 API 不返回秘密、内部任意文件路径或敏感 URL 查询参数。

| 方法与路径 | 用途 |
| --- | --- |
| `GET /api/v1/status` | Haven 总体状态、异常计数、最近备份摘要 |
| `GET /api/v1/host` | CPU、内存、磁盘、负载与 uptime 的宿主机快照 |
| `GET /api/v1/services` | 服务列表及当前汇总状态 |
| `GET /api/v1/services/{id}` | 单服务状态及最近检查信息 |
| `POST /api/v1/services/{id}/check` | 手动触发检查 |
| `GET /api/v1/events` | 分页查询状态变化事件 |
| `GET /api/v1/backups` | 查询备份记录 |
| `POST /api/v1/backups` | 手动创建备份任务 |
| `POST /api/v1/services/{id}/restart` | 白名单目标的人工重启，Docker 模式可用 |

`GET /health` 继续作为 Haven 自身存活/就绪检查，供 Caddy 或 Docker healthcheck 使用；它不等同于被监控服务汇总状态。状态响应包括 `status`、`checked_at`、`last_success_at`、`failure_reason`、`consecutive_failures` 和可选 `container` 摘要。支持基于 `updated_at` 的增量查询和分页上限。

## 5. 数据库设计

使用 SQLite + SQLAlchemy Async，单 Haven 实例写入。所有时间以 UTC Unix 毫秒整数存储（字段后缀 `_at`），避免 SQLite 时区解析差异；页面按 `HAVEN_TIMEZONE` 格式化。主键使用 UUID 字符串（36 字符），外键启用 `PRAGMA foreign_keys=ON`。状态字段用受约束的短字符串，JSON 仅用于有限扩展属性，不用它替代可查询列。

### 5.1 表结构

#### `auth_state`：唯一认证配置

| 列 | 类型 | 约束/说明 |
| --- | --- | --- |
| `id` | INTEGER | 主键，固定为 1，确保单例 |
| `totp_secret_ciphertext` | BLOB | 加密后的 TOTP 秘钥；由外部 Secret 提供的主密钥解密 |
| `totp_secret_nonce` | BLOB | AEAD 随机 nonce |
| `encryption_key_version` | INTEGER | 主密钥版本，支持密钥轮换 |
| `enabled` | BOOLEAN | 绑定完成才为 true |
| `last_accepted_step` | INTEGER NULL | 最近接受的 TOTP 时间步，防止同一码重放 |
| `failed_attempts` | INTEGER | 当前限速窗口失败数 |
| `locked_until_at` | INTEGER NULL | 暴力尝试锁定截止时间 |
| `created_at` / `updated_at` | INTEGER | 创建及更新时刻 |

不存密码、不存恢复明文种子。使用由宿主机 Secret 文件提供的 256-bit 主密钥，以 AES-256-GCM 或 ChaCha20-Poly1305 在应用层加密 TOTP 秘钥；密文和主密钥分开存放。SQLite 或备份泄露本身不应直接暴露 TOTP 秘钥。密钥丢失时需走本机重绑流程。

#### `auth_sessions`：网页登录会话

| 列 | 类型 | 约束/说明 |
| --- | --- | --- |
| `id` | TEXT | 主键 UUID |
| `token_hash` | BLOB | Cookie 随机令牌的 SHA-256 哈希，唯一 |
| `created_at` | INTEGER | 创建时间 |
| `expires_at` | INTEGER | 过期时间 |
| `last_seen_at` | INTEGER | 最近使用时间 |
| `revoked_at` | INTEGER NULL | 撤销时间 |
| `source_fingerprint` | TEXT NULL | 可选截断/脱敏来源信息，不存完整敏感头 |

索引：唯一索引 `ux_auth_sessions_token_hash(token_hash)`；索引 `ix_auth_sessions_expires_at(expires_at)`。会话令牌仅通过 Cookie 返回，不落日志；定期删除已过期/撤销会话。

#### `api_tokens`：可选程序化访问令牌

| 列 | 类型 | 约束/说明 |
| --- | --- | --- |
| `id` | TEXT | 主键 UUID |
| `name` | TEXT | 令牌标签，长度受限 |
| `token_hash` | BLOB | SHA-256 哈希，唯一 |
| `scopes` | TEXT | 允许范围的 JSON 数组，例如 `status:read` |
| `created_at` | INTEGER | 创建时间 |
| `last_used_at` | INTEGER NULL | 最近使用时间 |
| `expires_at` | INTEGER NULL | 可选过期时间 |
| `revoked_at` | INTEGER NULL | 撤销时间 |

只在创建时展示原始 Token 一次。读状态与执行操作应使用不同 scope。

#### `monitored_services`：监控目标配置

| 列 | 类型 | 约束/说明 |
| --- | --- | --- |
| `id` | TEXT | 主键 UUID |
| `name` | TEXT | 必填，长度 1-120 |
| `enabled` | BOOLEAN | 是否调度检查 |
| `url` | TEXT NULL | HTTP(S) 地址；写入前校验长度及协议 |
| `http_method` | TEXT | 默认 GET，约束为允许方法集合 |
| `expected_status_codes` | TEXT | JSON 数组，默认 `[200]` |
| `expected_text` | TEXT NULL | 可选短文本匹配，不保存响应体 |
| `timeout_seconds` | REAL | 1-30 |
| `interval_seconds` | INTEGER | 建议 30-86400 |
| `failure_threshold` | INTEGER | 连续失败阈值，建议 1-10 |
| `container_name` | TEXT NULL | Docker 模式下精确名称 |
| `autoheal_enabled` | BOOLEAN | 默认 false |
| `created_at` / `updated_at` | INTEGER | 时间戳 |

索引：`ix_monitored_services_enabled(enabled)`。`name` 建议唯一（大小写折叠后的唯一性由服务层校验）；删除目标用软停用或显式删除并保留审计，事件的外键使用 `ON DELETE RESTRICT` 或软删除，避免丢失审计上下文。

#### `service_states`：每个目标一条当前状态

| 列 | 类型 | 约束/说明 |
| --- | --- | --- |
| `service_id` | TEXT | 主键及外键 -> `monitored_services.id` |
| `overall_status` | TEXT | `unknown` / `up` / `degraded` / `down` |
| `container_status` | TEXT NULL | `running` / `exited` / `restarting` / `unhealthy` / `missing` / `unknown` |
| `endpoint_status` | TEXT NULL | `up` / `down` / `not_configured` / `unknown` |
| `last_checked_at` | INTEGER NULL | 最近完成检查时间 |
| `last_success_at` | INTEGER NULL | 最近一次完整成功时间 |
| `consecutive_failures` | INTEGER | >= 0 |
| `last_http_status` | INTEGER NULL | 最近 HTTP 状态码 |
| `last_latency_ms` | INTEGER NULL | 最近延迟毫秒 |
| `last_error_code` | TEXT NULL | 受控错误分类，不含原始 URL/凭据 |
| `last_error_summary` | TEXT NULL | 截断、脱敏的展示摘要 |
| `updated_at` | INTEGER | 最近更新 |

#### `check_events`：检查记录与状态变化历史

| 列 | 类型 | 约束/说明 |
| --- | --- | --- |
| `id` | TEXT | 主键 UUID |
| `service_id` | TEXT | 外键 -> `monitored_services.id` |
| `started_at` / `finished_at` | INTEGER | 检查起止时间 |
| `result` | TEXT | `up` / `failed` / `unknown` |
| `failure_reason` | TEXT NULL | `container_down`、`endpoint_timeout` 等分类 |
| `http_status` | INTEGER NULL | HTTP 状态码 |
| `latency_ms` | INTEGER NULL | 延迟 |
| `state_changed` | BOOLEAN | 是否触发状态转换 |
| `details_json` | TEXT NULL | 有限、安全的结构化详情；禁止响应体和秘密 |

索引：`ix_check_events_service_time(service_id, started_at DESC)`、`ix_check_events_time(started_at)`、`ix_check_events_transition(state_changed, started_at DESC)`。按保留天数批量删除过期数据；避免每分钟所有目标都无限积累时，可配置为只保存失败及状态变化事件，正常检查只更新 `service_states`。

#### `backup_jobs`：备份执行记录

| 列 | 类型 | 约束/说明 |
| --- | --- | --- |
| `id` | TEXT | 主键 UUID |
| `trigger_type` | TEXT | `scheduled` / `manual` |
| `status` | TEXT | `queued` / `running` / `succeeded` / `failed` / `interrupted` / `deleted` |
| `started_at` / `finished_at` | INTEGER NULL | 执行时间 |
| `archive_name` | TEXT NULL | 仅保存归档 basename，不接受任意路径 |
| `archive_size_bytes` | INTEGER NULL | 文件大小 |
| `manifest_json` | TEXT | 本次包含文件的脱敏清单 |
| `sha256` | TEXT NULL | 归档完整性摘要 |
| `error_code` | TEXT NULL | 受控错误分类 |
| `error_summary` | TEXT NULL | 截断后的安全摘要 |
| `created_at` | INTEGER | 记录创建时间 |

索引：`ix_backup_jobs_created_at(created_at DESC)`、`ix_backup_jobs_status(status)`。归档删除时先验证其 basename 位于配置备份根目录内，再删除文件并更新记录；不能将用户传入路径直接用于文件操作。

#### `notification_events`：通知状态与去重

| 列 | 类型 | 约束/说明 |
| --- | --- | --- |
| `id` | TEXT | 主键 UUID |
| `dedupe_key` | TEXT | 故障周期及通知类别的去重键 |
| `event_type` | TEXT | `service_down` / `service_recovered` / `backup_failed` 等 |
| `entity_id` | TEXT NULL | 服务或备份任务 ID |
| `status` | TEXT | `pending` / `sent` / `failed` / `suppressed` |
| `attempt_count` | INTEGER | 已尝试发送次数 |
| `created_at` / `last_attempt_at` | INTEGER | 创建和最近尝试时间 |
| `next_allowed_at` | INTEGER NULL | 冷却结束时间 |
| `sent_at` | INTEGER NULL | 成功发送时间 |
| `last_error` | TEXT NULL | 脱敏且截断 |

索引：`ix_notification_events_dedupe(dedupe_key, created_at DESC)`、`ix_notification_events_pending(status, next_allowed_at)`。不要因通知表锁住健康检查事务；通知发送在提交状态变化后异步执行。

#### `operation_audit`：不可由普通 UI 修改的操作审计

| 列 | 类型 | 约束/说明 |
| --- | --- | --- |
| `id` | TEXT | 主键 UUID |
| `actor` | TEXT | `owner` / `system` |
| `action` | TEXT | `service.create`、`container.restart`、`backup.delete` 等受控动作 |
| `target_type` / `target_id` | TEXT | 目标类型与 ID |
| `source` | TEXT | `web` / `api` / `scheduler` / `recovery_cli` |
| `outcome` | TEXT | `succeeded` / `failed` / `denied` |
| `reason` | TEXT NULL | 操作原因或关联故障 ID |
| `details_json` | TEXT NULL | 脱敏的前后状态摘要，不含 Token、密钥和原始 URL 查询串 |
| `created_at` | INTEGER | 操作发生时间 |

索引：`ix_operation_audit_time(created_at DESC)`、`ix_operation_audit_target(target_type, target_id, created_at DESC)`、`ix_operation_audit_action(action, created_at DESC)`。审计采用 append-only 应用规则，界面只读；保留 180 天后按策略清理或导出。

#### `app_settings`：非秘密应用设置

| 列 | 类型 | 约束/说明 |
| --- | --- | --- |
| `key` | TEXT | 主键，使用受控配置键 |
| `value_json` | TEXT | 经 Pydantic 校验后的 JSON 值 |
| `updated_at` | INTEGER | 更新时间 |

Bark URL/key、TOTP 秘钥加密主密钥、初始化令牌、会话签名材料等秘密不放在该表；优先由 Docker Secret 或只读文件注入。URL 中的 key 不回显且日志脱敏。

### 5.2 关系概览

```mermaid
erDiagram
    MONITORED_SERVICES ||--|| SERVICE_STATES : current_state
    MONITORED_SERVICES ||--o{ CHECK_EVENTS : history
    MONITORED_SERVICES ||--o{ OPERATION_AUDIT : target
    BACKUP_JOBS ||--o{ OPERATION_AUDIT : target
    MONITORED_SERVICES ||--o{ NOTIFICATION_EVENTS : alerts
    AUTH_STATE ||--o{ AUTH_SESSIONS : issues
```

### 5.3 SQLite 约束、迁移与维护

- 外键约束启用；为枚举类字段添加 `CHECK` 约束，并为计数、超时、大小等数值设合理上下界。
- 状态快照按服务 ID 一对一；服务删除采用软删除/停用，历史记录不因级联删除而消失。
- WAL 模式、`busy_timeout` 与单实例运行；备份事务应短，避免压缩期间长期占有写锁。
- 以 `schema_version`（或 Alembic 版本表）管理迁移；数据库文件首次创建可建表，但后续结构变更必须按序迁移。不要依赖 `metadata.create_all()` 更新既有 schema。
- 每次迁移前创建 SQLite 一致性快照；迁移失败则保持旧库可恢复并使应用启动失败，不静默运行部分 schema。
- 为状态与配置写事务设置短事务边界；不要在事务内执行网络请求、Bark 请求或压缩。
- 数据保留：健康检查正常样本可不落历史表；失败/转换事件默认 90 天；备份任务记录默认 365 天或随归档保留；审计默认 180 天；过期清理按小批次执行。
- 本地归档可能包含 `.env` 和服务数据；主数据库与备份都应限制文件权限，备份不加密意味着本机磁盘访问者可能读取内容。

## 6. 认证与公网安全

- Caddy 负责 HTTPS、证书续期和 Host 校验；Haven 不直连公网。上游仅允许 Caddy 所在网络访问。
- Haven 管理 UI 使用单用户 TOTP 登录，不设置账号密码；首次绑定需一次性初始化令牌并在受信任网络完成。TOTP 秘钥加密后存储，登录失败限速，验证码时间步不可重放。
- 使用安全、HttpOnly、SameSite Cookie；所有改变状态的浏览器请求实施 CSRF 防护；支持会话撤销与可选 TOTP 认证器迁移流程。
- API 支持会话认证；为外部自动化调用提供可撤销的随机 API Token，数据库只存哈希、限制权限并可轮换。
- CORS 默认关闭；响应设置安全相关 headers；生产环境关闭或保护 Swagger 文档。
- Bark key、初始化令牌和 API token 不进日志、不回显；配置备份时提醒 `.env` 明文风险。
- URL 探活存在 SSRF 风险，限制协议、重定向、地址范围、超时、响应体大小和请求频率。
- `GET /health` 仅公开最少的 Haven 自身状态，不泄漏配置、版本细节或监控目标；可以通过部署设置限制外部访问。
- SQLite 与备份目录使用最小文件权限；备份目录不挂载到 Caddy 静态文件根目录。
- 自愈白名单与 Docker Socket 属高权限功能，需单独启用并在设置页展示权限说明。

## 7. 资源与可靠性

针对 2 GB 内存主机：

- 单 Haven 进程、单调度器实例，不引入 Redis、消息代理或独立时序数据库。
- 健康检查按目标错峰调度，限制并发请求数（默认 5），每次请求有硬超时。
- 不保存全量响应体；事件和备份记录采用保留策略清理。
- 备份压缩采用流式处理并限制并发，避免将整个大文件读入内存。
- 主机资源提供即时快照，不存高频历史；后续再按需要加入阈值告警和趋势数据。
- Docker SDK 调用和压缩等阻塞工作放入受控线程任务或独立任务执行器，不能阻塞 FastAPI 事件循环。
- 后台任务采用数据库状态和唯一运行锁防止重复执行；进程退出时让任务留下可识别的中断状态。
- SQLite 开启 WAL（验证部署文件系统支持），合理设置 busy timeout；单实例部署，备份不跨文件系统原子操作。

## 8. 配置建议

沿用 `HAVEN_` 前缀，建议新增配置类别：

| 类别 | 示例配置 |
| --- | --- |
| 认证 | `HAVEN_AUTH_ENABLED`、`HAVEN_SESSION_SECRET_FILE`、`HAVEN_TOTP_ENABLED` |
| 网络 | `HAVEN_TRUSTED_PROXY`、`HAVEN_ALLOWED_HOSTS` |
| Docker | `HAVEN_DOCKER_ENABLED`、`HAVEN_DOCKER_SOCKET` |
| 检查 | `HAVEN_CHECK_INTERVAL_SECONDS`、`HAVEN_CHECK_TIMEOUT_SECONDS`、`HAVEN_CHECK_CONCURRENCY` |
| Bark | `HAVEN_BARK_URL`、`HAVEN_BARK_KEY_FILE`、`HAVEN_BARK_GROUP` |
| 备份 | `HAVEN_BACKUP_DIR`、`HAVEN_BACKUP_RETENTION_COUNT`、`HAVEN_BACKUP_TIME` |
| 保留 | `HAVEN_EVENT_RETENTION_DAYS`、`HAVEN_AUDIT_RETENTION_DAYS` |

密钥放在权限受限的 `/etc/haven/haven.env`，由 systemd `EnvironmentFile` 注入；非秘密运行设置可使用环境变量覆盖。

## 9. 部署拓扑

Haven 作为系统用户 `haven` 的 systemd unit 运行，工作目录 `/opt/haven`，数据库位于 `/var/lib/haven/haven.db`，环境密钥放在权限为 `0640` 的 `/etc/haven/haven.env`。服务监听 `127.0.0.1:8000`，Caddy 反代至该地址并终止 TLS。systemd 使用 `ProtectSystem=strict`、`ProtectHome=true` 等沙箱选项，只允许写入 StateDirectory。

基础运行不要求 Docker 权限。要监控容器时，将 `haven` 加入 `docker` 组；该权限近似宿主机 root，应作为独立部署选择明确启用。用户配置服务的 URL 使用宿主机可达地址和已发布端口，例如 `http://127.0.0.1:8080/health`。

## 10. 错误与告警语义

| 故障 | 监控状态 | 默认动作 |
| --- | --- | --- |
| 容器不存在/停止 | 异常 | 告警；若在自愈白名单则按策略重启 |
| Docker Engine 不可用 | 未知/检查错误 | 告警 Docker 集成异常，不执行重启 |
| 容器运行但 HTTP 失败 | 异常 | 告警；仅显式开启策略时尝试一次重启 |
| HTTP 失败但容器健康 | 端点异常 | 记录 endpoint 原因，允许策略选择不重启 |
| Bark 失败 | 通知降级 | 本地记录并冷却重试，不递归告警 |
| 备份失败/空间不足 | 备份异常 | 停止写入、记录错误并通知 |
| Haven 数据库不可用 | Haven 降级 | `/health` 返回 503；任务停止或失败关闭 |

`unknown` 与 `down` 分开，避免把检查基础设施故障误报为被监控服务确定宕机。

## 11. 验收标准

- 可通过页面新增、编辑、停用一个仅 HTTP 的服务目标，并查看当前状态及状态转换。
- 运行中容器的正常/异常 URL 检查能按连续失败阈值正确改变状态；容器停止能被单独识别（Docker 模式）。
- 失败通知只在状态转换和冷却到期时发送；恢复时可见恢复通知；Bark 故障不导致调度阻塞。
- 默认无 Docker Socket 时，不出现重启能力；Docker 模式下非白名单目标无法通过 API 或 UI 重启。
- 自动重启满足重试上限和冷却时间，操作可在审计页面追溯；重启命令成功后仍需二次探活确认恢复。
- 备份包含配置清单内文件，gzip 归档校验通过；保留策略按数量清理；数据库备份在写入期间可恢复。
- 至少完成一次隔离目录的人工恢复演练，并记录步骤与结果。
- 未登录用户不能访问管理页面和状态 API；公网访问由 Caddy 提供 TLS，Haven 上游端口不直接公网暴露。
- `/health` 成功与数据库故障的 200/503 行为保持清晰且与目标服务状态分离。

## 12. 分阶段实施

1. **基础监控**：TOTP、HTTP 探活、状态 API、Bark 异常/恢复通知和服务面板。
2. **宿主机服务**：systemd 部署、主机资源快照、Caddy 反代。
3. **Docker 监控**：Docker SDK 读取容器状态及 healthcheck；仅在显式授予 Docker 组权限时启用。
4. **本地备份**：路径清单、流式 gzip、计划任务、保留策略、执行记录和人工恢复演练。
5. **受控自愈与加固**：白名单重启、冷却、重试限制、审计、事件清理和安全配置检查。

前端用 Node.js 22+ 构建，Python 包携带 `src/haven/static/` 生产资源。开发时分别运行 `uv run haven` 与 `npm --prefix frontend run dev`；Vite 代理 `/api` 到 FastAPI。生产通过 systemd 运行 Haven，Caddy 反代至 `127.0.0.1:8000`。Docker Engine 仅作为被监控目标的可选集成，不用于部署 Haven。

## 13. 当前仓库差距

现有项目采用 FastAPI、SQLite、APScheduler、Vue 3/Vite 和 systemd；Docker SDK 仅用于可选的本机容器健康检查。备份和自动自愈仍是后续工作。
