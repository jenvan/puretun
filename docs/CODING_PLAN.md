# PureTun 编码计划

**当前实现基线：M0–M18 已交付（M16 RDP 首版范围收敛）。** 需求见 [PRD](PRD.md)，实现决策见 [TAD](TAD.md)，远程前端体积及交付约束见[资源评估](ASSETS.md)。每阶段完成后更新实际状态、操作说明和变更历史，记录验证命令及结果。

## 1. 已完成基线

以下为 M0–M8 的功能归档。本次文档整理未重新执行这些阶段的测试，历史变更见 [CHANGELOG](CHANGELOG.md)。

| 阶段 | 已有能力 |
|---|---|
| M0 | Go 项目骨架、构建与测试入口 |
| M1 | YAML 配置、内存注册表、随机子域与鉴权频控 |
| M2 | 标准 SSH 接入、账号密码鉴权、session 请求策略 |
| M3 | TCP 端口池与反向通道桥接 |
| M4 | Host 路由与 HTTP 反向代理 |
| M5 | 服务端 TLS 终止、多证书及热加载 |
| M6 | 连接到期、踢出、续期、缩短与资源回收 |
| M7 | 本机 Unix socket 管理 CLI、可选 HTTP 管理 API |
| M8 | 日志、统计、操作说明与部署文件 |

YAML 业务写入、旧密码散列和配置覆盖方式已由 M9 替换；一账号一连接已由 M10 替换为按用户配额的多连接。当前命令以[操作手册](OPERATIONS.md)为准。

## 2. 开发里程碑

按 M9 → M10 → M11 → M12 → M13 → M14 → M15 → M16 → M17 → M18 推进。阶段内可按已冻结接口拆分任务，依赖未完成时先提供接口约定和可运行的最小闭环。每阶段交付均应可构建、可验证。

### M9 配置、SQLite 与业务层

状态：已完成。交付配置加载、SQLite 迁移、业务配置和用户 service、Unix socket 管理、在线备份、离线修复与轮换。用户已通过 SQLite 和 Argon2id 鉴权，M10 在此基础上增加公钥认证与映射模型。当前只有默认时长和默认账号有效期可热生效，其余配置按 TAD §3 管理期望和应用状态。

- 引入纯 Go SQLite、版本迁移、repository 和 service，确定表结构、约束与配置类型。
- 实现配置分层、来源展示、可选值语义、后台覆盖删除、加密凭据及密钥版本。
- 整理唯一默认模板、`.env.example`、根配置忽略规则，删除重复配置与覆盖 flag。锁定工作目录与显式配置缺失行为。
- 实现设置 revision、期望/应用状态、运行时失败恢复，以及一致性备份与离线恢复基础。
- 验收覆盖每层优先级、环境变量已设置为空、false/0/unset、配置错误、并发更新冲突、迁移失败停写、备份恢复和密钥错误。重启后有效配置与期望状态一致。
- 验证：Go 1.26.11 下全量编译、`go vet ./...` 和 `go test -race ./...` 通过；本机集成覆盖空库拒绝登录、账号创建后登录、在线备份和重启生效；用 `CGO_ENABLED=0` 交叉编译 Linux amd64/386、Windows amd64 通过（这是 M9 历史验证；当前 Release 矩阵已移除 386，见 OPERATIONS §6.1）。

### M10 多用户、多连接与持久映射

状态：已完成。交付多用户多连接（按用户配额）、具名 SSH 公钥认证、持久映射（子域/公网 TCP 预约）、映射开关与在线保存临时隧道；命名 BindAddr 与 Web-only 逻辑端口已用真实 OpenSSH 10.2 验证并回写 TAD §6。

- 建立用户、多具名公钥、多连接、多绑定及持久映射模型，替换旧账号独占和注册表索引。
- 在 M9 的 Argon2id、用户启用/有效期检查及本机用户管理基础上加入公钥认证，沿用统一 service。M11 补齐 Web 初始化与登录。
- 用真实 OpenSSH 验证命名 BindAddr、动态端口回复、ConnectedAddr/Port、取消转发及 Web-only 逻辑端口，确定并记录可复制命令。
- 实现临时映射保存、固定子域/端口预约、原子配额、映射开关和幂等清理。
- 验收覆盖同用户多连接、同连接多映射、重复绑定、并发配额、listener/reply 失败回滚、旧连接延迟清理、断线重连、禁用/过期、固定资源保留与删除释放、类型变更和目标修改后的客户端重建提示。并发用例开启 `-race`。
- 命名原型必须通过后再让后续页面生成正式命令。

