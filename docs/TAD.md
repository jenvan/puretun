# PureTun 技术架构文档（TAD）

**当前架构基线：M18 已交付（M16 RDP 首版范围收敛）。** 需求以 [PRD](PRD.md) 为准，交付及验证顺序见[编码计划](CODING_PLAN.md)，资源实测见[资源评估](ASSETS.md)。

## 1. 当前基线与演进边界

M9 使用 Go 1.26、标准 OpenSSH 反向转发、内存连接注册表和本机 Unix socket CLI。用户和业务覆盖已迁入 SQLite；新建库为空，无默认账号。启动文件不写入业务数据。

M10 已完成多用户多连接、具名 SSH 公钥、持久映射（子域/固定端口预约）、映射开关与在线保存临时隧道，命名映射的 BindAddr 编码与 Web-only 逻辑端口已用真实 OpenSSH 10.2 验证。

M11 已完成 Web 骨架与身份：Vue 3 + TypeScript + Vite + Tailwind 前端、四级静态资源来源、管理员一次性初始化、Argon2id 登录与可撤销会话、TOTP/恢复码、再认证、个人中心与最后管理员保护。

M12 已完成用户映射页面与私有 HTTP 网关：紧凑列表/分组/筛选/命令复制、HTTP 默认私有并可切换匿名、根域一次性授权码、子域 host-only 网关会话、停用/切回私有即时终止既有匿名业务流。

M13 已完成管理面与审计：管理后台（概览/用户/映射/连接/系统设置/审计）、CLI 按用户/映射/连接语义重命名、审计与连接历史、按日流量汇总与保留策略、证书列表/热加载、备份入口、频控封禁查看与解除、每用户出站代理授权与解析后固定 IP 拨号。

M14 已完成浏览器远程访问：/ssh 与 /vnc 路由、ghostty-web 终端与 Go SSH client、noVNC 二进制桥接、目标指纹确认/变化阻断与显式替换、凭据不落库、资源懒加载/预压缩/摘要清单与可选 ghostty-web 镜像回退。

M15 已完成 PWA、明暗主题、移动端适配、正式多阶段构建与部署加固：公共壳 Service Worker 只缓存静态壳、不缓存认证/API/私有内容/WebSocket；manifest/图标/离线页；Docker 前端 + Go 双阶段与只读 compose；systemd 加固；`make release-check`；1000 并发隧道实测。

M16 首版已交付：`/rdp` 页面、IronRDP 资源同源懒加载、RDCleanPath v1 DER 握手、X.224 透传与目标 TLS 终结、证书链回传、`rdp_known_certs` 首次确认/变化阻断/显式替换、会话桥接与并发/空闲限制。已在启用 NLA 的真实 Windows 目标上完成本地账号登录、桌面显示、全屏、错误凭据提示和停用映射断开会话；首版支持启用 NLA 的 Windows 本地账号，域账号、剪贴板与其他版本不在首版范围。当前部署命令见[操作手册](OPERATIONS.md)。

M18 已加入 TCP 映射的 SSH 本地转发模式（`tcp_access=ssh`）和映射级访问公钥：不开放公网 TCP 端口，所有者账号或映射公钥通过标准 SSH `-L` 经既有反向语义绑定访问；映射公钥只允许所属映射，不能 shell/exec/`-R`/出站；任何身份都不能访问他人映射。

M10 起继续引入多用户多连接、持久映射、Web/PWA 与浏览器远程访问。M9 已删除 SHA-256 密码、空账号开放模式、YAML 业务写入和重复的配置覆盖 flag，不自动导入旧账号。若确认存在需保留的数据，另行确定一次性离线导入步骤。

xtun 提供面板交互、远程前端与 RDP 协议实现参考。PureTun 的远程连接建立在现有 SSH 反向通道上，保持标准 OpenSSH 接入。参考范围限于本需求涉及的 Web 功能，按 PRD 范围实施。

## 2. 架构与技术选型

```mermaid
flowchart TB
    Browser[浏览器 / PWA] --> Web[统一 Web 入口]
    Web --> API[认证 / API / WebSocket / webhook]
    Web --> Static[前端资源 / SPA 路由]
    Web --> HTTP[子域 HTTP 访问网关]
    CLI[本机 CLI] --> Socket[Unix socket]
    API --> Service[业务服务层]
    Socket --> Service
    Service --> DB[(SQLite)]
    Service --> Runtime[连接 / 绑定 / 远程会话注册表]
    SSHClient[标准 OpenSSH 客户端] --> SSHD[SSH 接入]
    SSHD --> Service
    SSHD --> Runtime
    HTTP --> Runtime
    API --> Remote[SSH / VNC / RDP 适配器]
    Remote --> Runtime
    Runtime --> Channel[forwarded-tcpip 反向通道]
    Channel --> SSHClient
    SSHClient --> Target[用户内网目标服务]
```

| 层次 | 选型与职责 |
|---|---|
| 服务端 | Go、`net/http`、`httputil.ReverseProxy`、`golang.org/x/crypto/ssh`，沿用现有生命周期与代理逻辑 |
| 业务服务 | 身份、用户、映射、连接、设置、证书、统计和审计，Web 与 CLI 共用 |
| 数据层 | `database/sql` + `modernc.org/sqlite` + 有版本迁移，SQL repository，保持纯 Go 构建 |
| 前端 | Vue 3 + TypeScript + Vite + Tailwind CSS + shadcn-vue，Lucide 图标，`qrcode-generator` 渲染 TOTP 二维码，路由级分包 |
| 发行 | 构建时生成前端及预压缩资源，Go embed 单二进制，仓库忽略 dist |
| 浏览器远程 | ghostty-web 终端、noVNC、IronRDP WASM，版本和资源规则见[资源评估](ASSETS.md) |

映射编辑、管理员表格、终端状态与 PWA 共用前端状态和组件，采用 Vue SPA。生产同一服务的一个 Web 端口承载页面、API、WebSocket 和 webhook。SSH 监听与用户授权的公网 TCP 端口独立。生产可在外部反向代理统一 TLS（`compose.prod.yaml` + Caddy，PureTun 只监听内部 HTTP），也可由服务端在该 Web 监听上终止 TLS（`compose.host.yaml` 或自有证书部署），不要求为页面另开端口。外部反代必须保留 Host 并传递 `X-Forwarded-Proto: https`；仅当直连对端是回环/私网反代时才采信该头，应用据此生成安全 cookie、映射 URL 与网关授权回调。

### 目标目录

```text
cmd/puretun/
  main.go
  config.default.yaml          # 唯一纳入版本管理的默认模板
  cmd/                         # cobra 入口与本机管理客户端
internal/
  config/                      # 基础配置、来源和有效配置合成
  database/                    # 打开、迁移、备份
  model/                       # 持久领域类型
  repository/                  # SQL 访问
  service/                     # Web / CLI / SSH 接入共用业务规则
  auth/                        # 密码、会话、TOTP、授权
  api/                         # HTTP API、WebSocket、webhook 路由
  admin/                       # 本机 Unix socket 适配与救援
  web/                         # 静态资源、开发代理、SPA、embed
    dist/                      # 构建生成并忽略
  remote/{ssh,vnc,rdp}/         # 浏览器协议适配
  sshd/                        # 标准 OpenSSH 接入
  session/                     # 运行时连接、绑定和索引
  proxy/{http,tcp}/             # HTTP 网关、公网 TCP
  util/
frontend/                      # 前端源码、锁文件及 Vite 配置
  src/
  public/
docs/
Dockerfile
compose.yaml
compose.prod.yaml
compose.host.yaml
.env.example
.env                           # 可选、忽略
config.yaml                    # 可选、忽略
go.mod / go.sum / Makefile / AGENTS.md / README.md
```

