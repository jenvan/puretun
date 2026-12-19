# AGENTS.md

本文件是本仓库唯一的**工作规则**来源，面向所有编码 Agent（Claude Code / Codex / DSH 等）。同一环境存在全局 `~/.agents/AGENTS.md` 时一并遵循（由 `~/.agents/sync-agents.sh` 分发）。仓库内应保留开发所需的项目约定，其他同事或 Agent 可从本文件和第 3 节文档地图开始工作。

## 1. 项目速览

**PureTun（纯洞）**：Go 编写的**零客户端**内网穿透服务端。用户只用系统自带 `ssh`（`-R` 建隧道、`-D` 走出站代理），协议解析、鉴权、资源分配、反向代理全部在服务端完成，不需要任何客户端二进制。

当前实现基线为 M0–M18（M16 RDP 首版范围收敛为启用 NLA 的 Windows 本地账号），包括 SSH 接入（口令 + 具名公钥）、多用户多连接、持久映射与资源预约、HTTP/HTTPS 与 TCP 反代、仅 SSH 本地转发及映射级访问公钥、按用户授权的 `ssh -D` 出站代理、SQLite 业务配置、本机管理 CLI、鉴权频控、证书热加载，以及根域 Web（初始化、登录会话、TOTP、映射页面、私有 HTTP 网关、个人中心、管理后台、备份上传恢复、审计与流量汇总、在线 SSH/VNC、PWA/明暗主题/移动端、正式部署与可配置域名官网首页）。

M16 已验证真实 Windows RDP（NLA 本地账号）、VNC 与 Debian SSH；域账号、RDP 剪贴板与其他版本不在首版范围，需求与架构以第 3 节文档为准。M17 增加用户 HTTP 授权、子域前缀与后台上传证书；M18 增加 TCP 映射 SSH 本地转发、映射级访问公钥与 HTTP 映射可选 Host/Origin 改写。以下速览描述当前实现。

当前默认监听（`serve` 无配置时）：SSH `:42222`、HTTP `:80`、HTTPS `:443`、TCP 池 `[40000, 42222]`、Admin Unix socket `/tmp/puretun.sock`。

当前架构速览（目标架构见 `docs/TAD.md`）：

- **SSH 接入层**（`internal/sshd`）：用户名走 username 位置，口令与具名公钥认证；`tcpip-forward` 按 `BindAddr` 分流命名映射（`mp-<id>`）、临时 HTTP 与临时 TCP；session channel 的 stderr 回显分配结果。
- **资源分配与反代**（`internal/proxy/{http,tcp}`）：80/443 共用 L7 反代 + 服务端 TLS 终止；TCP 走端口池 + `forwarded-tcpip` 桥接。
- **Web 与管理面**（`internal/api` / `internal/web` / `internal/gateway` / `internal/admin` / `internal/remote`）：根域同一监听分发页面、API、管理后台、SSH/VNC WebSocket 与预留 WS；映射子域经私有/匿名网关再反代；管理后台支持备份上传排队、重启离线恢复、移动端卡片和 20 条审计分页。Web 与 Unix socket CLI 共用 service，业务数据在 SQLite。

## 2. 协作规则（项目强制）

- **语言**：对话、注释、文档（README / 设计文档 / commit message）一律**中文**，代码标识符用英文。
- **先读后改**：改代码前先读 `docs/PRD.md` / `docs/TAD.md` / `docs/CHANGELOG.md` 的相关部分，不凭印象改。
- **不确定先问**：需求含糊先问；已有行为不确定先查代码（仓库根存在 `.codegraph/` 时优先用 CodeGraph 定位）。
- **方案先行**：用户就方案/设计征询意见时，先给分析与推荐，确认后再写代码。
- **同步改名**：函数/类型/文件/目录/子命令随语义变化同步改名；未上线阶段直接删旧命名，不写兼容分支。
- **信息回流**：架构决策、依赖选型、端口与账号约束等长期约定，必须回写到 `docs/TAD.md` 或本文件对应章节，不能只存在于一次性对话。

## 3. 文档地图（单一事实源）