验证（2026-12-12，Go 1.26.0 / OpenSSH 10.2p1，全部在本机执行）：

- `go build ./...`、`go vet ./...`、`go test -race ./...` 通过；新增 session/service/sshd/admin 用例覆盖多连接配额、映射唯一绑定、逻辑端口、停用关闭业务连接、旧连接延迟清理、子域在线切换与临时隧道接管。
- 真实 OpenSSH 原型：`-R mp-<id>:0:...` 命名绑定成功并回复 `Allocated port`；HTTP 网关经 `forwarded-tcpip` 返回目标内容（验证 ConnectedAddr/Port）；同一用户 4 条并发连接、单连接 2 个映射并存。
- 重复绑定返回 `mapping already has an online binding`；固定与随机公网 TCP 均可回环；Web-only 映射回复 61009 逻辑端口且不建公网监听。
- 停用映射后网关返回 503，开启后恢复；在线改子域后新域名生效、旧域名 404。
- 断开客户端后映射离线，重连恢复；删除映射关闭绑定但保留 SSH 连接；`mapping save` 把临时隧道转为持久映射；协议变更返回 `restart_required` 并关闭旧绑定。
- 剩余：映射/公钥的 Web 界面、按用户 egress 授权、设备分组与命令生成在 M12/M13；TOTP 目标凭据在 M14。

已知边界：`cancel-tcpip-forward` 走单元测试路径，真实 OpenSSH 仅在连接结束时隐式取消；映射协议变更后客户端需重新执行命令，服务端不主动踢出同连接的其他映射。

### M11 Web 骨架、身份与个人中心

状态：已完成。交付 Vue 3 + TypeScript + Vite + Tailwind 前端与四级静态来源、管理员一次性初始化、Argon2id 登录与可撤销会话、TOTP/恢复码、再认证与频控、个人中心（密码/公钥/设备/TOTP）及最后管理员保护；API/Cookie/CSRF/错误码约定已回写 TAD §7.2。

- 引入 Vue 3、TypeScript、Vite、Tailwind 和组件体系，建立统一 Web 路由、嵌入资源及开发代理。
- 完成管理员初始化、Argon2id 登录、可撤销会话、TOTP/恢复码、再认证和频控。
- 完成密码、公钥、TOTP、会话设备管理及本机救援，保护最后有效管理员。
- 验收覆盖初始化并发与过期 token、用户名枚举、TOTP/恢复码并发重放、会话轮换与撤销、越权、CSRF、Origin、敏感信息脱敏。
- 检查四级静态来源、无值/有值 `--web-dev`、HMR 与业务 WS 并存、后端路径独立错误、缺失资源 404、整套静态来源选择和前端路由刷新，验证开发登录/HTTPS 联调及生产部署入口关闭代理。

验证（2026-12-12，Go 1.26.0 / Node 26.0 / pnpm 10.32 / OpenSSH 无关）：

- `go build ./...`、`go vet ./...`、`go test -race ./...` 通过；新增 API 用例覆盖初始化并发与过期令牌、登录用户名枚举、登录频控、CSRF/Origin、TOTP 重放、恢复码一次性、会话轮换与撤销、再认证窗口、禁用用户会话失效、最后管理员保护与 TOTP 救援。
- `frontend` 下 `vue-tsc --noEmit && vite build` 通过，产物写入 `internal/web/dist` 并嵌入二进制；`go test` 覆盖 dev/dir/workdir/embed/占位壳、SPA 回退、缺失资源 404 与 Host 分流。
- 浏览器实测（agent-browser）：`/` 未初始化时跳 `/setup`；一次性令牌创建管理员后自动登录；个人中心登记公钥、5 分钟后触发再认证并按提示重新验证后成功；绑定 TOTP 展示 10 个恢复码；退出后用户名口令 + TOTP 完成登录；直接刷新 `/settings` 不 403。
- 开发代理：Vite 固定 `127.0.0.1:5173`；`serve --web-dev` 下页面由 Vite 提供、`@vite/client` HMR 连接建立（console `[vite] connected`），`/api` 仍由 Go 处理。
- 剩余：映射页面与私有 HTTP 授权（M12）、管理模块/审计/证书列表（M13）、Web SSH/VNC（M14）、PWA 与正式构建（M15）、RDP（M16）；生产 TLS/cookie 的 HTTPS 联调需在具备证书的环境复测。