根目录配置整理针对部署文件，正常 Go 文件和项目文档继续保留。删除旧 `configs/puretun.yaml` 默认副本。默认 YAML 在 `cmd/puretun` 包中 embed，再注入配置加载器，遵守 Go embed 路径范围。运行目录 `web/` 是部署覆盖目录，前端源码统一放 `frontend/`。

## 3. 配置分层与生效

### 3.1 优先级与边界

可后台管理业务配置的有效值按以下顺序选取。

1. SQLite 中管理员明确保存的覆盖值，包含需加密的业务凭据。
2. 进程环境变量。
3. `.env` 补充的环境变量。
4. 进程工作目录中的 `config.yaml`，或 `--config` 指定的同层文件。
5. 唯一的 `config.default.yaml`。
6. 代码默认值。

`.env` 只补未设置的进程变量。已设置为空的环境变量也算已设置，交由字段校验判断。使用可选值表示区分 unset、`false`、`0` 和空字符串。后台删除覆盖值时重新使用低层值，不能把删除解释为零值。后台展示有效值、来源、配置版本及生效状态，敏感值仅显示是否已配置。运行时的“根目录”指部署工作目录。`.env` 固定从工作目录加载，`--config` 只替换 YAML 来源。显式配置文件缺失或格式错误应报错，未显式指定且缺少可选文件时使用下层默认。`init` 默认在工作目录生成 `config.yaml`，沿用已有文件先备份的行为。

| 类别 | 典型配置 | 生效与管理 |
|---|---|---|
| 启动基础设施 | DB 路径、Web/SSH 监听、管理 socket、SSH host key 路径、根域名、APP_SECRET_KEY、Web 静态资源位置 | env/YAML 与默认层提供，后台只读，修改后重启 |
| 可管理业务配置 | 默认连接时长、配额、端口池、频控、TOTP/匿名访问策略、egress、assets 镜像、审计/统计保留、通知凭据、证书登记 | DB 可覆盖，按能力热生效，保存前完整校验 |
| 持久业务实体 | 用户、公钥、映射、会话、主机指纹、审计 | SQLite 维护，使用专门业务操作 |
| 运行时状态 | SSH 连接、绑定、打开的远程通道、即时计数 | 内存维护，重启后由客户端重连恢复 |

M9 已实现配置层合成与白名单。键及默认值见[内置模板](../cmd/puretun/config.default.yaml)，环境键见 [`.env.example`](../.env.example)。除 `APP_SECRET_KEY` 外，环境键为 `PURETUN_` 加大写字段路径，点替换为下划线。启动仅接受 `--config` 选择 YAML，CLI 客户端用 `--socket` 选择本机服务端。`--web-dir` 与 `--web-dev` 到 M11 加入，按 §7.1 处理。

M10 新增以下可管理配置键，均可在 SQLite 覆盖（`account_defaults` 与 `tcp_pool` 整块为受管字段）：

| 键 | 默认 | 语义 |
|---|---|---|
| `tcp_pool.web_only_range` | `[60000, 60999]` | Web-only 映射（SSH/VNC/RDP 未公开 TCP 时）的内部逻辑端口区间；不创建公网监听，不得与 `tcp_pool.range` 或服务监听端口重叠 |
| `account_defaults.max_connections` | `8` | 每用户并发 SSH 连接默认配额 |
| `account_defaults.max_mappings` | `20` | 每用户映射数量默认配额 |
| `account_defaults.allow_tcp` | `true` | 新用户是否允许原生公网 TCP 暴露 |
| `web.homepage_hosts` | `puretun.cn` | 允许展示官网首页并作为根域别名处理的域名，逗号分隔；后台可热更 |
| `web.unknown_host_status` | `404` | 未配置域名的 HTTP 状态，400–599；后台可热更 |
| `web.unknown_host_body` | 空 | 未配置域名的纯文本正文；为空时回退状态标准文本，最大 4096 字节；后台可热更 |
| `web.session_ttl` | `12h` | 密码-only Web 登录会话有效期；到期需重新登录 |
| `web.totp_session_ttl` | `720h` | 完成 TOTP 或启用 TOTP 后的完整 Web 会话有效期（30 天） |
| `web.reauth_ttl` | `5m` | 敏感操作的再认证窗口 |
| `web.setup_token_ttl` | `30m` | 一次性初始化令牌有效期 |
| `web.gateway_ttl` | `720h` | 子域网关会话（host-only cookie）有效期；仍受根会话/用户/映射状态校验约束 |
| `web.gateway_code_ttl` | `1m` | 根域授权码一次性有效期 |
| `retention.audit_days` | `90` | 审计保留天数 |
| `retention.connection_days` | `30` | 连接历史保留天数 |
| `retention.traffic_days` | `365` | 按日流量汇总保留天数 |
| `traffic.flush_interval` | `1m` | 在线流量写入日汇总的周期 |
| `remote.max_sessions` | `4` | 每个映射的并发远程会话上限 |
| `remote.idle_timeout` | `30m` | 远程会话空闲超时，超时关闭 WebSocket 与目标连接 |

用户级 `max_connections`、`max_mappings`、`allow_tcp` 为可空覆盖：`NULL` 继承上表默认值，显式 `false`/数值才覆盖。连接配额在 SSH 连接注册时原子校验；映射配额在创建映射的事务内按用户计数校验。用户映射创建时若未指定 HTTP 子域，由服务端按 `domain.subdomain_length` 生成并持久预约。

### 3.2 写入与运行时一致性

后台与 CLI 通过 service 写数据库，不回写 `.env` 或 YAML。设置保存带 revision，冲突返回可理解的错误。业务变更先校验、检查占用并预留所需资源，再在事务中提交期望状态，更新不可变有效配置快照并应用运行时变更。资源变更串行化，网络操作避免持有注册表全局锁。

数据库事务与监听器/连接关闭之间存在失败窗口。持久记录期望版本和应用状态，应用失败显示失败或待重试，保留可恢复信息，重试操作幂等。启动时从 DB 重建期望状态。接口只有确认实际生效后才报告已生效。禁用、过期、撤权先在授权入口阻止新访问，再收敛已有连接的清理，避免旧快照继续放行。

M9 的 Unix socket 配置接口使用全局 `revision` 防止并发覆盖，返回 `effective`、`desired`、`applied_revision` 和状态。默认连接时长与新建账号默认有效期可在没有其他待应用变更时即时更新。其余覆盖以 `pending` 保存，重启时验证完整期望配置并预绑定监听器，成功后标记 `applied`；失败标记 `failed` 并停止启动。`settings inspect` 及 `--offline` 提供本机修复入口。设置管理 UI 和其他热更新订阅随对应业务阶段接入。