| 内容 | 文件 | 职责 |
|---|---|---|
| 工作规则 | `AGENTS.md` | 本文件：协作规则、开发命令、仓库结构、实现约束 |
| 需求 | [`docs/PRD.md`](docs/PRD.md) | 产品定位与编号化需求（R-01 起） |
| 架构 | [`docs/TAD.md`](docs/TAD.md) | 架构总览、模块划分、数据结构、关键流程、配置示例 |
| 资源评估 | [`docs/ASSETS.md`](docs/ASSETS.md) | 远程前端资源体积、测量口径、内嵌与镜像交付约束 |
| 编码计划 | [`docs/CODING_PLAN.md`](docs/CODING_PLAN.md) | 里程碑历史与测试策略 |
| 操作手册 | [`docs/OPERATIONS.md`](docs/OPERATIONS.md) | CLI 子命令与参数、客户端 OpenSSH 用法 |
| 变更历史 | [`docs/CHANGELOG.md`](docs/CHANGELOG.md) | 所有代码相关变更的动机与影响面 |
| 使用说明 | [`README.md`](README.md) | 面向使用者的特性、快速上手、配置样例 |
| 安全审计 | [`docs/SECURITY.md`](docs/SECURITY.md) | 安全审计发现、本轮修复与残余风险 |