### M12 用户映射与私有 HTTP 网关

状态：已完成。交付映射页面（分组/筛选/编辑/开关/流量/状态/命令复制/类型推荐）、HTTP 默认私有与匿名开关、根域一次性授权码、子域 host-only 网关会话、停用与切回私有即时终止既有匿名 HTTP/WS/SSE 流；网关行为与端口保留策略回写 TAD §7.3。

- 完成紧凑映射列表、分组、筛选、编辑、开关、流量、状态与命令复制。
- 完成 HTTP 默认私有/允许匿名切换、根域授权、子域一次 code 和 host-only 网关会话。
- 验收覆盖对象归属、类型/端口推荐、非标准端口、enabled/online 组合、私有/匿名切换即时生效、既有匿名 HTTP/WS/SSE 流终止、子域与回调参数校验。
- 验证 code 重放、开放重定向、伪造 Host/Origin、cookie/内部头隔离、跨用户访问、WebSocket/SSE、停用时已有业务连接关闭及重新开启恢复。

验证（2026-12-12，Go 1.26.0 / Node 26 / OpenSSH 10.2 / agent-browser）：

- `go build ./...`、`go vet ./...`、`go test -race ./...` 通过；新增用例覆盖授权码一次性与过期、跨用户授权拒绝、站内回跳校验、根会话撤销后网关会话失效、匿名/私有切换、停用/离线 503、保留 cookie 与内部头剥离、映射 API 所有权与命令生成、匿名连接跟踪。
- 前端 `vue-tsc --noEmit && vite build` 通过；映射页按组展示、搜索/协议/状态筛选、复制命令、创建时按目标端口 22 推荐 SSH、编辑匿名开关均实测。
- 真实链路：私有 HTTP 映射在无网关 cookie 时跳转 `http://test.localhost:28101/authorize?...`，所有者登录后回调设置 host-only cookie 并返回目标内容 `hello-m12`；管理员不能绕过归属（单元/API 用例）。
- 匿名切换：开关开启后无 cookie 直接 200；切回私有后，已建立的匿名 SSE 流在 0.02s 内被服务端关闭，新请求重新跳转授权；所有者既有网关会话仍可访问。
- 修复联调发现的问题：授权与回调跳转此前丢失非 80/443 端口，现按请求 Host 保留端口；Vite 已固定 IPv4 监听。
- 剩余：管理后台/审计/证书列表（M13）、Web SSH/VNC（M14）、PWA 与正式构建（M15）、RDP（M16）；WebSocket 升级链路由 Go 单测与反代语义覆盖，浏览器端实时 WS 将在 M14 远程会话中复测。

### M13 管理面、CLI 整合与审计

状态：已完成。交付管理后台（概览/用户/映射/连接/系统设置/安全审计）、CLI 按用户/映射/连接语义重命名、审计与连接历史、按日流量汇总与保留策略、证书列表/热加载、备份入口、频控封禁查看与解除、每用户出站代理授权与解析后固定 IP 拨号；约定回写 TAD §7.2 与 §9。

- 完成概览、用户、映射、连接、系统设置和安全审计模块，逐项覆盖现有 CLI 能力。
- CLI、Web 和 SSH 接入共用 service，完成频控解除、证书登记/热加载、版本与构建时间、有效配置和来源展示。按 TAD §9 将固定子域操作归入映射管理，并同步 CLI 命名。
- 完成周期流量汇总、连接历史、保留策略、备份入口与救援操作说明。
- 验收逐项对照 TAD 的 CLI/Web 能力表，覆盖管理权限、最后管理员保护、并发修改冲突、设置生效失败及恢复、证书错误、备份恢复和日志脱敏。
- 验证出站代理全局/用户双授权、解析后 IP 校验、固定拨号及重试检查。

验证（2026-12-12，Go 1.26.0 / Node 26 / OpenSSH 10.2 / agent-browser）：