时长 `0` 表示无限，unset 表示继承。端口池修改需检查启动监听、已有预约和在线占用，冲突时拒绝保存并返回冲突项。证书先完整解析校验，再原子替换有效证书集，失败保留可用证书。

## 4. 数据与密钥

M9 以[迁移 001](../internal/database/migrations/001_initial.sql)建立 `users`、`settings`、`settings_state` 和 `install_key`。M10 的[迁移 002](../internal/database/migrations/002_mappings.sql)把 `users.account` 改为 `username`，删除用户级 `fixed_subdomain`，新增 `max_connections`、`max_mappings`、`allow_tcp` 配额列，并建立 `ssh_keys` 与 `mappings`。M11 的[迁移 003](../internal/database/migrations/003_web_auth.sql)在 `users` 增加 TOTP 密文、密钥版本、启用状态与最后成功时间步，并建立 `web_sessions`、`totp_recovery_codes`、`setup_tokens`。M12 的[迁移 004](../internal/database/migrations/004_gateway_auth.sql)建立 `gateway_codes`：`code_hash` 主键、`mapping_id` 外键级联删除、`username`/`session_id`/`return_path` 绑定与 `expires_at`/`used_at`，消费为单事务原子更新。M13 的[迁移 005](../internal/database/migrations/005_admin_audit.sql)为 `users` 增加 `allow_egress`，并建立 `audit_logs`（追加写、detail 为脱敏 JSON）、`connection_history`（连接元信息，不含终端内容/目标凭据）与 `traffic_daily`（按日/用户/映射聚合，可幂等累加）。M14 的[迁移 006](../internal/database/migrations/006_remote.sql)建立 `ssh_known_hosts`：按 `(username, mapping_id)` 唯一保存目标主机键类型、SHA256 指纹、authorized-key 行与确认时间；删除映射级联删除。M16 的[迁移 007](../internal/database/migrations/007_rdp.sql)建立 `rdp_known_certs`：按 `(username,mapping_id)` 保存目标 TLS 叶子证书 SHA256、subject、issuer、到期时间与确认时间，映射删除级联；不保存私钥或凭据。M17 的[迁移 008](../internal/database/migrations/008_user_policy_certs.sql)为 `users` 增加 `allow_http` 与唯一 `subdomain_prefix`，并建立 `tls_certificates`（PEM 证书、AES-GCM 加密私钥、到期时间与创建时间），用于管理后台上传根域证书；[迁移 009](../internal/database/migrations/009_web_only_remote.sql)将既有 SSH/VNC/RDP 映射的 `tcp_mode` 归一为 `none`。[迁移 010](../internal/database/migrations/010_mapping_access.sql)为 `mappings` 增加 `tcp_access`（`direct|ssh`，既有映射默认 `direct`），并建立 `mapping_keys` 访问公钥表；[迁移 011](../internal/database/migrations/011_mapping_host_rewrite.sql)为 `mappings` 增加 `rewrite_host`（默认 0）。迁移脚本及 SHA-256 记录一并提交，实际表结构以最新迁移为准。单节点以数据库旁的 `.lock` 文件串行化服务与离线操作，并启用 WAL、外键与 5 秒忙等待。备份通过 `VACUUM INTO` 生成一致快照。恢复验证完整性、迁移和密钥后替换数据库；不在运行期间覆盖主库。`APP_SECRET_KEY` 为 32 随机字节的标准 Base64，凭据通过 HKDF 派生 AES-GCM 密钥，随机 nonce 及按字段绑定的 AAD 防止密文互换。密钥版本随密文保存，轮换命令在停服后用单事务重加密（含设置、上传证书私钥与用户 TOTP 种子）。

M11 会话与令牌约束：`web_sessions` 以随机 `id` 对外、`token_hash`（cookie token 的 SHA-256）唯一并只存摘要，含 `auth_level`（`pending_totp`/`full`）、`reauth_at`、`revoked`；停用/过期用户登录时立即失效。`totp_recovery_codes` 以摘要为主键，`used_at` 原子消费保证一次性；`setup_tokens` 单行（`id=1`），`used_at` 由创建管理员的同一事务消费，过期或已用即拒绝。密码仍存 Argon2id，TOTP 种子用 `APP_SECRET_KEY` 派生密钥加密并以 `user:<username>:totp:v1` 为 AAD、保存密钥版本。

M10/M18 已落地的关键约束：`users.username` 主键、`role` 仅 `admin|user`；`ssh_keys` 以 `(username,name)` 与 `fingerprint` 唯一，删除用户级联删除；`mappings` 以 `(username,name)` 唯一，`subdomain` 与 `tcp_port` 用部分唯一索引做预约，协议/子域/公网 TCP 模式由 CHECK 约束保持自洽（HTTP 必有子域且不公开 TCP；`tcp` 可为 `tcp_access=direct` 的公网端口或 `tcp_access=ssh` 的仅 SSH 转发；`ssh/vnc/rdp` 可为 Web-only）；`mapping_keys` 以 `(mapping_id,name)` 与 `fingerprint` 唯一，删除映射级联删除，指纹不能与账号公钥重复。映射的 `revision` 用于乐观并发更新。运行时绑定不落库，重启由客户端重连恢复。以下为当前数据模型（由迁移 001–010 建立，后续字段以实际迁移为准）。

| 表 | 关键数据与约束 |
|---|---|
| `users` | username 唯一、角色、Argon2id 密码、启用状态、到期时间、时长/配额覆盖、允许端口及权限 |
| `ssh_keys` | user_id、名称、公钥、指纹、启用状态，归属和重复约束 |
| `mappings` | user_id、名称、分组、协议、声明目标、enabled、anonymous、子域、公网 TCP 模式/预约、`tcp_access`（direct/ssh）、`rewrite_host`、revision |
| `mapping_keys` | 映射、名称、算法、公钥、指纹（全局唯一）、启用状态、创建时间；删除映射级联删除 |
| `web_sessions` | 用户、随机 token 摘要、创建/到期/最近活动、设备信息、撤销状态、认证级别 |
| `totp_recovery_codes` | 用户、一次性恢复码摘要、使用状态，TOTP 种子及最后成功时间步随用户安全状态保存 |
| `ssh_known_hosts` | 用户/映射、目标标识、算法与主机公钥指纹、确认时间 |
| `settings` | 业务键、类型、值或密文、密钥版本、revision、应用状态 |
| `connection_history` | 连接/远程会话元信息、起止时间、结束原因及归属 |
| `traffic_daily` | 用户/映射/日期维度汇总，带可幂等更新的统计位置 |
| `audit_logs` | 操作者、动作、目标、时间、来源及脱敏结果 |
| `schema_migrations` | schema 版本与执行记录 |

持久映射和运行时绑定分离。子域和显式固定公网端口在 DB 设唯一预约约束，避免断线抢占。用户与映射等关联使用外键和显式删除策略，审计保留稳定目标标识及必要快照。删除用户时先撤权清理运行资源，再按保留策略删除相关私有数据。