- 各文档各司其职：跨文档只做链接与一句话摘要，**不复制正文**。
- 行为或选型变化必须同步更新对应文档章节，禁止只改一边造成分裂。
- 开发交接按 [CODING_PLAN §4](docs/CODING_PLAN.md#4-开发交接与任务指派) 执行，使用其中的需求覆盖表、阶段依赖和待验证事项。README、OPERATIONS 及本文件标明的当前基线随阶段完成更新。

## 4. 文档更新决策

| 变更类型 | PRD | TAD | CHANGELOG | AGENTS.md |
|---|---|---|---|---|
| 用户可见功能变化 | 必须 | 影响接口/数据则更新 | 必须 | 通常不需要 |
| 技术架构变化 | 影响需求则更新 | 必须 | 必须 | 命令/结构/约束变化则更新 |
| Bug 修复 | 通常不需要 | 暴露架构问题则更新 | 用户可见则更新 | 通常不需要 |
| 内部重构 | 不需要 | 结构变化则更新 | 通常不需要 | 通常不需要 |
| 开发命令/目录/规范变化 | 不需要 | 通常不需要 | 不需要 | 必须 |
| 纯文档/配置微调 | 视内容 | 视内容 | 可豁免 | 视内容 |

## 5. 变更日志要求

任何涉及代码改动的需求变更或 bug 修复，都必须在 [`docs/CHANGELOG.md`](docs/CHANGELOG.md) **顶部**（倒序）新增一条：

```
## [YYYY-MM-DD] 简述

条目包含 Added / Changed / Fixed / Removed 中适用的类型及关联需求编号。

### 动机
### 变更清单
### 影响面
```

## 6. 当前开发命令

> 模块路径 `github.com/jenvan/puretun`。新增构建 / 测试入口时同步更新本节。

```bash
go mod tidy                  # 同步依赖
go build ./...               # 全量编译
go vet ./...                 # 静态检查
go test -race ./...          # 全量测试（并发相关必须带 -race）
go test -run TestName ./internal/xxx   # 单个测试

make build                   # 编译本机二进制到 bin/puretun
make build-linux             # 交叉编译 Linux x86_64 静态二进制（strip）
make test                    # go test -race ./...
make run                     # 使用工作目录及环境配置启动，须已有部署密钥

make web-install             # 安装前端锁定依赖（pnpm）
make web-build               # vue-tsc + vite + postbuild（gzip/许可/清单/SW），写入 internal/web/dist
make web-dev                 # Vite 开发服务器（127.0.0.1:5173）
make release                 # web-build + Linux 静态二进制
make release-check           # 发布包检查：内嵌资源/gzip/PWA/单端口/无开发代理

./bin/puretun init [path]    # 生成默认配置（已存在则备份）
./bin/puretun generate-key   # 生成一次性配置所需的随机部署密钥
./bin/puretun setup-token    # 未初始化时签发一次性管理员令牌
./bin/puretun serve          # 默认工作目录 config.yaml，可省略；空库拒绝登录
./bin/puretun serve --web-dev  # 代理本地 Vite，页面与 API 同源联调
PURETUN_LOG_LEVEL=debug ./bin/puretun serve -c config.yaml
```

`serve -c` 指定 YAML 来源，不改变配置优先级；`--web-dev[=URL]` 与 `--web-dir=DIR` 选择前端来源。`settings`、`db`、用户、映射、连接、审计、历史、频控、证书及统计命令见[操作手册](docs/OPERATIONS.md)。

## 7. 当前仓库结构

```
cmd/puretun/
├── main.go                    # 入口
├── config.default.yaml        # 唯一配置模板，构建时嵌入
└── cmd/                       # cobra 子命令
    ├── root.go                # 根命令、admin socket 解析、RPC client
    ├── serve.go               # 服务装配（config → sshd / http / tcp / admin）
    ├── init.go                # puretun init 生成默认配置
    ├── logger.go              # slog 日志构造
    ├── user.go                # user add / list / revoke / set-* / key * / reset-totp
    ├── setup.go               # setup-token 一次性管理员令牌
    ├── mapping.go             # mapping add / list / show / update / enable / disable / remove / save
    ├── connection.go          # connection list / show / kick / extend / shrink
    ├── adminops.go            # audit / history / ratelimit 子命令
    ├── storage.go             # settings / db / generate-key
    ├── tls.go                 # 创建 TLS 监听
    └── stats.go               # stats / cert reload

frontend/                      # Vue 3 + TypeScript + Vite + Tailwind 源码与锁文件
├── public/{manifest.webmanifest,sw.js,offline.html,icons}  # PWA 公共壳
├── src/components/BrandLogo.vue # 闪电 Logo（页面顶部/登录/初始化/PWA 图标）
├── src/components/AuthLayout.vue # 登录/初始化品牌布局
├── src/lib/theme.ts           # 明暗主题（localStorage + 系统默认）
├── src/lib/marketing.ts       # 官网首页域名判断与 /api/site 配置加载
├── src/views/RootView.vue     # 根路径按域名与登录状态选择首页
├── src/views/LandingView.vue  # 配置域名未登录官网首页
├── src/views/RdpView.vue      # IronRDP 页面，证书探测/确认与凭据
├── src/views/AdminView.vue    # 独立管理面板（用户/证书/连接）
├── src/views/SshView.vue      # ghostty-web 终端，按路由懒加载
├── src/views/VncView.vue      # noVNC 远程桌面，同源模块树
└── scripts/postbuild.mjs      # gzip、第三方许可、assets-manifest、SW 构建号

internal/
├── api/                       # Web API：初始化、登录、TOTP、个人中心、CSRF/Origin
├── gateway/                   # 根域 / 映射子域分流、私有/匿名 HTTP 网关
├── web/                       # 四级静态来源、开发代理、SPA 回退、内嵌资源
├── config/                    # 配置来源与数据库覆盖白名单
├── database/                  # SQLite、迁移、锁与备份恢复
├── repository/                # SQL 读写
├── model/                     # 持久实体（user / mapping / mapping_key / ssh_key / web_session / audit / history / known_host / tls_cert）
├── service/                   # 用户与业务配置规则
├── auth/                      # Argon2id、凭据加密
├── session/                   # ConnSession / TunnelBinding / Registry
├── sshd/                      # SSH 接入：鉴权、tcpip-forward 分流、forwarded-tcpip 桥接、direct-tcpip 出站
├── proxy/http/                # Router（按 Host 路由）+ ReverseProxy + CertManager（SNI 热加载）
├── proxy/tcp/                 # Pool（端口池）+ Forward（双向 io.Copy + half-close）
├── remote/                    # Web SSH / VNC 桥接 / RDCleanPath RDP
├── admin/                     # Unix socket Server + Client + Handler
└── util/                      # subdomain（去歧义子域）+ ratelimit（滑动窗口频控）+ duration

.env.example                   # 环境配置键说明
deploy/puretun.service         # systemd unit
Dockerfile / compose.yaml      # 容器构建与部署
compose.prod.yaml              # bridge + 上游 Caddy 终止 HTTPS 的生产部署
compose.host.yaml              # host 网络、自带 HTTPS/证书与完整 TCP 端口池的生产部署
docs/                          # PRD / TAD / CODING_PLAN / OPERATIONS / CHANGELOG
scripts/release-check.sh       # 发布包检查（内嵌资源、gzip、PWA、单端口）
tools/loadtest/                # 1000 并发隧道压测与资源采样
Makefile                       # build / build-linux / test / vet / run / release / release-check
```

## 8. 实现约束（改动前必读）

目标规则在对应里程碑实施时生效，交付顺序见 [CODING_PLAN](docs/CODING_PLAN.md)。现有行为及调用约束按代码核对，涉及替换的设计见 [TAD](docs/TAD.md)。

- **标准 OpenSSH**。隧道协商通过 username、`tcpip-forward` 和 `forwarded-tcpip` 表达，命名映射语法先经真实客户端验证。服务端只能获得 BindAddr/BindPort，类型推荐依据用户声明的目标。
- **入口与目标终端**。穿透入口拒绝 `pty-req` / `exec`，空 `shell` 仅保活及 stderr 回显。Web SSH 在反向通道中连接目标并独立申请 PTY。
- **HTTP 网关**。按规范化 Host 路由，每个绑定独立 `http.Transport`/ReverseProxy（禁止跨映射连接池复用），匿名请求使用无 keep-alive 隔离传输；保留 cookie 在普通响应与 101 升级响应都过滤；使用 `httputil.ReverseProxy` 处理 WebSocket / SSE / Upgrade。HTTP 映射默认保留原始 Host；可按映射开启 `rewrite_host`，在访问控制通过后把上游 Host 改为声明目标 `host:port`、非空 Origin 改为目标 HTTP 源，Router 通过上下文保留原始子域标签，不改变映射匹配。HTTP 映射默认私有：子域跳转根域 `/authorize` 签发一次性 code，回调设置 host-only 网关 cookie（`__Host-puretun_gateway`/`puretun_gateway`），每次请求校验映射启用、用户有效与根会话未撤销；匿名开关切回私有时关闭已跟踪的匿名 HTTP/WS/SSE 流。代理前后双向剥离保留 cookie 与 `X-Puretun-*` 内部头，跳转保留非标准端口。
- **持久与运行时模型**。用户可有多个连接，连接可有多个绑定，持久 Mapping 独立于运行时 Binding；一个映射同时最多一个有效绑定。连接关闭和资源释放幂等，解除注册需核对实例 ID，避免旧清理影响新绑定。
- **资源授权**。映射、公网 TCP、端口和出站代理按用户权限、配额及全局策略校验，原子预约和失败回滚。连接配额在注册时校验，映射配额在创建事务内校验，固定子域/端口由数据库唯一约束预约。映射停用终止业务流并保留绑定，恢复语义见 TAD §6。SSH/VNC/RDP 只允许 Web 入口，公网端口必须使用 TCP 类型映射；出站代理需 `egress.enabled` 与用户 `allow_egress` 双重授权，解析后固定 IP 拨号并在重试时复查 deny 列表。
- **RDP 首版**。`/api/ws/rdp/{id}` + `/api/mappings/{id}/rdp-certificate`：RDCleanPath v1 DER、X.224 透传、服务端终结目标 TLS、证书链回传；`rdp_known_certs` 首次确认/变化显式替换；服务端能接触 CredSSP 材料，凭据不落库。真实 Windows NLA 本地账号/桌面/错误凭据/停用断开已验证；首版支持启用 NLA 的 Windows 本地账号，域账号、剪贴板与其他版本不在首版范围。
- **浏览器远程访问**。`/api/ws/remote/{id}` 与 `/api/ws/vnc/{id}` 仅映射所有者且会话全量认证可用，校验同源、协议、enabled/online 与 `remote.max_sessions`；从 Binding 打开既有 SSH 连接的反向通道。SSH 页面全屏，用户名/密码在 TTY 内输入，控制帧为 text JSON、终端字节为 binary；先用无认证握手采集目标主机键，首次确认/变化 yes/no 也在终端内完成，确认后按用户/映射保存。目标凭据只存在于本次会话内存/帧，不落库不写日志。VNC 页面全屏嵌入 noVNC 原生 `vnc.html`/`vnc_lite.html`（同源模块树），RFB 与认证在目标端完成，支持 URL 参数调节；VNC AES 认证需 HTTPS/localhost。RDP 全屏、登录与控制条浮动，桌面尺寸按视口计算。
- **管理面与审计**。`/api/admin/*` 仅 `role=admin` 且完成 TOTP 的会话可用，管理员对象权限仍受归属校验；用户编辑支持 `allow_http`、`subdomain_prefix`、配额/端口/有效期，HTTP 子域须匹配前缀；证书支持上传/同名覆盖/删除与原子热加载（上传优先于 `tls.certs`，私钥加密存 DB，失败保留旧证书）；数据库备份支持生成、下载和上传校验后排队，重启时离线恢复，不在运行中替换主库；审计与连接历史按 `retention.*` 清理，流量按 `traffic.flush_interval` 汇总到 `traffic_daily`。
- **映射协议边界**。命名映射的 `BindAddr` 为 `mp-<映射ID>` 且必须 `BindPort=0`，由服务端回复端口；HTTP 回复 80/443，TCP 类型按 `tcp_access` 决定：`direct` 回复预约/池端口并创建公网 listener，`ssh` 只回复 `tcp_pool.web_only_range` 逻辑端口、不创建公网 listener；SSH/VNC/RDP 仅 Web 入口、回复逻辑端口且不建公网监听。客户端命令由映射 ID 生成，协议、固定端口、访问方式变更需重跑命令。`direct-tcpip` 目标为 `mp-<id>` 时按映射路由，只允许所有者或该映射的映射级公钥；映射公钥仅能做该映射的 `-L`，不能 shell/exec/`-R`/出站代理，任何身份不能访问他人映射，管理员不绕过归属。
- **配置与数据**。基础设施配置来自环境与文件，业务实体及后台覆盖存 SQLite。严格执行 TAD §3 的优先级、unset 语义、加密与生效状态，后台写入经统一 service。
- **并发与生命周期**。context 统一取消，禁止持注册表全局锁执行网络 I/O。DB 约束与运行时锁协作，期望状态和实际生效状态可核对、可恢复。
- **身份与安全**。目标使用 Argon2id、可撤销会话、TOTP、公钥和对象归属授权。Unix socket 权限 `0600`，CLI 与 Web 共用业务规则，敏感数据脱敏。
- **反向代理信任**。只从回环/私网反代采信 `X-Forwarded-Proto`（取最后值）与 `X-Forwarded-For`（取最右侧客户端地址）；公网直连伪造的转发头被忽略；网关/API cookie 与 OAuth 回调按每个请求的实际协议生成。会话/CSRF cookie 按实际请求协议选择：TLS 或 `X-Forwarded-Proto=https` 用 `__Host-` 前缀且 Secure/HttpOnly/SameSite=Lax，纯 HTTP 用无前缀名（避免 Secure cookie 被浏览器丢弃）；所有写请求要求 CSRF 双提交 token 与同源 Origin；登录、TOTP、再认证、初始化按 IP（登录含用户名）频控；敏感操作需 `web.reauth_ttl` 内再认证；启用 TOTP 时当前 Web 会话立即延长到 `web.totp_session_ttl`，并撤销其他旧会话；管理员改密/重置 TOTP/停用会撤销目标全部 Web 会话；TOTP 启用码会消费当前时间步；最后有效管理员按启用且未过期计数，不可停用/过期/降级/删除，本机 CLI 提供 `setup-token` 与 `reset-totp` 救援。
- **前端来源**。`--web-dev[=URL]` > `--web-dir` > 工作目录 `web/` > 内嵌 `internal/web/dist`；选定一个完整来源，后端路径 `/api`、`/ws`、`/webhooks`、`/health` 不进入 SPA 回退，缺失静态文件返回 404。
- **Web 交付**。生产同一 Web 监听承载页面、API、WS 和 webhook，资源选择与 SPA 路由边界遵循 TAD §7。远程页面按路由懒加载；构建生成 `.gz`、许可与摘要清单，服务端按协商发送并区分 ETag。资源实测、预压缩内嵌与可选镜像规则见 [ASSETS](docs/ASSETS.md)。
- **PWA 与缓存边界**。manifest 启用 tabbed 模式：home tab 固定根域首页，new tab button 打开映射页；服务入口使用 `target=_blank`；HTTP 映射直接打开子域 URL，不经过同源 `/open` 占位页（旧路径重定向到映射页）；动态 manifest 带签名票据，通过 `scope_extensions` 纳入最多 10 个 HTTP 子域，子域统一响应 web-app-origin-association；RDP/VNC/SSH 与受支持的 HTTP 子域在新标签打开，超出上限回退浏览器。Service Worker 不缓存 manifest，前端在认证状态未知时保留服务端注入的带票据 manifest link，映射列表加载后刷新 manifest。Service Worker 只缓存公共壳、图标和带指纹静态资源；`/api/`、`/ws/`、`/webhooks/`、`/authorize`、`/__puretun/`、非 GET 与远程会话数据不进入缓存。导航网络优先、离线回退壳/离线页；缓存版本由构建内容派生，升级清理旧缓存。安装作用域为根域，映射子域独立 origin，不纳入 PWA。
- **正式构建与部署**。`make release` 生成 Linux 静态二进制；Docker 为 Node/Go 双阶段、scratch 运行层，`compose.prod.yaml` 使用 bridge 网络并只在本机发布 Web 40080 + SSH 42222，由上游 Caddy 终止 HTTPS；`compose.host.yaml` 使用 host 网络，由 PureTun 监听 80/443 并开放 TCP 端口池；两者均只读根文件系统。systemd 启用严格保护与最小能力。`make release-check` 必须通过，生产不依赖 Vite/Node。

## 9. 技术栈与依赖

- 当前 Go 1.26.12（见 `go.mod`，含安全补丁），产物为单二进制。`golang.org/x/crypto` 固定为 v0.62.0。
- `github.com/coder/websocket`：浏览器远程会话 WebSocket；`golang.org/x/crypto/ssh`：SSH 服务端与目标客户端；`net/http`（`httputil.ReverseProxy`）、`net`、`context`：反代与连接管理；`log/slog`：日志；`gopkg.in/yaml.v3`：配置；`github.com/spf13/cobra`：CLI；`github.com/google/uuid`：ID 生成。
- 前端 PWA 无额外运行时依赖（原生 manifest/Service Worker/Fullscreen API）；`modernc.org/sqlite`：纯 Go SQLite；`github.com/gofrs/flock`：进程锁。前端：Vue 3、TypeScript、Vite、Tailwind CSS、shadcn-vue 组件约定（`reka-ui`、`class-variance-authority`、`tailwind-merge`、`lucide-vue-next`）、`qrcode-generator` 1.4.4（TOTP 二维码）。远程资源：ghostty-web 0.4.0（内联 WASM）、@novnc/novnc 1.7.0（同源模块树）、@devolutions/iron-remote-desktop 0.11.0 + -rdp 0.7.0（同源 ESM，WASM 内联）；见 ASSETS。
- 新增依赖或替换选型必须同步核对本节与 `docs/TAD.md`。

## 10. 提交前检查

- [ ] `go build ./...`、`go vet ./...`、`go test -race ./...` 通过
- [ ] 需求变了 → `docs/PRD.md`；架构 / 流程变了 → `docs/TAD.md`；代码改动 → `docs/CHANGELOG.md`
- [ ] 命令、目录结构、实现约束变了 → 本文件
- [ ] 文档之间没有矛盾，验收标准可测试
- [ ] 未上线阶段不留兼容分支、旧命名或双写路径