- `go build ./...`、`go vet ./...`、`go test -race ./...` 通过；新增用例覆盖审计脱敏、流量增量与幂等汇总、保留期清理、每用户 egress 授权、固定 IP 与 deny 过滤、重试重新解析、连接关闭钩子、管理 API 鉴权/设置冲突/备份/证书/频控/连接与历史、管理员对象权限。
- 前端 `vue-tsc --noEmit && vite build` 通过；浏览器实测 `/admin` 概览（版本 dev、在线统计）、创建用户、系统设置有效值/来源、生成备份、安全审计列表。
- CLI 实测：`user list`（含 ALLOW_EGRESS 列）、`audit list`、`history list`、`ratelimit list`、`cert list`、`connection list`、`user set-quota --allow-egress=true`；真实 SSH 连接断开后 `history list` 显示 `disconnect`、最终绑定数与流量。
- 审计链路：Web 初始化/创建用户/备份与 CLI 用户更新均可在审计视图与 `audit list` 中看到，敏感字段以 `[redacted]` 呈现。
- 剩余：Web SSH/VNC（M14）、PWA/正式构建/压测（M15）、RDP（M16）；通知凭据与 webhook 事件尚未定义，本轮只保留配置存储边界与同端口路由隔离。

### M14 在线 SSH、VNC 与资源内嵌

- SSH 使用 ghostty-web 和 Go SSH client，经绑定反向通道连接目标，支持 PTY、resize、目标认证和 known_hosts。
- VNC 使用 noVNC，通过二进制 WS 直接桥接反向通道，完成缩放、全屏和显式剪贴板操作。
- 锁定第三方版本与摘要、保留许可、预压缩内嵌、按协议懒加载，接入可选可信 assets 镜像和同版回退。
- 验收覆盖 SSH 非标准端口、UTF-8、resize、首次指纹确认、主机密钥变化、错误凭据、VNC 认证与大帧、断线和撤权清理。
- 验证公网 TCP 默认关闭、跨用户 WS 拒绝、慢连接背压与并发限制、无目标凭据持久化。
- 实测最终 Vite 产物和二进制体积增量、浏览器冷启动/内存，验证内联 WASM 及回退分支、gzip 协商、MIME、ETag、CORS/CSP、完整性失败与离线启动，更新 ASSETS。

### M15 PWA、移动端与正式构建

状态：已完成。交付 manifest/图标/离线页/公共壳 SW（不缓存认证、API、私有内容与远程会话）、明暗主题、移动布局、Docker Node+Go 双阶段与只读 compose、systemd 加固、`make release`/`release-check`，并完成 1000 并发隧道实测。

- 完成 manifest、公共壳 Service Worker、图标、明暗主题及移动列表/终端交互。
- 固化前端构建、gzip、embed、Go 和 Docker 多阶段流程，更新 compose、systemd 与操作说明。
- 检查发布包包含资源、仓库忽略 dist、生产关闭开发代理，运行时单 Web 端口且不依赖 Vite。
- 按平台记录桌面和移动浏览器的安装、standalone、跨子域导航、剪贴板及全屏行为。检查认证/API/私有内容/远程会话不进入离线缓存，升级后不使用失效会话。
- 在记录 CPU、内存、系统、隧道/连接/请求模型、持续时间的条件下验证至少 1000 并发隧道，记录延迟、错误率、goroutine、内存及资源回收结果。

验证（2026-12-12，macOS arm64 / Go 1.26 / Node 26 / Chrome + agent-browser）：

- 前端 `vue-tsc --noEmit && vite build && postbuild` 通过；`make release-check` 通过：内嵌资源与清单、逐文件 gzip、SW 构建号、PWA 图标、单 Web 端口、生产文件无 `--web-dev`。
- 浏览器验证：manifest 与 SW 已注册并控制页面；390×844 视口布局可用；主题按钮切换浅/深并持久化；离线重载返回缓存壳且 `/api/` 请求为 network-error（不进入缓存）。
- 1000 并发隧道：单用户 1000 条 SSH 连接、每连接 1 条临时 HTTP 转发（`-R http:0:...`），100/s 爬坡、保持 15s、回环、认证频控关闭、用户连接/映射配额 2000、`ulimit -n 20000`。结果：0 失败，建连 p50 3.3 ms / p95 4.4 ms / max 13.4 ms；峰值 1000 会话/1000 绑定、6011 goroutine、heap 约 21 MiB、RSS 约 83.5 MiB、CPU 26.7%；关闭后会话/绑定 0、goroutine 11、heap 约 22 MiB（Go 保留内存）。报告与采样由 `tools/loadtest` 生成。
- Docker/systemd：Dockerfile、compose、unit 完成静态检查；当前环境无 Docker/systemd，镜像构建与单元启动未实测，需在部署环境复测。真实 iOS/Android 安装、standalone、剪贴板/全屏差异同样需目标设备复测。