SQLite 单节点部署，启用 foreign_keys、WAL、busy_timeout。短事务写入，备份使用 SQLite 一致性备份能力或受控停写快照，恢复在停服状态完成。迁移失败终止提供写服务，避免 schema 混用。不能直接复制正在写入的单个主数据库文件作为备份。

密码使用带盐、带参数的 Argon2id 编码，参数在目标硬件上评估并限制并发校验成本。会话 token、恢复码使用高熵随机数并保存摘要。TOTP 种子、通知凭据使用 APP_SECRET_KEY 派生的 AES-GCM 密钥，保存独立 nonce、版本及绑定记录用途/ID 的 AAD。密钥启动校验，受控轮换事务化重加密。数据库与密钥分开备份，密钥丢失会影响既有密文恢复。

公钥和主机指纹可明文保存。目标主机密码、用户会话临时私钥仅在当前远程连接生命周期内使用，清理可控内存引用，不写 DB、日志、浏览器持久存储或资源服务器。

## 5. 身份、授权与初始化

- 首次缺少管理员时进入受限初始化状态，通过本机控制台生成的短时一次性 token 创建管理员，验证完成后使 token 失效。生产要求显式配置 APP_SECRET_KEY，初始化接口有来源频控和并发防重复创建。
- Web 登录用户名和密码，TOTP 绑定经成功验证才启用。绑定流程为“启用 → 扫码并输入动态码 → 绑定”，绑定完成前不显示动态码/恢复码操作；启用 TOTP 时当前 Web 会话立即延长到 `web.totp_session_ttl`。更换/解绑、改密、恢复码重发和密钥管理需要近期再认证。TOTP 成功时间步与恢复码消费原子更新，防止并发重放。TOTP 强制策略尚未实现（见 `SECURITY.md` 待处理项）。
- 服务端维护可撤销会话。登录、再认证和权限变化轮换会话标识，区分待完成 TOTP 的临时状态。退出、改密后的其他设备撤销、禁用和过期立即生效；启用 TOTP 会撤销其他旧会话，管理员改密/重置 TOTP/停用会撤销目标全部 Web 会话；首次启用 TOTP 的验证码记录时间步，不能在同一时间步重放。
- Web 密码/TOTP、SSH 接入公钥与目标主机 SSH 凭据各有用途。隧道优先公钥，可由策略允许密码，无人值守连接独立执行隧道认证策略。
- 每次业务操作校验用户状态、角色、对象归属和资源权限。管理员可管理其他用户资源，访问私有服务仍执行所有者检查。服务端进程和运维人员属于可信边界。
- 最后有效管理员的停用、删除、过期和降级需保护。CLI 通过权限 `0600` 的 Unix socket 提供本机重置密码/TOTP及救援，经过同一业务层并记录审计。服务停机且 socket 不可用时提供受独占数据库锁保护的离线救援路径。
- 审计记录认证、安全配置、用户/映射/连接管理及远程会话元信息。日志脱敏，限制保留周期，终端内容与目标凭据不进入审计。

## 6. SSH、持久映射与资源生命周期

### 6.1 标准协议边界

现有 `internal/sshd` 可复用 `forwarded-tcpip` 通道创建、HTTP 自定义 DialFunc 和双向桥接。用户拥有多个 ConnSession，每个连接拥有多个 TunnelBinding。Mapping 是持久实体，绑定仅描述本次在线接入。

`tcpip-forward` 只携带 BindAddr 和 BindPort。客户端保存实际目标主机和端口，服务端无法读取 `-R` 中的内网目标。面板中的 22/3389/5900 推荐来自用户声明，类型可更改，连接成功仍由真实协议握手验证。

命名映射的 BindAddr 固定为 `mp-<10 位小写无歧义字符>`，即映射 ID；以 `mp-` 开头但查不到的地址直接拒绝，不会退化为临时隧道。命名映射必须 `BindPort=0`，由服务端决定回复端口：

| 映射类型 | 回复端口（也是 `forwarded-tcpip.ConnectedPort`） | 额外资源 |
|---|---|---|
| HTTP | 80；配置了 `listen.https` 时为 443，URL 随之 http/https | 网关按 `subdomain` 路由 |
| TCP（`tcp_mode=fixed`） | 预约的固定端口 | 公网 listener |
| TCP（`tcp_mode=auto`） | 端口池随机端口 | 公网 listener |
| TCP 且 `tcp_access=ssh` | `tcp_pool.web_only_range` 的逻辑端口 | 不创建公网 listener；只能通过 SSH `direct-tcpip` 映射路由访问 |
| SSH/VNC/RDP 且 `tcp_mode=none` | `tcp_pool.web_only_range` 的逻辑端口 | 不创建 listener，仅供 Web 远程适配 |

临时快捷隧道保留 `BindAddr=http|https`（HTTP 模式，要求 `BindPort=0`）与其他地址（TCP 模式，`BindPort=0` 随机、非 0 需命中用户 `AllowedPorts`）。M9 依靠 BindPort 命中 HTTP 监听端口的歧义分流已删除。`forwarded-tcpip` 的 `ConnectedAddr` 保留客户端原始 BindAddr，`ConnectedPort` 必须与分配回复一致；OpenSSH 10.2 实测通过。

临时快捷隧道仍可申请 HTTP/公网 TCP，在线保存为持久映射时沿用当前子域/端口并原子转移绑定归属（`mapping save`）。命名映射的协议和权限以 DB 为准，所有权与 `enabled` 在绑定时校验。

穿透入口拒绝 `pty-req` 和 `exec`，空 `shell` 仅用于保活及 stderr 回显。`-T` 保留回显，`-N` 纯隧道。Web SSH 通过目标端独立 SSH 连接申请 PTY。

### 6.2 绑定、开关与并发

1. 鉴权验证用户、公钥/密码、有效期和连接配额，原子登记连接。
2. 转发请求验证映射归属、协议和配额，原子预约映射及必要子域/端口。
3. 一个 Mapping 同时最多一个有效 Binding，重复绑定返回明确失败。listener 创建或 SSH reply 失败回滚本次预约和资源。
4. 公网 TCP 显式授权。端口 0 在全局可用池随机，受用户配额约束。非 0 必须命中用户 AllowedPorts，同时避开系统监听和已有预约。
5. enabled 与 online 分开表示。停用拒绝新流量并结束该映射现有 HTTP/WS/远程/TCP 业务会话，保留 SSH 连接与绑定。开启时若绑定在线即恢复，否则等待重连。绑定跟踪其承载的业务连接，停用即关闭；HTTP 网关在停用期间返回 503。
6. HTTP 子域可在绑定在线时在线改名并即时切换网关路由；协议、固定公网端口、`tcp_access` 访问方式与声明目标变化时，服务端关闭旧绑定并返回 `restart_required` 及重建命令提示，不影响同一连接的其他映射。
7. ConnSession.Close 幂等处理到期、kick 和断线，移除其绑定和业务会话，持久映射保留。自动公网端口可释放，固定端口继续预约。删除映射终止绑定并释放其持久预约。
8. 所有解除注册操作按连接/绑定 ID 比较后删除，旧连接延迟清理不得删除新连接绑定。运行资源使用 context 取消、关闭和等待回收，禁止持全局锁等待网络 I/O。
9. TCP 映射的 SSH 访问模式复用反向绑定：发布端仍执行 `-R mp-<id>:0:目标`，服务端回复逻辑端口但不创建公网 listener；访问端执行 `-L 本地端口:mp-<id>:目标端口`。服务端在 `direct-tcpip` 中按 `mp-` 目标解析映射，校验映射所有者、协议、启用状态和在线绑定，再通过该映射的反向通道转发。映射级访问公钥通过 `mapping_keys` 关联映射，指纹全局唯一且不能与账号公钥重复；其 SSH 会话只允许该映射的 `direct-tcpip`，不能请求 session、`-R` 或出站代理。任何账号或映射公钥都无法访问他人映射，管理员不绕过归属。

用户过期/禁用关闭其全部 Web 会话、SSH 连接和远程会话。多条连接并发分配、保存临时映射、改协议、踢出和重连通过事务约束与运行时锁保持一致。名称、分组和备注可直接更新。协议变更须终止旧协议业务会话，重新校验权限和资源分配，保留同一反向绑定须确认其仍能承载新类型。子域或公网端口变更按新配置重建资源，失败显示期望/实际状态。需要改变 SSH 转发请求的地址、端口或客户端内网目标时，面板更新命令并提示客户端取消旧转发后重新建立，或重连整个 SSH 连接。后台无法修改客户端已经运行的 `-R` 目标。单个映射重建避免踢出同连接的其他映射，UI 明确显示影响和结果。

## 7. Web 路由、HTTP 网关与 PWA

### 7.1 路由与资源选择

M11 已实现四级来源：`--web-dev[=URL]`（无值 `http://127.0.0.1:5173`）> `--web-dir=DIR` > 工作目录 `web/` > 内嵌 `internal/web/dist`，缺失正式构建时回退到受版本管理的开发占位壳。开发代理转发全部非后端路径（含 Vite HMR WebSocket），`/api`、`/ws`、`/webhooks`、`/health` 始终由后端处理。Vite 开发服务器固定监听 `127.0.0.1`，避免系统双栈解析导致代理连不上。SPA 回退只接管无扩展名的 GET/HEAD HTML 导航，缺失 JS/CSS 返回 404。

先校验 Host，再区分根域、映射子域和未知域。规范化大小写、可选端口及尾点，严格检查根域后缀与单层子域格式，拒绝非法 Host、保留子域、未知子域。HTTP 映射默认保留原始 Host 和 Origin；映射开启 `rewrite_host` 时，Privacy 在访问控制通过后把上游 Host 改为声明目标 `host:port`，并把非空的请求 Origin 改为目标 HTTP 源（`http://host:port`），Router 通过上下文保留原始映射子域做路由，因此改写不改变映射匹配。该配置即时生效，目标应用生成绝对链接时仍应自行配置对外的公网 URL。未配置为根域/首页别名、非法子域以及未匹配任何映射的域名/子域名使用可热更新响应：默认 404，状态与纯文本正文由 `web.unknown_host_status` / `web.unknown_host_body` 控制，正文为空回退状态标准文本；响应禁止缓存，已停用或离线的映射仍保留各自状态。TLS SNI 与 Host 校验兼顾已登记域名及可信反向代理部署。只从回环/私网反代采信 `X-Forwarded-Proto` 与 `X-Forwarded-For`；`X-Forwarded-For` 取最右侧客户端地址，公网直连伪造的转发头被忽略。HTTP 网关每个绑定使用独立传输，匿名请求使用无 keep-alive 隔离传输，避免跨映射连接池复用和匿名流跟随所有者连接存活。

| 路径/域名 | 处理 |
|---|---|
| 根域 `/`、`/admin`、`/settings` | 用户面板、管理面板、个人中心 |
| 根域 `/ssh/{id}`、`/vnc/{id}`、`/rdp/{id}` | 协议页面，按需加载对应资源 |
| 根域 `/api/*`、`/ws/*`、`/webhooks/*`、`/health` | 服务端保留路由，包含根路径本身及未知子路由的独立错误 |
| 已登记子域 | HTTP 映射访问网关和认证回调 |
| 未知域名/子域 | 明确拒绝或返回 404 |

根域先处理后端路由，再解析静态资源及前端导航。SPA fallback 只接收 GET/HEAD 的合法前端 HTML 导航，限定前端路由范围。不存在的 JS/CSS/图片等资源返回 404，API 方法错误保留 405，不能返回 index.html。

官网首页域名列表由 `web.homepage_hosts`（管理后台可热更）或 `PURETUN_WEB_HOMEPAGE_HOSTS`（逗号分隔，默认 `puretun.cn`）提供；`GET /api/site` 公开返回规范化域名列表，前端在启动及进入根路径时读取后按 `location.hostname` 判断。未登录时根路径渲染内嵌的 `LandingView`，登录后仍显示控制台首页，其他域名未登录访问根路径仍走现有登录入口；后端不区分首页/控制台，介绍页与所有静态资源同样内嵌在当前前端构建中，不依赖外部托管资源。`RootView` 只在根路径按域名与登录状态选择两个视图，App 壳在未登录的官网首页隐藏用户导航。配置的首页域名同时由网关作为根域别名受理（`domain.root` 始终可用），因此多域名部署无需额外副本。

静态来源顺序为 `--web-dev[=URL]` > `--web-dir=DIR` > 进程工作目录 `web/` > embed。dev 无值使用 `http://127.0.0.1:5173`，有值使用指定 URL，代理页面和 HMR WebSocket。业务 `/ws` 始终由后端优先处理。选定来源承载整套前端，缺失文件返回错误，避免按文件混合不同构建。显式指定目录不可读或缺少入口则启动报错，工作目录 `web/` 存在时同样校验，目录不存在才使用 embed。代理不可达显示开发代理错误。`--web-dev` 本身即显式选择开发代理运行方式。生产部署入口关闭该参数，发布检查核验 compose、systemd 与启动示例，镜像及二进制运行无需 Vite。开发 HTTPS、cookie 和 HMR 联调步骤在 M11 验证并写入操作手册。

### 7.2 Web API 与认证约定

M11 锁定以下 Web 接口约定：