### M16 RDP 原型与交付

状态：**首版交付完成（范围收敛）**。已实现 RDCleanPath v1、证书探测/确认/变化、IronRDP 页面与桥接；在启用 NLA 的真实 Windows 目标上验证本地账号登录、桌面显示、全屏、错误凭据提示与停用映射断开会话。首版支持范围收敛为 SSH 标准密码/公钥、VNC 密码认证、启用 NLA 的 Windows 本地账号 RDP；域账号、RDP 剪贴板、其他 Windows/服务端版本不在首版范围。

- 参考 xtun 实现 RDCleanPath 协作，先用 PureTun 反向通道验证 IronRDP WASM、TLS/NLA 与目标证书流程。
- 原型通过后确定首批服务端版本、安全类型、键盘、剪贴板和缩放范围，更新 PRD 验收与操作手册，再接入正式页面。RDP 未交付前，映射类型选项及访问入口隐藏或明确禁用并标注待支持。
- 复用远程授权与会话生命周期、目标凭据规则、预压缩内嵌和镜像机制。
- 验收覆盖受支持目标矩阵、证书首次确认与变化、域账号、错误凭据、断线、撤权、并发限制及资源加载失败。重新实测完整发行包体积和 RDP 启动/内存。

验证（2026-12-12，macOS arm64 / Go 1.26 / Node 26 / Chrome + agent-browser）：

- 新增 `internal/remote/rdp.go`、迁移 007、`/api/ws/rdp/{id}`、`/api/mappings/{id}/rdp-certificate` 与 `RdpView.vue`；IronRDP 0.11.0/0.7.0 由 postbuild 同源复制并按路由加载。
- `go test -race ./...` 通过；新增用例覆盖 ASN.1 往返、模拟 X.224+TLS 目标的证书探测、首次确认、未确认/变化拒绝、显式替换、RDCleanPath 应答（CC + 证书链 + server_addr）与双向字节桥接。
- 前端 `vue-tsc + vite + postbuild` 通过；浏览器实测 `/rdp` 证书探测与首次确认，连接后 IronRDP 成功加载并进入 CredSSP；模拟目标不实现 NLA，CredSSP 报 `InvalidToken`，未能显示桌面。
- 体积：IronRDP 6,219,042 B / 2,274,177 B gzip；dist 7,684,222 B / 2,700,630 B gzip（83 文件）；二进制 30,511,010 B（较 M14 +8.67 MB）。
- 真实 Windows 验证：证书探测/确认、NLA 本地账号登录、桌面显示、全屏、错误凭据提示、停用映射关闭会话均通过；浏览器 RDP 已连接时 heap 约 40 MB。
- 真实 SSH：Debian 12，TTY `root` 密码登录成功并进入 shell。
- 真实 VNC：noVNC 原生界面，密码认证成功并显示 Windows 桌面（HTTPS 安全上下文）。
- 首版范围：SSH 标准密码/公钥目标、VNC 密码认证、启用 NLA 的 Windows 本地账号 RDP。
- 不在首版承诺：RDP 域账号、剪贴板、其他 Windows/服务端版本；后续按需求评估。
- 若原型暴露额外网关或协议依赖，先记录实测、影响和可选方案，讨论确定后继续。

### M17 用户策略、证书与管理面完善

状态：已完成。新增用户 HTTP 授权与子域前缀约束；管理后台上传/删除/热加载根域证书；映射用户/管理交互、移动端卡片、备份下载与上传恢复等管理能力；迁移 008/009 已提交。验证以 `go build ./...`、`go vet ./...`、`go test -race ./...`、前端构建和 `make release-check` 为准；管理后台页面经 agent-browser 验证。

### M18 映射级 SSH 访问