- 路径：`/api/auth/*`（csrf、login、totp、logout、reauth）、`/api/setup/*`（status、setup、token 仅本机 socket）、`/api/me/*`（密码、公钥、设备会话、TOTP、恢复码）、`/api/mappings*`（用户映射 CRUD、开关、命令与访问地址，M18 增加 `/api/mappings/{id}/keys` 访问公钥列表/新增/撤销）、公开 `GET /api/site`（首页域名与站点元信息）、根域 `GET /authorize`（私有网关授权跳转）、M14 增加 `GET /api/ws/remote/{id}`（SSH 终端）与 `GET /api/ws/vnc/{id}`（VNC 二进制桥接）、M16 增加 `GET /api/ws/rdp/{id}`（RDCleanPath）与 `GET /api/mappings/{id}/rdp-certificate`（目标证书探测）、`/health`。M13 增加 `/api/admin/*`（概览、用户、映射、连接、设置、证书、备份、审计、频控），仅 `role=admin` 且已完成 TOTP 的会话可用；管理员对象权限仍受归属校验约束。未知 `/api/*` 返回 JSON 404，不走 SPA。
- 错误：非 2xx 统一 `{"error":{"code","message"}}`，`code` 取值包括 `invalid_request`、`unauthorized`、`forbidden`、`reauth_required`、`totp_required`、`invalid_totp`、`invalid_credentials`、`conflict`、`rate_limited`、`not_found`、`internal`、`setup_closed`、`invalid_setup_token`。
- Cookie：按实际请求协议选择名称与属性。TLS 请求（或带 `X-Forwarded-Proto: https` 的反代请求）使用 `__Host-puretun_session`（Secure、HttpOnly、Path=/、无 Domain、SameSite=Lax）；纯 HTTP 使用无前缀 `puretun_session`，避免浏览器丢弃 Secure cookie。CSRF cookie 为同名 `_csrf` 变体且可被前端读取。
- CSRF/Origin：所有 POST/PATCH/DELETE 必须带 `X-CSRF-Token` 且与 CSRF cookie 一致；携带 `Origin` 时必须与请求的 scheme、主机和有效端口完全同源。WebSocket 同样校验完整 Origin。未携带 Origin 的本机 CLI/测试仍受双提交 token 保护。
- 频控：登录、TOTP、再认证、初始化按来源 IP（登录/TOTP 含用户名）滑动窗口计数；登录同时有 IP 总桶；请求在验证前原子占用额度，超限返回 429 与 `Retry-After`。来源 IP 仅从可信反代读取 `X-Forwarded-For` 最右侧地址。
- 初始化：无管理员时启动或 `puretun setup-token` 生成一次性令牌，仅在控制台/本机 socket 输出；创建管理员在同一事务内校验“无管理员”并消费令牌，支持并发安全。
- 敏感操作：改密、公钥增删、TOTP 启停/恢复码重生成、撤销其他设备需 `web.reauth_ttl` 内的再认证；改密只在再认证卡片验证一次当前密码，不再重复输入；登录、TOTP 完成与权限变化会轮换会话标识；管理面重置密码/TOTP 同样要求 fresh reauth。
- 最后管理员：停用、过期、降级或删除最后一个有效管理员返回 `forbidden`；本机 CLI 可用 `user reset-totp` 救援。
- 管理面：`/api/admin/overview` 汇总在线用户/连接/映射、近 7 天 Top 用户、证书与版本；用户/映射/连接管理复用 service 与 Registry；用户编辑支持启用、子域前缀、HTTP/TCP 授权、允许端口、配额、连接时长、绝对有效期与出站代理；收回 HTTP/TCP 授权会停用依赖映射并终止业务流；系统设置读取有效值/期望值/来源与 revision，管理后台支持按来源筛选，写入走统一 service；证书支持列表、同名上传覆盖、删除与热加载，上传证书优先于 `tls.certs` 文件并原子替换，失败保留旧证书；备份写入数据库同目录 `backups/`，支持下载和上传校验后排队，重启时由启动流程在打开数据库前离线替换主库（运行中不替换）；审计与连接历史按保留期清理。
- 审计：登录、TOTP、再认证、用户/公钥/映射/连接/设置/证书/备份/解封等操作写入 `audit_logs`，敏感字段（password/secret/token/credential/totp/recovery/code）脱敏；终端内容与目标凭据不进入审计。
- 出站代理：`egress.enabled` 全局开关与用户 `allow_egress` 双重授权；解析全部候选 IP 后按 deny 列表过滤，拨号固定到已检查 IP，失败重试时重新解析并复查，防止 DNS 重绑定；带 IPv6 zone 的地址直接拒绝；默认 deny 列表覆盖回环、私网、链路本地、ULA 与多播网段，管理员可按实际网络调整。

### 7.3 私有 HTTP 与会话隔离

M12 已落地以下行为：

- 映射创建默认 `anonymous=false`（仅所有者）；HTTP 映射可在编辑器中切换允许匿名，切换为私有立即关闭该绑定已跟踪的匿名 HTTP/WS/SSE 业务连接，新请求重新走授权。
- 私有访问流程：子域无有效网关 cookie 时 302 到根域 `/authorize?mapping=<id>&return=<uri>`；根域会话必须是已登录且完成 TOTP 的映射所有者（管理员不绕过归属）；校验 `return` 为站内相对路径后签发一次性 code（`web.gateway_code_ttl`，默认 60 秒），跳转 `子域/__puretun/callback?code=...`。
- 回调在单事务内消费 code，校验 code 所属映射与当前子域一致后设置 host-only 网关 cookie；cookie 名在 HTTPS 下为 `__Host-puretun_gateway`（Secure/HttpOnly/SameSite=Lax/无 Domain），HTTP 开发为 `puretun_gateway`。网关 token 由 `APP_SECRET_KEY` 派生密钥加密，内含映射、用户、根会话与到期时间；每次请求校验映射启用、用户有效、根会话未撤销，因此禁用/过期/撤权立即生效。
- 根域授权与子域回调跳转均保留请求 Host 的非标准端口，避免开发或非 80/443 部署丢失端口；授权与回调响应禁止缓存并限制 Referrer。
- 代理前剥离保留 cookie（`puretun_*` / `__Host-puretun_*`）与 `X-Puretun-*` 内部头；响应侧过滤用户服务试图设置的保留 cookie，避免覆盖访问凭据。
- 停用映射返回 503 并关闭全部业务连接；启用但无绑定返回 503「映射离线」；失败路径不泄露映射所有者信息。


根域登录 cookie 使用 `__Host-` 前缀、Secure、HttpOnly、Path=/ 且无 Domain。私有映射默认仅所有者可访问，允许匿名时才放行未登录请求。管理员管理权限不绕过归属校验。

跨子域访问时，先进入根域授权，再签发短时一次性 code，绑定用户、映射、目标 host 和经校验的站内返回路径。子域消费 code 后设置本 host 的网关会话 cookie，立即跳转清除 URL 中的 code。禁止重放和开放重定向，认证响应禁止缓存并限制 Referrer。子域网关会话同样受用户禁用、过期、根会话撤销和映射权限变化约束。收回匿名访问时取消既有匿名 HTTP 流、WebSocket/SSE 和其他升级连接，新请求重新走私有授权。

代理前剥离 PureTun 网关 cookie、认证回调参数及内部身份头，保留业务服务自身 cookie 与内容。响应也隔离网关保留 cookie 名称，防止用户服务覆盖访问凭据。沿用 ReverseProxy 对 Upgrade/WebSocket/SSE 的转发，补充映射级取消与会话追踪以实现即时停用。

同一根域下子域属于 same-site。写 API 使用 CSRF token 与严格 Origin 校验，WebSocket 握手检查 Origin、用户及映射状态。CORS 默认只允许明确登记来源。HTTP 映射与根域隔离，不把用户服务挂到根路径。

### 7.4 PWA 与用户交互

manifest 的 start_url/scope 位于根域，`display_override` 使用 `tabbed`（不支持时回退 `standalone`），`tab_strip.home_tab` 锁定根域首页，`new_tab_button` 打开映射页，包含图标、名称和主题色。首页/映射页的 RDP/VNC/SSH 入口使用 `target=_blank`，在 tabbed 窗口的新标签打开；HTTP 入口直接使用映射子域 URL 的 `target=_blank` 链接，不再经过同源 `/open/{id}` 占位页（旧路径重定向到映射页）；动态 manifest 的 `scope_extensions`（签名票据默认 30 天、最多 10 个）让跨源导航留在应用内，每个子域由网关统一回答 `/.well-known/web-app-origin-association`；不支持或超出上限时回退浏览器标签。前端在认证状态未加载前保留服务端注入的带票据 manifest link，Service Worker 不缓存 manifest，映射列表加载后刷新带票据 manifest，避免安装应用长期沿用缺少 scope_extensions 的静态清单。可安装窗口内的面板及远程页面保持根域导航。各平台安装与窗口行为单独验收。

Service Worker 只缓存公共静态外壳与指纹资源，更新时清理旧版本。不缓存认证 API、用户服务 HTML、远程会话、凭据或私有数据。离线展示可理解状态，恢复网络后重新鉴权。

映射页采用紧凑列表、设备/自定义分组、搜索与类型/状态筛选；组内按名称/ID 稳定排序，启停在原位置，移动端使用卡片。HTTP 映射在访问地址行右侧打开服务，SSH/VNC/RDP 打开对应页面，TCP 映射在相同位置进入“访问与密钥”弹窗（自己的 `-L` 命令、映射级公钥管理）。表单包含名称、分组、声明目标/端口、类型、子域、匿名策略、TCP 访问方式、开关和备注，按权限显示可编辑项；HTTP 匿名与 TCP 公网直连使用边框+开关卡片。个人中心分为“账户”“安全”两个标签：账户页展示账户、权限配额与安装应用；安全页集中重新验证、密码、TOTP/恢复码、SSH 公钥与会话设备。管理模块依照 PRD R-38，桌面为两字标签 Tab，手机折叠为当前页下拉，列表在手机端为卡片。

## 8. 浏览器远程访问

M14 已实现 SSH 与 VNC。统一流程：根域会话（全量认证）→ 映射归属与 enabled/online 校验 → `remote.max_sessions` 并发配额 → 严格同源校验 → WebSocket 升级 → 从 Binding 打开既有 SSH 连接的反向通道。管理员不绕过归属；凭据只存在于本次连接内存与 WebSocket 帧中，不写入 URL、数据库、日志或审计。

WebSocket 消息约定（SSH 端点）：文本帧为 JSON 控制消息（`start`、`hostkey`、`ready`、`exit`、`error`、`resize`、`close`），二进制帧为原始终端字节；VNC 端点全部为二进制 RFB 字节。读限制 SSH 1 MiB、VNC 4 MiB；写操作带超时并在慢连接上形成背压，空闲超过 `remote.idle_timeout` 关闭会话。

### 8.1 SSH

ghostty-web 按路由动态加载并初始化内联 WASM，页面为独立全屏、无根域导航。`/ssh` 在终端内依次读取 `login as:` 与不回显的 `password:`，再发送 WS `start`；主机指纹警告和 yes/no 确认同样在终端内完成。Go 侧经 Binding 打开 `forwarded-tcpip`，先用无认证握手仅采集目标主机公钥（不发送凭据），再按 known_hosts 决定：无记录时返回指纹并等待用户确认后重连；记录不匹配时返回 `hostkey_changed` 并阻断，用户输入 yes（`replace_hostkey` + 新指纹）才更新记录并审计；匹配后建立带认证的新通道。支持 PTY（`xterm-256color`）、窗口尺寸变化、UTF-8 与退出状态。目标凭据、终端内容和文件传输不落入持久化。

### 8.2 VNC

`/vnc` 为独立全屏页面，嵌入 noVNC 原生 `vnc.html`（或 `?ui=lite` 的 `vnc_lite.html`）同源页面，通过二进制 WebSocket 直接桥接 Binding 反向通道；PureTun 不绘制额外工具栏。noVNC 自带凭证面板、缩放/全屏/剪贴板与设置，URL 参数 `resize`、`view_only`、`quality`、`compression`、`show_dot`、`reconnect` 透传。RFB 认证在目标端完成；AES 认证依赖 Web Crypto，页面需 HTTPS/localhost 安全上下文。验证覆盖 RFB 版本/安全握手、ServerInit、FramebufferUpdate 与大帧转发。新映射默认 Web-only，公网 TCP 入口需另行授权。

### 8.3 RDP

M16 首版实现独立全屏 `/rdp/<映射ID>`（登录面板与控制条浮动，桌面尺寸按视口计算并使用 fit 缩放）与 `GET /api/ws/rdp/{id}`，复用 §8 的归属、enabled/online、Origin、`remote.max_sessions` 与空闲限制。流程：

1. `GET /api/mappings/{id}/rdp-certificate`：经 Binding 反向通道发送合成 X.224 CR，读取 CC 后与目标完成 TLS 握手，返回叶子证书 SHA256、subject/issuer/到期及 `known/changed`；不发送目标凭据。
2. 用户在页面核对指纹后连接；WS 首次二进制帧为 RDCleanPath v1 DER 请求。
3. 服务端原样转发 `preconnection_blob` 与 `x224_connection_pdu`，按 TPKT 长度读取 CC，以 TLS 客户端终结目标 TLS，取完整证书链。
4. 服务端按 `rdp_known_certs` 校验：首次必须 `trust=<指纹>`；变化必须 `trust=<新指纹>&replace=1`；否则回 RDCleanPath 错误 PDU 并写审计。通过后回 `server_addr`、CC 与证书链。
5. 之后把解密后的 TLS 字节流与 WS 二进制帧双向桥接；IronRDP 在浏览器内执行 CredSSP(NLA) 与 RDP，页面按路由加载 IronRDP（同源、自包含 ESM、wasm 内联）。

服务端终结目标 TLS，因此能接触 CredSSP 派生材料与解密后的 RDP 数据；这是与 Devolutions Gateway 相同的取舍，已写入 §4 的凭据边界。证书信任记录只存公钥信息；目标密码由 IronRDP 在 CredSSP 中发送，不进入数据库、日志或审计。

**首版验收状态**：模拟 X.224+TLS 目标验证协议路径；真实 Windows 目标验证证书探测/确认、NLA 本地账号登录、桌面显示、全屏、错误凭据与停用断开。VNC 使用 noVNC 原生界面在 HTTPS 下验证密码认证和真实 Windows 桌面；SSH TTY 在真实 Debian 12 上验证密码登录并进入 shell。首版页面标注“NLA 本地账号”；域账号、剪贴板和其他 Windows/服务端版本不在首版范围。