状态：已完成。TCP 映射新增 `tcp_access=direct|ssh`；SSH 模式不开放公网 listener，所有者自己的账号公钥/密码和映射级访问公钥通过 `ssh -L` 经 `mp-<映射ID>` 访问；映射公钥只允许所属映射，不能 shell/exec/`-R`/出站。迁移 010 增加 `mapping_keys`；新增映射访问 API/UI 与 `--tcp-access` CLI；回归测试覆盖所有者、映射密钥、跨用户拒绝与 `-R` 拒绝。

### M18 增补：官网首页

状态：已完成。官网首页域名通过 `web.homepage_hosts` / `PURETUN_WEB_HOMEPAGE_HOSTS` 配置（默认 `puretun.cn`，逗号分隔，可热更）；未登录访问配置域名根路径显示内嵌软件介绍页，登录后及其他域名保持现有控制台/登录入口；配置域名同时作为根域别名。

### M18 增补：未配置域名响应

状态：已完成。管理后台可配置 `web.unknown_host_status`（400–599，默认 404）与 `web.unknown_host_body`（纯文本，默认标准 404 文本）；环境变量 `PURETUN_WEB_UNKNOWN_HOST_*` 与后台设置均支持热更新。未配置为根域/首页别名、非法子域或未匹配任何映射的域名/子域名返回该响应且禁止缓存；上游 Caddy 需用 catch-all 将未知 Host 转发到 PureTun 才能生效。

### M18 增补：HTTP 映射 Host 改写

状态：已完成。HTTP 映射新增 `rewrite_host`（默认关闭），开启后上游 Host 使用声明目标 `host:port`、非空 Origin 使用目标 HTTP 源，网关仍按原始映射子域路由；支持映射页开关、API/CLI、迁移 011 与即时生效。默认保留原始 Host/Origin，非 HTTP 映射忽略该选项。

### M18 增补：PWA 多标签稳定性

状态：已完成。HTTP 映射入口改为直接打开子域 URL，删除 `/open/{id}` 同源占位跳转页并保留重定向；动态 manifest 补齐静态模板字段（`launch_handler`、shortcuts 等），Service Worker 不缓存带票据 manifest，前端在认证状态未知时保留服务端注入的 manifest link，映射列表加载后刷新 manifest，避免 tabbed PWA 出现多余占位标签或外域 tab 长期保留 X。

### M18 增补：TOTP 绑定流程与登录有效期

状态：已完成。TOTP 设置页改为“未启用仅启用 → 二维码/动态码/绑定 → 绑定后动态码/恢复码操作”；二维码使用本地内嵌 `qrcode-generator` 渲染。启用 TOTP 时当前 Web 会话立即延长到 `web.totp_session_ttl`（默认 720h/30 天），与后续 TOTP 登录一致；新增 API 回归测试。

### M18 增补：手机端个人面板整理

状态：已完成。映射页手机筛选保持一行（搜索 + 协议，状态筛选桌面可见）；复制/编辑/删除按钮保留文字。设置页合并为“账户”“安全”两个标签，账户在前，安全页集中再认证、改密、TOTP、SSH 公钥与登录设备，解决 SSH 公钥需切页再认证的问题。

### 2026-12-20 安全审计加固

完成 Web 鉴权、HTTP 网关连接隔离、严格 Origin、管理面重置凭据再验证、频控原子占用与 IP 总桶、可信反代头、网关协议 cookie、管理员会话撤销、TOTP 启用码防重放、密钥轮换覆盖 TOTP、egress zone/默认 deny、HTTP 超时、Go 依赖升级等修复；新增 `docs/SECURITY.md` 记录残余风险。测试覆盖代理连接隔离、匿名不共享连接、Origin 精确匹配、频控并发/IP 绕过、TOTP 绑定码重放、管理员会话撤销与 TOTP 轮换。

## 3. 验证与交付约定

- 新测试聚焦配置、鉴权、迁移、生命周期与协议边界的具体回归风险。真实 OpenSSH、浏览器和目标主机集成验证保留环境和步骤。
- 改 Go 代码按项目规则执行 `go build ./...`、`go vet ./...`、`go test -race ./...`。引入前端后同步记录实际的类型检查、构建与必要浏览器验证命令。
- 阶段完成时检查对应 PRD 要求及端到端入口，更新状态、文档和 CHANGELOG。开发阶段删除被替代字段、接口、配置及命名。
- 工期、性能、最终包体和浏览器支持情况以实际实施与测试结果记录，未验证项保持待验证状态。