| 验收项 | 状态 |
|---|---|
| RDCleanPath v1 / X.224 透传 / 目标 TLS 终结 / 证书链 | 本机模拟目标通过 |
| 证书首次确认、变化阻断、显式替换、审计 | Go 测试 + 浏览器通过（轮换模拟证书触发“已变化”） |
| IronRDP 资源加载与初始化、CredSSP 启动 | 浏览器通过（模拟目标 NLA 不可用，报 InvalidToken） |
| 跨用户/跨源 WS、并发配额、管理员不绕过归属 | Go 测试通过（复用 M14 会话边界） |
| Windows NLA、本地账号、桌面显示、全屏 | 已通过一台真实 Windows 目标 |
| 错误凭据（CredSSP STATUS_LOGON_FAILURE）、停用映射断开会话 | 已通过真实目标 |
| SSH 密码 TTY、真实 Debian 12 shell | 已通过真实目标 |
| VNC 原生界面、密码认证、真实 Windows 桌面 | 已通过真实目标（HTTPS） |
| 域账号、剪贴板、其他 Windows/服务端版本 | 首版不支持/不承诺，后续按需求评估 |
| RDP 已连接 heap | 约 40 MB |

### 8.4 证书上传与热加载

管理后台证书页支持上传 PEM 证书与私钥：私钥用 `APP_SECRET_KEY` 派生密钥 AES-GCM 加密存 SQLite；上传前校验证书/私钥匹配、SAN 包含根域名、未过期。同名证书覆盖；上传证书在 `CertManager` 中优先于 `tls.certs` 配置文件证书，保证根域替换立即生效。`POST /api/admin/certs`、`DELETE /api/admin/certs/{id}`、`POST /api/admin/certs/reload` 均重新组装证书集合并原子替换；任一失败保留旧证书并写审计。

### 8.5 资源交付

Vite 构建后生成 gzip 副本、第三方许可与 `assets-manifest.json`（逻辑路径、原始/压缩长度、SHA-256、版本），Go 内嵌并按 `Accept-Encoding` 发送预压缩表示，区分 `ETag`/`Vary`，缺失表示回退原始文件。SSH/VNC 库按路由懒加载；`assets_base_url` 配置后仅对 ghostty-web 单文件启用同版本镜像：要求镜像清单 SHA-256 与本地构建一致，浏览器校验后再以 blob 导入，任何失败回退内嵌副本。noVNC 模块树保留同源加载。实测见[资源评估](ASSETS.md)。

## 9. 管理、代理与可观测

| 现有 CLI 能力 | Web 归属及补充 |
|---|---|
| `user add/list/revoke` | 用户创建、列表和删除，补齐启停、公钥、TOTP 与配额 |
| `user set-duration/set-expiry/set-password` | 用户连接时长、有效期与密码重置 |
| `user key add/list/remove` | 个人中心公钥管理；M10 已提供 CLI |
| `mapping add/list/show/update/enable/disable/remove/save` | 用户映射列表与编辑、开关、子域/端口预约、在线保存临时隧道；CLI 于 M10 提供，页面于 M12 接入（分组/筛选/命令复制/匿名开关） |
| `user set-quota` | 用户连接/映射/原生 TCP 配额（`user set-subdomain` 已移除，子域归映射管理） |
| `user set-port` | 用户允许端口授权，映射另行选择公网暴露与固定端口 |
| `connection list/show/kick/extend/shrink` | 连接管理，展示连接所属映射和聚合流量 |
| `stats` | 概览，增加时间趋势、Top 用户及资源占用 |
| `cert reload` | 设置中的证书管理，新增列表和到期信息 |
| `version` | 系统信息中的版本与构建时间 |
| `init` 与配置读取 | Web 管理员初始化、设置有效值/来源展示，本机命令生成基础文件 |
| `serve` 与监听/配置参数 | 后台展示运行状态与启动配置，业务设置按 §3 管理，进程启动和启动文件生成由本机 CLI、systemd 或容器执行 |

表中以现有命令核对能力覆盖。目标 CLI 在 M13 按用户、映射、连接的语义整理命令名并更新操作手册，遵循开发阶段的命名替换规则。webhook 的业务事件和载荷尚未定义，本轮交付约束是同端口路由及后端路径隔离。通知发送协议和第三方集成应先补充需求，现有通知凭据条目只定义受保护配置的存储边界。

CLI RPC 与 Web handler 只适配输入/输出，禁止直接改配置对象或数据库绕过 service。认证频控覆盖来源 IP、账号和敏感动作，后台可查看封禁并解除。目标凭据、token、恢复码和初始化令牌从日志/错误/审计中脱敏。

`ssh -D` 默认关闭，需要全局与用户授权。默认拒绝回环、私网、链路本地、ULA 和多播网段；`deny_cidrs` 显式配置可调整。解析域名后检查全部候选 IP，实际拨号固定到已检查 IP，连接重试重新检查，防止 DNS 重绑定绕过 deny_cidrs；带 IPv6 zone 的地址直接拒绝。设置拨号时限和并发/流量配额，计入连接的出站统计。

即时流量在内存原子计数，按周期、按幂等位置汇总到 DB。概览标注刷新周期，异常退出可能丢最后一个汇总窗口，不作为无损计费数据。连接历史、审计、日汇总按保留策略清理，审计查询受管理员权限控制。

## 10. 构建、部署与验证边界

构建阶段安装锁定前端依赖、生成 UI 和第三方远程资源、gzip 后放入 `internal/web/dist`，再编译 Go。`make web-build` 执行 `vue-tsc`、Vite、postbuild（gzip、许可、资源清单、SW 构建号）；`make release` 追加 Linux 静态二进制。普通发行构建具备完整嵌入目录；`internal/web/dist` 被 git 忽略，发布物由构建生成。开发构建可使用 `--web-dev`，发布检查 `make release-check` 验证内嵌资源、gzip、PWA 清单、单 Web 端口与生产文件不含开发代理。

Dockerfile 为 Node 26（pnpm 构建前端）+ Go 1.26（CGO 关闭、trimpath、版本注入）双阶段，运行层为 scratch，复制二进制、CA 与 zoneinfo。`compose.prod.yaml` 使用 bridge 网络，只在本机发布 Web `40080` 与 SSH `42222`，由上游 Caddy 终止 HTTPS；`compose.host.yaml` 使用 host 网络，由 PureTun 监听 80/443/42222 并开放 TCP 端口池。两者均启用 `read_only`、tmpfs `/tmp`、`no-new-privileges`、`init` 与优雅停止；持久卷保存 DB、host key 和管理 socket，密钥经环境注入。systemd 单元以受限服务账号运行，启用 `ProtectSystem=strict`、`ProtectHome`、`PrivateDevices`、地址族/时钟/内核保护与 `ReadWritePaths`，仅保留绑定低端口能力。生产运行时不需要 Vite、Node 或外部前端资源站。

M9–M18 需要覆盖配置来源、真实 OpenSSH、并发回滚、对象越权、TOTP 重放、子域认证、SPA/WS 路由、映射级 SSH 访问、主机指纹变化、资源镜像失败、备份恢复及各平台 PWA 行为。M15 实测 1000 并发隧道（本机回环、每次一条临时 HTTP 转发、100/s 爬坡、保持 15s）：0 失败，建连 p50 3.3 ms / p95 4.4 ms / max 13.4 ms，峰值 1000 会话/1000 绑定、6011 goroutine、heap 约 21 MiB、RSS 约 83.5 MiB、CPU 峰值 26.7%；关闭后会话/绑定归零、goroutine 回到 11。正式 TLS、请求数据面与跨平台 PWA 仍需在部署环境复测。验收矩阵见[编码计划](CODING_PLAN.md)。