## 4. 开发交接与任务指派

### 阅读顺序与任务边界

1. 阅读仓库 `AGENTS.md`，确认工作约定和当前阶段。
2. 以 PRD 的需求编号界定交付范围，以 TAD 的目标设计约束实现。
3. 按本计划选择阶段并核对前置交付，涉及远程资源时同时阅读 ASSETS。
4. 阅读 CHANGELOG 了解已完成变更，用 README、OPERATIONS 和代码核对现有行为。README、OPERATIONS 顶部仍标明的基线行为，随实现进展逐项更新。

可将这组文档作为同事或 Agent 的开发输入。指派时给出阶段、关联需求、预期交付及验收命令，阶段完成需记录实际结果和剩余事项。接口、字段、配置键和错误码由负责阶段确定并回写 TAD，后续开发据此衔接。

### 需求覆盖与主要验收阶段

同一需求可由多个阶段共同完成。表中编号闭区间均包含两端，各阶段还需执行第 2 节列出的验收项。

| 阶段 | 主要覆盖需求 |
|---|---|
| M9 | R-16–R-18、R-22、R-40、R-50–R-52 |
| M10 | R-01–R-05、R-07–R-10、R-19–R-21、R-24–R-25、R-28–R-30、R-34 |
| M11 | R-23、R-26、R-31–R-34、R-40、R-43–R-44、R-52 |
| M12 | R-03–R-04、R-19–R-20、R-28–R-30、R-35–R-37 |
| M13 | R-06、R-09、R-11–R-15、R-20、R-23、R-25、R-27、R-36、R-38–R-41 |
| M14 | R-21、R-36、R-43、R-45–R-46、R-48–R-49、R-52 |
| M15 | R-06、R-22、R-42–R-44、R-49、R-51 及非功能交付验收 |
| M16 | R-03、R-36、R-47–R-49、R-52 |
| M17 | R-04、R-06、R-12、R-14、R-34、R-38、R-48 |
| M18 | R-01、R-03、R-05、R-28、R-30、R-36、R-48、R-53 |
| M18 增补 | R-54 |

### 待实施锁定的事项

| 阶段 | 需确定或验证的内容 | 完成后的记录位置 |
|---|---|---|
| M10 | 真实 OpenSSH 的命名映射语法、逻辑端口、动态回复、取消与重建流程 | TAD 协议章节、OPERATIONS 命令 |
| M11 | API 路径/字段/错误码、认证/CSRF 约定、开发 HTTPS/cookie/HMR 联调 | TAD Web/认证章节、OPERATIONS、AGENTS 命令 |
| M14 | SSH WS 消息格式、第三方资源锁定、构建增量及浏览器性能 | TAD 远程章节、ASSETS、OPERATIONS |
| M15 | 各平台安装及跨子域窗口行为、生产构建与负载测试结果 | OPERATIONS、ASSETS、本计划实际状态 |
| M16 | RDCleanPath 互操作、目标服务端/安全类型支持矩阵、证书与凭据流程 | TAD、PRD 验收、OPERATIONS、ASSETS |

实现细节可依照已批准需求自主确定并记录。若原型结果要求改变产品范围、引入额外常驻组件或放宽安全边界，先记录问题、影响与方案，讨论确定后继续相关部分。

### 本地参考资料

| 用途 | 本机位置及定位入口 |
|---|---|
| xtun 面板与远程交互参考 | `/Users/jenvan/work/cloudflare-proxy`，核对时 HEAD 为 `c837a418bbba76ff75201e9ee74959a87e92ab51`，从 `docs/ssh-tunnel.md`、`docs/vnc-tunnel.md`、`docs/rdp-tunnel.md` 及 `pages-assets/` 定位 |
| RDP 协议参考 | 上述仓库的 `src/cmd/xtun/rdp.go`、`rdp_agent.go` 及相关测试 |
| 第三方资源测量样本 | `/Users/jenvan/work/xtun-assets`，固定提交和测量口径见 ASSETS |

这些路径是本机参考入口。其他环境可获取对应版本或官方发布依赖，构建输入应锁定在 PureTun 自身依赖与清单中。交付需脱离这些本机目录完成正式构建和运行。
