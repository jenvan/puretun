## [2026-12-20] 调整默认网关会话有效期

### 变更

- Changed：`web.gateway_ttl` 默认值从 `2h` 调整为 `720h`（30 天），与启用 TOTP 后的根会话有效期一致。仍每次请求校验根会话、用户与映射状态，根会话撤销/用户停用/映射权限变化立即生效。
- Updated：默认配置模板、`.env.example`、TAD、OPERATIONS 与配置默认值测试。

### 影响面

- 私有 HTTP 映射的网关 Cookie 不再每 2 小时过期，适合 DSH 等常驻 SPA/长连接应用；管理员仍可按需覆盖该配置。
- 网关 token 不授予超过根会话的权限；访问仍要求根会话有效。

# 变更日志

## [2026-12-20] 安全审计与边界加固

### 动机

对公网暴露面做一次全量复查，修复跨映射连接复用、Origin/频控绕过、管理员会话撤销、反代 HTTPS 网关 cookie、egress IPv6 zone、TOTP 重放与 Go 依赖漏洞等问题。完整审计记录见 `docs/SECURITY.md`。

### 变更清单

- Fixed（Critical）：HTTP 网关每个绑定使用独立 Transport/ReverseProxy，删除或替换路由时关闭空闲连接；匿名请求使用独立无 keep-alive 传输，阻止跨映射/跨用户连接池复用和匿名流跟随所有者连接存活。
- Fixed（High）：CSRF 与 WebSocket 的 Origin 校验改为完整 scheme、主机与有效端口；只从回环/私网反代采信 X-Forwarded-Proto/X-Forwarded-For；网关 cookie 和授权跳转按请求协议生成，Caddy HTTPS 部署使用 Secure/`__Host-` cookie。
- Fixed（High）：频控在放行时立即占用额度，登录增加 IP 总桶，修正 IPv6 封禁键；限制代理后来源 IP 识别；清理过期频控桶。
- Fixed（High）：初始化先校验管理员状态与令牌哈希再做 Argon2id；管理员改密/重置 TOTP/停用会撤销目标 Web 会话；启用 TOTP 撤销其他旧会话；创建用户拒绝覆盖已有账号；最后管理员按启用且未过期计数。
- Fixed：启用 TOTP 的验证码消费时间步；db rotate-key 重加密 TOTP 种子；egress 拒绝带 IPv6 zone 地址并默认 deny 回环/私网/链路本地/ULA/多播网段；101 Upgrade 响应也过滤保留 cookie。
- Fixed：管理员密码重置/TOTP 重置增加 fresh reauth，管理页面增加重新验证卡，补上个人设置之外的管理面再认证绕过。
- Fixed：根 HTTP 服务增加读头/空闲超时与头大小限制；管理 socket 创建期间收紧 umask；开发 compose 增加 cap_drop；.dockerignore 排除 .env、host key、SQLite WAL 与备份。
- Changed：Go toolchain 升至 1.26.12，`golang.org/x/crypto` 升至 v0.62.0；Docker 构建镜像固定 Go 1.26.12；Service Worker shell 预缓存改为 `credentials: omit`。
- Added：新增 `docs/SECURITY.md` 与相关回归测试；同步 TAD、OPERATIONS、AGENTS、CODING_PLAN。

### 影响面

- 每个 HTTP 绑定独立连接池；匿名请求不保持上游 keep-alive（安全优先的取舍）。
- 登录失败同时计入 IP 总桶；公网直连伪造 X-Forwarded-* 不再生效。
- egress 默认拒绝私网/回环等网段，管理员需要显式调整 deny_cidrs 才能访问。
- 管理员重置密码/TOTP 或停用用户后，目标用户既有 Web 会话失效；修改密码还会断开目标 SSH 连接。
- 仍有待后续处理的安全项见 `docs/SECURITY.md`（管理员敏感接口再认证、TOTP 强制策略、绑定数量/固定端口预约、socket peer 校验等）。

## [2026-12-20] 手机端映射筛选与设置页签整理

### 变更

- Changed：映射页手机端顶部筛选保持一行，只显示搜索和协议筛选，状态筛选移到桌面；复制、编辑、删除按钮恢复文字。
- Changed：设置页由四个标签合并为“账户”“安全”两个标签，账户在前；再认证、密码、TOTP、SSH 公钥与登录设备集中到安全页，SSH 公钥不再需要切到账户安全页验证。
- Updated：PRD R-37、TAD、OPERATIONS、CODING_PLAN。

### 影响面

- 手机端无法直接切换状态筛选，仍可按搜索和协议筛选；桌面筛选能力不变。
- 设置页默认进入账户；安全操作全部集中在安全页，后端接口不变。

## [2026-12-19] 调整 TOTP 绑定界面并延长启用后的当前会话

### 变更

- Changed：两步验证未启用时只显示“启用”；点击后显示二维码、动态码输入和“绑定”；绑定成功后切换为“动态码 / 恢复码”及恢复码/关闭操作。
- Added：使用 `qrcode-generator` 在本地渲染 TOTP 二维码，并补充依赖许可文件。
- Fixed：启用 TOTP 时当前 Web 会话立即延长到 `web.totp_session_ttl`（默认 720h / 30 天），修复绑定后当前会话仍沿用密码登录 12 小时有效期的问题。
- Added：API 测试覆盖启用 TOTP 后的当前会话有效期；同步 PRD/TAD/OPERATIONS/AGENTS/CODING_PLAN。

### 影响面

- 未启用 TOTP 时不再显示动态码输入框；绑定完成前不提供恢复码/关闭操作。
- 启用后当前会话和后续 TOTP 登录会话均使用 TOTP 会话有效期；未启用/关闭 TOTP 的密码-only 登录仍使用 `web.session_ttl`。

## [2026-12-19] 修复 PWA 多标签重复与 scope_extensions 不稳定

### 动机

Chrome tabbed PWA 中打开 HTTP 映射时，同源 `/open/{id}` 占位页会留下额外标签，且 scope_extensions 未及时生效会让子域标签长期显示外域 X，手动强制刷新首页后才消失。

### 变更清单

- Removed：删除 `OpenView` 占位页；首页和映射页的 HTTP 映射入口直接使用子域 `target=_blank` 链接，旧 `/open/:id` 路径重定向到映射页。
- Fixed：前端在登录状态加载完成前不再把服务端注入的带票据 manifest 重置为静态清单；Service Worker 不再缓存 `/manifest.webmanifest`。
- Fixed：动态 manifest 补齐 `description`、`lang`、`launch_handler`、`shortcuts` 等静态模板字段；映射列表加载后刷新带票据 manifest。
- Updated：TAD、OPERATIONS、AGENTS、PRD、CODING_PLAN 的 PWA 多标签行为说明。

### 影响面

- HTTP 映射不再产生同源占位标签；scope_extensions 生效后子域作为应用标签打开，不支持跨域范围扩展的平台按浏览器策略打开单标签。
- 旧 `/open/{id}` 路径重定向到映射页；已打开的占位标签刷新后会离开占位页。

## [2026-12-19] HTTP 映射可选改写上游 Host 和 Origin

### 变更

- Added：HTTP 映射新增 `rewrite_host`（默认关闭），开启后上游请求的 Host 使用声明目标 `host:port`，非空 Origin 使用目标 HTTP 源；网关仍按原始映射子域匹配，配置即时生效。
- Added：映射页“Host 头使用目标地址”开关、映射列表 Host 改写标记、API/CLI `--rewrite-host` 与迁移 011；非 HTTP 映射强制关闭该选项。
- Added：目标应用 Host/Origin 校验示例与文档（DSH 可配合 `--trusted-host` / `--public-url`，或开启映射 Host/Origin 改写）。

### 影响面

- 默认行为不变，继续保留原始 Host。
- 开启改写的 HTTP 映射，目标应用看到的 Host 为 `<target_host>:<target_port>`，非空 Origin 为目标 HTTP 源；生成绝对链接时仍需目标应用配置对外 URL。

## [2026-12-19] 系统设置来源筛选内联到标题行

### 变更

- 系统设置页标题与来源筛选合并为同一行，来源下拉框和数量提示右对齐。
- 移动端保留同一行布局，隐藏来源文字与数量提示以节省宽度；筛选逻辑不变。

## [2026-12-19] 系统设置增加来源筛选

### 变更

- 管理后台系统设置新增来源下拉筛选，可按 `database`、`environment`、`config.default.yaml` 等来源过滤，并显示各来源数量与当前显示项数。
- 更新 R-39、TAD 系统设置说明。

## [2026-12-19] 修复未配置域名响应未覆盖未匹配映射子域

### 变更

- Changed：未配置域名状态/正文同时应用于未匹配任何映射的子域名；已停用/离线映射仍保留各自状态。
- Fixed：未知域名响应增加 `Cache-Control: no-store`，避免浏览器或代理缓存旧的 404 导致后台修改不生效。
- Updated：PRD R-55、TAD、OPERATIONS、CODING_PLAN 的适用范围与缓存说明。

### 影响面

- 后台修改未配置域名状态/正文后，未配置自定义 Host、非法子域和未知映射子域名会在后续请求立即使用新响应。
- 默认仍为 404；已配置映射及停用/离线映射行为不变。上游 Caddy 仍需将未知 Host 转发到 PureTun。

## [2026-12-19] 可配置未配置域名响应

### 动机

允许管理员自定义未配置自定义域名的 HTTP 状态与提示文字，避免固定返回框架 404，并可在上游 Caddy 后统一处理未知 Host。

### 变更清单

- Added：`web.unknown_host_status`（400–599，默认 404）与 `web.unknown_host_body`（纯文本，默认标准 404 文本）；对应 `PURETUN_WEB_UNKNOWN_HOST_STATUS` / `PURETUN_WEB_UNKNOWN_HOST_BODY`。
- Added：网关根域/根域别名之外的未知 Host 使用可热更新响应，正文为空时回退状态标准文本；状态/正文可在管理后台“设置”中修改，最大正文 4096 字节。
- Added：配置校验、网关、配置解析与设置热更新测试；补充 README/OPERATIONS/TAD/PRD/CODING_PLAN 说明。
- Note：上游 Caddy 需增加 catch-all 将未知 Host 转发到 PureTun，否则仍由 Caddy 返回自身 404。

### 影响面

- 默认行为保持未知 Host 返回 404 `page not found`；仅当管理员配置后改变状态/正文。
- 已配置的根域、首页别名、映射子域及映射服务响应不受影响。

## [2026-12-19] 官网首页首图命令动态展示

### 变更

- 首图 SSH 示例统一使用 `@puretun.cn`，不再同时展示 `-R` 和 `-L`；依次输入 HTTP 与 TCP 两条 `ssh -R` 映射命令。
- 每条命令完成后回显 `HTTP tunnel` / `TCP tunnel`；TCP 映射成功后才显示右下角的 `mysql -h puretun.cn -P 13306` 客户端卡片。
- 支持 `prefers-reduced-motion` 直接显示完整命令和结果；首图拓扑标签与服务器地址同步更新。

## [2026-12-19] 拆分 host 与 Caddy 反向代理 Compose

### 动机

支持上游已有 Caddy 终止 HTTPS 的部署方式，同时保留需要 PureTun 自带 HTTPS 和完整公网 TCP 端口池的 host 网络部署。

### 变更清单

- Added：`compose.host.yaml`，保留 host 网络、内置 HTTPS/证书与 TCP 端口池。
- Changed：`compose.prod.yaml` 改为 bridge 网络；Web 仅发布 `127.0.0.1:40080`，SSH 发布 `42222`；关闭 PureTun HTTPS 监听，不要求证书上传。
- Fixed：映射访问 URL 与网关授权回调按实际请求协议生成，Caddy 传递 `X-Forwarded-Proto: https` 后不再生成 `http://` 链接。
- Added：README/OPERATIONS 的 Caddy 反向代理示例与边界说明（Host、X-Forwarded-Proto、通配子域、TCP 端口池限制）。
- Updated：PRD R-51、TAD 部署说明与 AGENTS 结构。

### 影响面

- 上游 Caddy 用户无需为 PureTun 配置 HTTPS 或上传证书；Caddy 需设置/保留 `X-Forwarded-Proto: https`，并为 HTTP 映射提供通配子域代理。
- 非 host 模式不发布动态 TCP 端口池；需要公网 TCP 直连时使用 `compose.host.yaml` 或显式发布端口；SSH 本地转发不受影响。

## [2026-12-19] 可配置域名官网首页与镜像仓库文档修正

### 动机

为部署与使用人员提供公开的软件介绍入口；同时确认发布镜像仓库为公开仓库，无需在部署前执行 `docker login`。

### 变更清单

- Added：未登录访问配置域名根路径显示内嵌官网首页（功能、流程、安全、部署），登录后和其他域名保持现有控制台/登录入口。
- Added：`web.homepage_hosts` 管理项（逗号分隔，默认 `puretun.cn`）、`PURETUN_WEB_HOMEPAGE_HOSTS` 环境变量与公开 `GET /api/site`；配置域名同时作为根域别名受理。
- Added：`RootView`、`LandingView`、`src/lib/marketing.ts`（启动和进入根路径时读取 `/api/site`），支持后台热更新；移动端与明暗主题适配。
- Changed：移除 README、OPERATIONS 和 `compose.prod.yaml` 中不必要的 `docker compose login` 步骤，镜像仓库匿名拉取已验证可用。

### 影响面

- 仅配置域名的未登录根路径行为变化；已登录用户、映射子域、未配置域名与现有控制台不变。
- 首页资源随前端构建内嵌；新增公开配置接口 `/api/site`，不返回认证或业务数据。

## [2026-12-19] 映射卡片与编辑弹窗精简

### 变更

- TCP 映射的“访问”入口移到访问地址行右侧，与 HTTP 映射的“打开”位置一致；底部只保留
  复制/编辑/删除。
- HTTP 匿名访问改为与 TCP 直连一致的边框 + 开关样式，说明缩短为“关闭后仅所有者可访问”。
- 编辑弹窗的“启用映射”移到保存按钮同一行左侧；精简 TCP/HTTP 描述与底部提示，创建时
  不显示“变化后需重建”提示。

## [2026-12-19] 映射级 SSH 本地转发与访问密钥

### 动机

TCP 直连会把内网服务裸暴露在公网端口。通过复用现有 SSH 反向通道、映射 ID 和
`direct-tcpip`，让所有者或映射级访问公钥使用标准 `ssh -L` 访问单个映射，无需新增
SOCKS5 协议、共享账号或公网 TLS 代理；同时确保任何账号/密钥都不能访问他人映射。

### 变更清单

- Added：`mappings.tcp_access`（`direct|ssh`，既有映射默认 `direct`）与迁移 010。
- Added：`mapping_keys` 表和映射级访问公钥 API/UI：列表、添加、撤销；指纹全局唯一。
- Added：SSH 映射密钥认证、受限 `direct-tcpip` 路由、仅 SSH 访问绑定（无公网 listener）；
  owner 可用自己的账号公钥/密码访问本人映射，映射密钥只能访问所属映射。
- Added：映射编辑“公网 TCP 直连”开关；Web 新建 TCP 默认仅 SSH；映射“访问”弹窗展示
  自己的命令、对方生成/访问命令和访问公钥管理。
- Changed：协议/访问方式/端口变化需要重建绑定；直接模式 UI 明确警告公网裸 TCP 风险。
- Updated：PRD R-53、TAD §6/§7、OPERATIONS、AGENTS、README。

### 影响面

- 数据库新增迁移 010；旧映射保持 `direct` 行为，Web 新建 TCP 默认 `ssh`。
- `mapping add/update` 增加 `--tcp-access`；CLI 列表/详情显示访问方式。
- 管理员不绕过归属；映射访问公钥不能作为账号公钥或访问其他映射。

## [2026-12-19] CI 仅在 Tag 构建二进制并移除 386

### 变更

- GitHub Actions Release 工作流改为仅在推送 tag 时触发，main 分支推送不再构建
  二进制产物；移除 linux/386 目标。
- 发布 tag 直接作为 GitHub Release tag，不再自动生成日期 tag。

## [2026-12-18] 映射表单说明与生产 Compose

### 变更

- 公网 TCP 端口输入框下方的说明移到底部统一说明，输入区更干净。
- 新增根目录 `compose.prod.yaml`，直接拉取
  `crpi-mvl2ekt92j8iofou.cn-shenzhen.personal.cr.aliyuncs.com/jenvan/puretun:latest`；
  使用 host 网络监听 80/443/42222 与 TCP 端口池，数据卷 `/data`。
- README/OPERATIONS 补充镜像部署与首次初始化流程。

## [2026-12-18] 映射顺序稳定与编辑表单重排

### 变更

- 映射列表组内固定按名称/ID 排序，不再按启用/在线状态排序；启停映射后位置不变。
- 编辑表单改为：类型与子域/公网 TCP 端口（RDP/VNC/SSH 留空）同一行，目标主机与
  目标端口下一行并排。

## [2026-12-17] 匿名映射状态标签收拢

### 变更

- 移除独立的高亮“匿名”徽标；匿名 HTTP 映射改为在在线/离线状态后追加
  灰色“（匿名）”，与状态合并显示，避免视觉喧宾夺主。

## [2026-12-17] 映射卡片标签融合与间距

### 变更

- 在线/离线状态移到标题行并紧跟协议标签；标题与开关/选择框水平居中。
- “匿名可访问”缩短为“匿名”；移除重复的“仅 Web”标签（访问地址行已显示）。
- 目标/访问地址行加大行间距，卡片信息层级更清晰；匿名标签仅在 HTTP 匿名映射显示。

## [2026-12-17] 映射分组卡片左侧空白收紧

### 变更

- 移除映射分组外层 Card 的默认 `p-5`，改用无内边距容器；移动端单条卡片内边距
  收紧到 10px，左侧空白明显减少。

## [2026-12-17] 映射卡片打开入口重新布局

### 变更

- 映射卡片的“打开”/在线状态从底部开关旁移到访问地址行右侧；在线为蓝色“打开”链接，离线为灰色状态。
- TCP 映射不再显示“离线打开”按钮，仅在访问行右侧显示在线/离线状态。
- 底部只保留复制/编辑/删除操作，消除开关旁孤立的小按钮。

## [2026-12-16] 映射卡片与用户列表状态开关位置调整

### 变更

- 用户面板映射卡片：启用/停用 Switch 与文字移动到右上角，位于卡片选择 checkbox 之前。
- 管理后台用户页：桌面端状态列移动到操作列之前，并在 Switch 前显示“启用/停用”；手机端状态开关移动到操作按钮行左侧。

本文件记录所有涉及代码改动的需求变更与 bug 修复，采用日期标题和变更类型，说明动机、变更清单与影响面。文档及配置微调可豁免。

## [2026-12-15] 管理后台大气化与移动端卡片列表

### 变更

- 管理后台内容更宽松：更大标题/卡片圆角与留白、概览统计图标、统一表格和抽屉视觉。
- 顶部 Tab 全部使用两字标签（概览/用户/映射/连接/证书/设置/审计）。
- 手机端用户、映射、连接、系统设置、安全审计均改为卡片列表，不再依赖横向滚动表格。
- 设置移动卡片编辑按钮保持不换行；手机端所有管理列表均支持纵向阅读。

## [2026-12-15] 管理后台数据库导入（恢复）

### 变更

- 新增管理员备份上传接口：multipart 上传 `.db`，校验 SQLite 完整性、外键、迁移
  记录与 `APP_SECRET_KEY` 后写入备份目录并排队。
- 服务启动、打开数据库前自动应用 `restore.pending` 并离线替换主库，成功后清除
  标记；避免运行中直接替换 SQLite 文件。
- 备份列表显示时间/大小与下载，增加导入备份入口和待恢复提示；补充操作文档。

## [2026-12-15] 管理后台交互与备份完善

### 变更

- 用户/映射状态与启停合并为 Switch；用户编辑抽屉按“账户 / 访问权限 / 配额与连接”分组并统一开关样式。
- 证书页重构：当前生效与上传证书分区展示，名称独占一行，证书/私钥 PEM 等宽等高对齐。
- 系统设置列顺序调整为“键 / 有效值 / 期望值 / 来源”，移除设置与审计的内部滚动列表；
  审计改为每页 20 条分页。
- 备份卡支持一键生成、时间/大小展示与下载；新增管理员备份下载接口。

## [2026-12-15] 管理后台导航改为 Tab / 手机折叠

### 变更

- 管理后台桌面端顶部导航改为 Tab 形式（下划线活动态），不再使用按钮胶囊。
- 手机端折叠为一个“当前页面”按钮，点击展开页面列表；切换后自动收起。
- 概览版本号限制单行显示，避免卡片高度不一致。

## [2026-12-15] 统一设置页与管理后台视觉

### 变更

- Button 默认主操作统一为蓝色（与登录/PWA/映射主按钮一致），主/次/危险操作层级统一。
- 设置页与管理后台标签统一为蓝色活动态；管理后台顶部品牌、返回入口、主题/退出操作统一为轻量样式。
- 管理后台卡片统一标题字号、阴影与内边距；表格表头/行悬停态统一，新建用户操作按钮不再拉满整行。

## [2026-12-13] TOTP 会话与 manifest 票据延长

### 变更

- 新增 `web.totp_session_ttl`（默认 `720h`）：仅完成 TOTP 的完整登录使用
  30 天 Web 会话与 cookie；密码-only 登录仍使用 `web.session_ttl`（12h）。
- PWA manifest 票据有效期从 24 小时延长到 30 天，避免安装后 manifest 刷新
  时突然丢失 `scope_extensions`。
- 更新 TAD/OPERATIONS 配置说明。

## [2026-12-13] HTTP 服务同源跳转页

### 变更

- 新增 `/open/{id}` 同源跳转页：HTTP 映射先在同源新标签打开该页，再
  `location.replace` 到子域 URL，避免 Chrome 桌面把跨源 `target=_blank`
  直接交给普通浏览器。
- 首页/映射页 HTTP 入口改为 `/open/{id}`；RDP/VNC/SSH 仍直接打开同源页面。
- 保留 scope_extensions 关联文件；配合签名的初始 manifest link 使用。

## [2026-12-13] PWA scope_extensions 接入 HTTP 子域

### 变更

- manifest 改为动态端点：带当前用户签名票据时，枚举最多 10 个已启用 HTTP
  映射子域写入 `scope_extensions`；无票据仍返回合法 manifest，不泄露设备清单。
- 票据 HMAC 绑定用户与 24 小时有效期，放在 manifest query 中；服务端返回
  根域 HTML 时直接注入带票据的 `<link rel="manifest">`，避免登录后 JS 更新
  错过 Chrome 首次安装，前端仍保留动态更新作为兜底。
- 所有映射子域全局拦截 `/.well-known/web-app-origin-association`，返回根域
  manifest id 的关联文件；不受登录/内网应用影响。关联键为 `https://根域/`，
  与 manifest `id: "/"` 解析结果一致。
- 新增 API/service/gateway 测试，覆盖 scope_extensions、匿名 manifest 与关联文件。
- 更新 PRD/TAD/OPERATIONS/AGENTS。

## [2026-12-13] 多选命令增加自动重连复制

### 变更

- 映射页底部多选命令条在原有复制按钮后增加“自动重连”复制按钮。
- 复制内容为一行的 `trap` + `while true` 循环：断线后等待 3 秒重连，
  按 Ctrl+C 输出 `Bye ~` 并退出；保留原有 SSH `-R` 命令不变。
- 修复复制内容中的 `echo` 格式串变成真实换行的问题；改用 `printf` 的 `\n` 转义，复制结果保持单行。
- 更新操作手册说明。

## [2026-12-13] PWA 多标签与服务新标签打开

### 变更

- manifest 启用 Chrome tabbed 应用模式：`display_override: ["tabbed"]`，配置
  home tab（锁定 `/`）与 new tab button（`/mappings`），安装后可在一个窗口内
  多标签浏览。
- 映射卡片的“在线/打开”改为 `<a target="_blank" rel="noopener">`；首页在线
  卡同样使用链接。HTTP 映射打开地图子域，RDP/VNC/SSH 打开同源 Web 入口，均
  在新标签页中打开，不再替换当前页面。
- RDP/VNC/SSH 页面标题改为“映射名 · 协议 - PureTun”，不再全部显示 PureTun；HTTP 子域为独立 origin，仍按浏览器安全模型进入浏览器标签。
- release-check 增加 tabbed/home tab/new tab/图标文件检查。
- 更新 OPERATIONS/AGENTS 的 PWA 行为说明。

## [2026-12-13] 修复 HTTPS 切换后的 CSRF 校验失败

### 原因

从 HTTP 切换到 HTTPS 后，服务端只读写 `__Host-puretun_csrf`，但前端优先读取了
旧 HTTP 留下的无前缀 `puretun_csrf`，把过期 token 放进 `X-CSRF-Token`，导致
“CSRF 校验失败”。

### 变更

- 前端按当前页面协议选择 CSRF cookie：HTTPS 只读取 `__Host-puretun_csrf`，
  HTTP 只读取 `puretun_csrf`；HTTPS 不再回退旧无前缀 cookie。
- 缺少当前协议 cookie 时会重新请求 `/api/auth/csrf` 获取匹配 token。
- 已用 HTTPS 测试服务复现并验证：仅保留旧 HTTP cookie 时也能正常登录。

## [2026-12-13] 页面标题收敛与移动端固定工具栏

### 变更

- 移除首页、映射页、设置页的大标题与副标题，设置页右上角账号信息一并移除；映射“新建”移入桌面筛选栏，减少重复页头。
- 手机端映射筛选栏与设置标签改为 `fixed` 在全局导航下方，不再随内容滚动；用等高占位避免遮挡。
- 映射卡片 checkbox 与删除按钮右边缘对齐。

## [2026-12-13] 品牌 Logo 与登录页重设计

### 变更

- 新增闪电图形 Logo（蓝青渐变圆角底 + 白色闪电），用于全局顶部导航、管理后台、登录页、初始化页与 PWA 图标。
- 登录页改为桌面双栏品牌视觉 + 登录卡、移动端单列布局；补充 TOTP 副标题、返回账号密码入口与主题切换。
- 初始化页复用同一品牌布局和表单卡样式。
- PWA：manifest 增加 id/shortcuts/display_override，更新 192/512/maskable/apple-touch 品牌图标与 iOS meta；清单使用 `application/manifest+json`，sw.js/manifest 改为 no-cache；个人中心新增安装卡，HTTPS 非安全上下文给出明确提示。

## [2026-12-13] 映射卡片减负与设置间距修正

### 变更

- 映射卡片不再显示完整 SSH 命令；复制按钮移到编辑按钮前，手机端仅显示图标；勾选右上角 checkbox 后命令仍在底部浮动区显示。
- 设置页“修改密码”说明文字统一为 `text-sm`，与重新验证/两步验证等卡片一致。
- 移动端收紧设置页纵向间距，移除隐藏页头占位造成的重新验证卡片上方空白；映射/设置顶栏改为自然吸顶，不再插入固定占位。

## [2026-12-13] 映射卡片布局细化

### 变更

- 映射卡片减少 padding；选择框浮动到卡片右上角，不再占据正文宽度。
- 标题/目标/访问地址/命令分段展示，命令自带浅色背景与复制图标。
- 启用开关与在线/打开按钮放在底部左侧，编辑/删除放底部右侧，不再挤在中间。

## [2026-12-13] 协议标签、在线打开与移动端浮动细化

### 变更

- SSH/VNC/RDP 统一仅 Web 入口：迁移 009 将既有映射 `tcp_mode` 归一为 `none`，新建/修改时拒绝公网 TCP；需要公网端口改用 TCP 类型映射。
- 映射列表协议标签按 HTTP/TCP/VNC/RDP/SSH 配色；在线状态移到编辑前，与打开图标合并，离线灰显且不可打开。
- 首页卡片手机端显示 2.5 张横向滑动；全局导航在退出前显示登录账号。
- 映射筛选/设置标签在手机端直接从全局导航第二行固定浮动；首页卡片保持第二行浮动。
- 设置页改密不再重复输入当前密码，统一依赖“重新验证”卡片；后端改密校验近期再认证。

## [2026-12-13] 首页与移动端导航细化

### 变更

- 新增首页 `/`：在线映射/配额卡片 + 按组在线映射列表，点击卡片直接打开；`/` 不再直接跳映射页。
- 全局导航改为纯文本+下划线活动态，去掉按钮式胶囊；用户导航增加首页。
- 映射页移除“全选当前筛选”工具条；选中后在底部浮动显示自动拼接命令、复制与清空；打开/编辑/删除改为靠右图标。
- 手机端隐藏页面大标题/副标题；首页卡片、映射筛选、设置标签均在全局 LOGO 导航第二行浮动；映射页新建按钮改为底部浮动圆钮。

## [2026-12-13] 用户/管理面板重构与证书上传

### 变更

- **用户面板**：根域 `/` 直达映射列表；顶部仅保留映射/设置/管理员切换，手机端底部导航；移除独立 Dashboard。设置页重组为账户安全、SSH 公钥、登录设备、配额与账户四个标签。
- **管理面板**：独立 `/admin` 布局与导航（概览/用户/映射/连接/证书/系统设置/审计），提供“用户面板”返回入口。
- **用户编辑**：新增子域前缀（唯一、约束 HTTP 子域）、HTTP 映射开关；收回 HTTP/TCP 权限会停用依赖映射并终止业务流；支持 TCP/公网 TCP、允许端口、连接/映射配额、连接时长（数字+单位）、账户有效期（日期）、出站代理与密码重置。迁移 008 增加 `allow_http`、`subdomain_prefix`。
- **证书**：迁移 008 增加 `tls_certificates`；管理证书页可上传 PEM 证书/私钥（同名覆盖）、删除、重新加载；私钥 AES-GCM 加密存 DB，上传证书优先于 YAML 文件并原子热加载。
- **连接**：调整时长改为数字 + 分钟/小时/天下拉组合。
- 删除未使用的 DashboardView；更新 PRD/TAD/OPERATIONS/CHANGELOG。

## [2026-12-13] 真实目标验证与 M16 首版范围收敛

### 变更

- 真实 Windows RDP：NLA 本地账号登录、桌面显示、全屏、错误凭据与停用断开会话验证通过；页面标注改为“NLA 本地账号”。
- 真实 Windows VNC：noVNC 原生界面在 HTTPS 安全上下文下密码认证并显示桌面。
- 真实 Debian 12 SSH：TTY `root` 密码登录成功并进入 shell。
- 首版范围：SSH 标准密码/公钥、VNC 密码认证、启用 NLA 的 Windows 本地账号 RDP；域账号、RDP 剪贴板与其他版本不在首版承诺。

## [2026-12-13] SSH 全屏页恢复临时私钥入口

### 变更

- SSH 全屏页浮动菜单新增“私钥”，可粘贴仅本次会话使用的私钥；加载后输入 `login as` 即用私钥认证，认证后立即从内存清除。
- 密码仍为默认 TTY 登录流程；私钥不写入数据库、日志或浏览器持久存储。

## [2026-12-13] 远程页面全屏化与原生控制界面

### 动机

SSH/VNC/RDP 原先包在根域页头、卡片和 60vh 容器里，操作区占用画面；SSH 需在页面表单预先输入凭据；VNC 使用自建按钮栏而非 noVNC 原生控制，RDP 固定 1600×900 在较矮窗口显示不完整。

### 变更清单

- **Changed：独立全屏页面**。SSH/VNC/RDP 路由标记 fullscreen，App 不渲染根域页头、最大宽度、卡片边框与 padding；远程内容铺满视口，控制菜单以半透明浮动条显示（VNC 使用 noVNC 自带控制栏）。
- **Changed：SSH TTY 登录**。移除凭据表单；终端依次提示 `login as:` 与不回显的 `password:`，主机指纹首次确认/变化警告使用 `yes/no` 交互，浮动条提供断开/重连/退出。凭据仅存在内存与 WS start 帧。
- **Changed：VNC 原生界面**。`/vnc/<id>` 全屏嵌入 noVNC 1.7.0 原生 `vnc.html`；`?ui=lite` 使用 `vnc_lite.html`；透传 `resize`、`view_only`、`quality`、`compression`、`show_dot`、`reconnect`。新增 vendored `app/` 与两份 HTML，postbuild 生成 gzip/清单。VNC AES 认证依赖 Web Crypto，需 HTTPS 或 localhost。
- **Changed：RDP 全屏**。登录面板与浮动控制条覆盖在全屏画布上；桌面尺寸按视口宽高计算并使用 fit 缩放，修复原 60vh 容器裁切。
- **Docs**：TAD §8.1–8.3、OPERATIONS、ASSETS（dist 8,419,276 B / 2,883,424 B gzip，151 文件）与 AGENTS 同步；release-check 校验 vnc.html/vnc_lite.html。

### 影响面

- 修改 `frontend/src/App.vue`、路由、`SshView.vue`、`VncView.vue`、`RdpView.vue`、`scripts/postbuild.mjs`；新增 `frontend/vendor/novnc/{app,vnc.html,vnc_lite.html}`（noVNC 1.7.0 官方文件）。
- 远程页面不再显示全局导航；返回/断开使用浮动菜单或浏览器后退。VNC 公网 HTTP 下 AES 认证不可用，需部署 HTTPS。
- 旧书签路径不变；VNC 查询参数新增。

## [2026-12-13] 映射页多选命令、开关与编辑交互

### 动机

映射命令原来把 `-R` 放在账号@主机之前，新增映射需要回头插入；列表的启停/打开/编辑/删除分散，编辑 SSH/VNC/RDP 需手填目标端口，公网 TCP 选项对所有协议显示且固定端口容易触发无权限错误。

### 变更清单

- **Added：多选合并命令**。行首复选框、按组/全选筛选；选中多条后生成一条 SSH 命令，命令格式改为 `ssh -T -p <port> <user>@<host> -R ... -R ...`，账号@主机在前，可在末尾继续追加 `-R`。API 映射卡片新增 `ssh_host` / `ssh_port`。
- **Changed：列表操作布局**。启停改为 switch，复制命令改为紧跟命令的图标按钮；打开/编辑/删除收拢到行尾操作区。
- **Changed：编辑表单**。选择 SSH/VNC/RDP 自动填充目标端口 22/5900/3389，HTTP 默认 80；目标端口仍可修改并保留类型建议。
- **Changed：公网 TCP**。仅 TCP 类型显示单个“公网 TCP 端口”输入：留空自动分配，填写固定端口需账号允许列表；无固定端口权限时输入禁用，未获准原生 TCP 时 TCP 类型不可选。SSH/VNC/RDP 页面固定为仅 Web 入口（原生 TCP 仍可经 CLI/API 显式配置）。
- **Docs**：OPERATIONS 映射页说明与命令示例、README 命令示例同步；新增回归断言检查命令顺序与 `ssh_host`/`ssh_port`。

### 影响面

- 修改 `frontend/src/views/MappingsView.vue`、`frontend/src/lib/api.ts`、`internal/api/mappings.go`、API 测试与文档。
- 旧映射命令需按新顺序重新复制；OpenSSH 需支持选项重排（macOS/glibc 默认支持；`POSIXLY_CORRECT` 或 OpenBSD 客户端请把 `-R` 放在主机前）。
- 非 TCP 映射在页面上不再暴露原生 TCP 选项；既有配置仍按原方式生效，保存编辑时会收敛为仅 Web。

## [2026-12-12] 修复 HTTP 访问时 Secure cookie 导致 CSRF 缺失

### 动机

同一实例同时启用 HTTP/HTTPS 时，cookie 名称与 Secure 由静态配置（`listen.https` 非空）决定。用户经 HTTP 访问 `niuren.cn` 初始化页面时，服务端写入 `__Host-puretun_csrf; Secure`，浏览器在 HTTP 下拒收，随后 POST 报“缺少 CSRF 凭据”。

### 变更清单

- **Fixed：cookie 安全属性按请求协议决定**。TLS 请求或 `X-Forwarded-Proto: https` 使用 `__Host-` 前缀与 Secure；纯 HTTP 使用 `puretun_csrf` / `puretun_session`，不再受是否配置 HTTPS 监听影响。
- **Fixed：CSRF 接口重复 Set-Cookie**。`/api/auth/csrf` 不再经中间件预置 cookie，只由 handler 生成一次。
- **Tests**：新增 `TestCookieSecurityFollowsRequestScheme`，覆盖 HTTP 无前缀/非 Secure 与 HTTPS 反代 `__Host-`/Secure；全量 API 测试通过。
- **Docs**：TAD §7.2、OPERATIONS §4.2、AGENTS 更新 cookie 约定。

### 影响面

- 修改 `internal/api/{server,auth,me,mappings}.go`、`cmd/puretun/cmd/serve.go`；移除静态 `Deps.CookieSecure`。
- 同一实例可同时用 HTTP 与 HTTPS 访问；切换协议后需重新登录（会话 cookie 名称不同）。反向代理部署可传 `X-Forwarded-Proto: https` 保留 `__Host-`。

## [2026-12-12] M16 RDP 原型与 RDCleanPath

### 动机

按 PRD R-47 验证 IronRDP + RDCleanPath 在 PureTun 反向通道上的可行性。原计划先完成互操作原型、再收敛支持矩阵；当前已实现服务端协议与前端入口，但缺少真实 Windows 目标，NLA/显示矩阵验收待环境。

### 变更清单

- **Added：RDCleanPath**。新增 `internal/remote/rdp.go`：DER 编解码、X.224 透传、按 TPKT 长度读取 CC、目标 TLS 终结与证书链回传、RDCleanPath 错误 PDU、解密后字节流与 WebSocket 双向桥接。
- **Added：证书确认**。迁移 007 新增 `rdp_known_certs`；`GET /api/mappings/{id}/rdp-certificate` 探测目标证书并返回 known/changed；`/api/ws/rdp/{id}` 要求首次 `trust=<指纹>`、变化 `trust=<新指纹>&replace=1`，否则回错误并审计。
- **Added：IronRDP 页面**。`/rdp/<映射ID>` 动态加载 `@devolutions/iron-remote-desktop@0.11.0` 与 `-rdp@0.7.0`（同源自包含 ESM、WASM 内联），支持用户名/`DOMAIN\user`/`user@domain`、密码、证书确认、错误 backtrace；页面标注“原型支持”。
- **Changed：构建与资源**。postbuild 复制 IronRDP 到 `dist/vendor/rdp/`、记录清单摘要与 MIT/Apache-2.0 NOTICE；RDP 仅在该路由加载。dist 增至 7,684,222 B / 2,700,630 B gzip，二进制增至 30,511,010 B。
- **Docs**：TAD §4/§7.2/§8.3、OPERATIONS §4.5、ASSETS、AGENTS、CODING_PLAN、README 记录实现、限制与待验收矩阵。

### 影响面

- 新增迁移 007、`internal/remote/rdp.go`、`internal/api/rdp_test.go`、`frontend/src/views/RdpView.vue`；修改 API/路由、service/repository/model、postbuild 与前端路由。
- 服务端终结目标 TLS 并接触 CredSSP 材料，凭据不落库；仅映射所有者可用，管理员不绕过归属，复用 `remote.max_sessions` 与空闲限制。
- **未完成验收**：真实 Windows 10/11/Server 的 NLA、域账号、错误凭据、桌面显示、键盘、剪贴板、缩放、断线/撤权矩阵未验证；需用户提供可访问目标与凭据后继续。未通过前不宣称 M16 完成。

## [2026-12-12] M15 PWA、主题与正式构建交付

### 动机

按 PRD R-46–R-49、R-52–R-53 补齐可安装 PWA、明暗主题、移动端适配、正式多阶段构建与 1000 并发隧道验收，确保发行包内嵌完整资源、生产不依赖 Vite/Node，并明确离线缓存与认证/API/远程会话的隔离边界。

### 变更清单

- **Added：PWA**。新增 `manifest.webmanifest`、192/512/maskable 图标、离线页与公共壳 Service Worker；仅缓存应用壳、图标和带指纹静态资源，`/api/`、`/ws/`、`/webhooks/`、`/authorize`、`/__puretun/` 与非 GET 请求不缓存。导航网络优先、离线回退壳/离线页；缓存名由构建内容派生，升级删除旧壳与旧资源。
- **Added：明暗主题**。默认跟随 `prefers-color-scheme`，页头按钮切换并持久化到 `localStorage`，入口脚本防闪烁；Tailwind `dark` 改为 class 变体。
- **Added：移动端适配**。页头窄屏换行、导航横向滚动、用户名隐藏；SSH 终端/虚拟键盘与 VNC 触摸、缩放、全屏、显式剪贴板在操作手册记录平台行为。
- **Added：正式构建**。Dockerfile 改为 Node 26 前端构建 + Go 1.26 编译的双阶段，运行层 scratch，注入版本/构建时间；`make release` 生成 Linux 静态二进制；`make release-check` 校验内嵌资源、逐文件 gzip、PWA 清单/SW 构建号、单 Web 端口、生产文件无 `--web-dev`、dist 不入库。
- **Changed：部署加固**。compose 使用只读根文件系统、tmpfs、`no-new-privileges`、init 与优雅停止；systemd 增加 ProtectHome/PrivateDevices/内核/地址族/时钟保护与 `ReadWritePaths`。
- **Added：压测工具**。`tools/loadtest` 建 SSH 反向 HTTP 隧道并采样 `/api/stats` 的会话/绑定/goroutine/heap 与 `ps` 的 RSS/CPU，输出 JSON 报告并校验回收；admin `/api/stats` 增加 `active_bindings` 与 runtime 字段。
- **Docs**：TAD §7.1/§10、OPERATIONS 新增 PWA/主题/移动端与构建部署章节；AGENTS、CODING_PLAN、README、CHANGELOG 同步；`tools/loadtest/README.md` 记录压测条件。

### 影响面

- 新增 `frontend/public/{manifest.webmanifest,sw.js,offline.html,icons}`、`frontend/src/lib/theme.ts`、`scripts/release-check.sh`、`tools/loadtest/`。
- 修改 `frontend/{index.html,App.vue,style.css,main.ts,scripts/postbuild.mjs}`、`internal/admin/handler.go`、`Dockerfile`、`compose.yaml`、`deploy/puretun.service`、`Makefile`、`.dockerignore`。
- 生产构建必须先生成 `internal/web/dist`（Docker 内自动完成）；PWA 安装作用域为根域，映射子域不纳入缓存。
- 1000 隧道实测（回环、100/s 爬坡、保持 15s）：0 失败，p50 3.3 ms / p95 4.4 ms / max 13.4 ms；峰值 1000 会话/1000 绑定、6011 goroutine、heap 约 21 MiB、RSS 约 83.5 MiB、CPU 26.7%；关闭后会话/绑定 0、goroutine 11。Docker/systemd 与真机 iOS/Android 需在部署环境复测。

## [2026-12-12] M14 浏览器 SSH/VNC 与资源交付

### 动机

按 PRD R-21、R-36、R-43、R-45–R-46、R-48–R-49、R-52 交付浏览器远程访问：用户无需额外客户端即可在根域打开 SSH 终端与 VNC 桌面，同时锁定第三方资源版本、完整性、体积与离线回退。

### 变更清单

- **Added：SSH 远程终端**。新增 `/ssh/<映射ID>` 页面与 `/api/ws/remote/{id}`：ghostty-web 显示终端，Go SSH client 经映射 Binding 的反向通道连接目标；支持目标密码或临时私钥、PTY `xterm-256color`、窗口 resize、UTF-8 字节流与退出状态。
- **Added：目标指纹信任**。迁移 006 新增 `ssh_known_hosts`（按用户/映射保存键类型、SHA256、authorized-key）；首次连接仅做无认证握手采集指纹并等待用户确认；指纹变化返回 `hostkey_changed` 阻断，用户显式“更新指纹并连接”才替换并写审计。
- **Added：VNC 远程桌面**。新增 `/vnc/<映射ID>` 页面与 `/api/ws/vnc/{id}`：noVNC 同源模块树按路由加载，服务端在二进制 WebSocket 与反向通道间双向桥接；RFB 认证在目标端完成，提供缩放、全屏与显式剪贴板发送。
- **Added：远程会话边界**。`remote.max_sessions`（4）按映射限制并发，`remote.idle_timeout`（30m）空闲关闭；WS 严格同源、会话全量认证、映射归属/协议/enabled/online 校验，管理员不绕过归属；目标凭据不落库、不写日志，仅在会话内存与 WS 帧中。
- **Added：资源交付**。构建后生成每个静态文件的 gzip、第三方许可（ghostty-web MIT、noVNC MPL-2.0）与 `assets-manifest.json`（路径、长度、SHA-256、版本）；Go 内嵌并按 `Accept-Encoding` 发送 `.gz`，设置 `Vary` 与区分表示的 ETag；SSH/VNC 分别按路由懒加载。
- **Added：可选镜像**。`assets_base_url` 配置后仅 ghostty-web 单文件启用镜像：镜像清单必须与本地版本、SHA-256 一致，浏览器校验文件摘要后才导入，失败回退内嵌；noVNC 模块树保留同源加载。
- **Changed：静态服务**。内嵌来源支持预压缩、ETag/304、正确 MIME 与缓存策略；目录/开发来源行为不变。
- **Changed：依赖与构建**。新增 `github.com/coder/websocket`、`ghostty-web@0.4.0`、`@novnc/novnc@1.7.0`；Vite target 提升到 esnext 以支持 noVNC 顶层 await；`make web-build` 追加 postbuild。
- **Docs**：TAD §3/§4/§7.2/§8 回写远程协议、known_hosts、配置与资源规则；OPERATIONS 增加在线 SSH/VNC 使用与边界；ASSETS 更新实测体积/许可/镜像规则；AGENTS、CODING_PLAN、README、CHANGELOG 同步。

### 影响面

- 新增迁移 006、`internal/remote/`、`internal/api/remote.go`、`frontend/src/views/{SshView,VncView}.vue`、`frontend/src/lib/assets.ts`、`frontend/scripts/postbuild.mjs`。
- 修改 `internal/{api,session,sshd,service,web,config,model,repository}`、`cmd/puretun` 配置模板与依赖、`frontend/{vite.config.ts,package.json,router,api.ts,MappingsView}`。
- 远程访问要求映射在线且协议为 ssh/vnc；VNC 默认 Web-only，不开放公网 TCP。旧客户端无需变更。镜像为可选配置，默认同源。
- 已知限制：镜像仅覆盖 ghostty-web 单文件；终端键盘输入的浏览器自动化回显未在本轮验证（协议层测试覆盖）；正式冷启动/内存基线与压测在 M15。

## [2026-12-12] M13 管理面、CLI 整合与审计

### 动机

M12 只有用户侧页面与映射管理，缺少管理员统一后台、审计、连接历史、流量趋势与保留策略；CLI 仍沿用 account/session 旧命名，出站代理也只有全局开关。按 PRD R-06、R-09、R-11–R-15、R-20、R-23、R-25、R-27、R-36、R-38–R-41 交付管理面并完成命名整合。

### 变更清单

- **Added：管理后台**（R-38）。根域 `/admin` 提供概览（在线用户/连接/映射、近 7 天 Top 用户、证书、版本与构建时间）、用户、映射、连接、系统设置与安全审计模块；菜单仅管理员可见，`/api/admin/*` 同时校验 `role=admin` 与全量认证，管理员不获得用户私有服务访问权。
- **Added：审计与连接历史**（R-41）。新增 `audit_logs` 与 `connection_history`：登录/TOTP/用户/公钥/映射/连接/设置/证书/备份/解封等操作留痕，敏感字段脱敏；连接结束记录原因、绑定数、流量与来源，不含终端内容或目标凭据。CLI 新增 `audit list`、`history list`。
- **Added：流量汇总与保留策略**。新增 `traffic_daily`，按 `traffic.flush_interval` 汇总在线绑定增量，保留 `retention.audit_days` / `connection_days` / `traffic_days`；后台周期清理。
- **Added：证书、备份与频控管理**（R-14/R-23/R-40）。`cert list/reload`、设置页证书到期列表与热加载（失败保留旧证书）、一键一致性备份到数据库同目录 `backups/`、`ratelimit list/unban` 与后台封禁查看/解除（SSH 与 Web）。
- **Added：出站代理双授权与安全拨号**（R-27）。用户新增 `allow_egress`（默认关闭），需与 `egress.enabled` 同时开启；解析全部候选 IP、按 `deny_cidrs` 过滤后固定 IP 拨号，重试重新解析并复查，防止 DNS 重绑定。
- **Changed：CLI 命名与端点**（TAD §9）。`account` → `user`，`session` → `connection`；本机管理端点同步为 `/api/users`、`/api/connections`，新增 `/api/audit`、`/api/history`、`/api/ratelimit`、`/api/certs`。
- **Changed：配置**。新增 `retention.audit_days`（90）、`connection_days`（30）、`traffic_days`（365）与 `traffic.flush_interval`（1m）。
- **Docs**：TAD 回写管理面、审计、流量、egress 与 CLI/Web 能力表；OPERATIONS 增加管理后台、审计/历史/频控/证书/备份与 egress 说明；AGENTS 更新基线、结构、命令与约束；CODING_PLAN M13 验证；README、CHANGELOG 同步。

### 影响面

- 新增迁移 005、`internal/api/admin.go`、`internal/api/admin_test.go`、`internal/sshd/egress.go`、`internal/service/admin_test.go`、`cmd/puretun/cmd/adminops.go`、`frontend/src/views/AdminView.vue`。
- 修改 `internal/{admin,api,config,model,repository,service,session,sshd,util/ratelimit,proxy/http}`、`cmd/puretun/cmd/{user,connection,root,serve,user/mapping}.go`、`frontend` 路由/导航/API 类型、`Makefile` 之外的构建输入。
- 旧 CLI 名称 `account`/`session` 不再保留（开发阶段直接替换）；升级需重新执行迁移 005。出站代理默认仍关闭，且用户需显式授权。

## [2026-12-12] M12 用户映射与私有 HTTP 网关

### 动机

M10 的映射只能通过 CLI 管理，HTTP 映射对公网完全开放；按 PRD R-03–R-04、R-19–R-20、R-28–R-30、R-35–R-37 交付映射页面与默认私有的 HTTP 网关，并提供一次性授权与匿名访问控制。

### 变更清单

- **Added：映射页面**。`/mappings` 按分组展示，支持搜索、协议/状态筛选、在线优先、流量与状态、命令复制、HTTP 入口打开、启停、编辑与删除；新建表单按目标端口 22/5900/3389 推荐 SSH/VNC/RDP 类型，允许修改；协议或公网端口变化展示重建命令提示。
- **Added：映射 API**。`/api/mappings` 用户自助 CRUD/开关，返回访问地址、命令与绑定流量；所有权强制使用当前会话用户，管理员不绕过。
- **Added：私有 HTTP 网关**（R-35）。HTTP 映射默认仅所有者可访问：子域跳转根域 `/authorize?mapping&return`，校验所有者与全量认证后签发一次性 code（默认 60 秒），子域 `/__puretun/callback` 原子消费并设置 host-only 网关 cookie；每次请求校验映射启停、用户有效与根会话未撤销。授权/回调响应禁止缓存并限制 Referrer，回跳仅允许站内相对路径。
- **Added：匿名访问控制**。映射可切换允许匿名；匿名请求标记为匿名业务连接，切回私有时立即关闭既有匿名 HTTP/SSE/WebSocket 流，新请求重新授权。停用映射关闭全部业务连接，启用但离线返回明确 503。
- **Added：凭据隔离**。代理前后剥离 `puretun_*` / `__Host-puretun_*` 保留 cookie 与 `X-Puretun-*` 内部头；用户服务无法覆盖网关 cookie。
- **Changed：配置与数据**。新增 `web.gateway_ttl`（2h）与 `web.gateway_code_ttl`（1m）；迁移 004 建立 `gateway_codes`（code 摘要、映射/用户/根会话/回跳绑定、过期与一次性消费）。
- **Fixed：跳转端口**。授权与回调跳转保留请求 Host 的非标准端口，开发或非 80/443 部署不再丢失端口。
- **Docs**：TAD §7.2/§7.3、§4 迁移与配置；OPERATIONS 映射页面与私有/匿名流程；AGENTS 基线/结构/网关约束；CODING_PLAN M12 验证记录；README、CHANGELOG 同步。

### 影响面

- 新增 `internal/api/mappings.go`、`internal/gateway/privacy.go`、迁移 004、`frontend/src/views/MappingsView.vue`。
- 修改 `internal/{api,gateway,service,session,repository,sshd,proxy/http}`、`internal/config`、`cmd/puretun/cmd/serve.go`、`cmd/puretun/config.default.yaml`、`.env.example`、`frontend` 路由/导航/API 类型。
- HTTP 映射默认私有，旧匿名访问需要显式开启；子域网关 cookie 与根域会话独立，根会话撤销或映射停用后立即失效。

## [2026-12-12] M11 Web 骨架、身份与个人中心

### 动机

M10 只有 CLI 与 SSH 能力，没有浏览器入口与 Web 身份体系；按 PRD R-23、R-26、R-31–R-34、R-40、R-43–R-44、R-52 交付 Web 骨架、初始化、登录、TOTP、再认证与个人中心，为 M12/M13 的映射与管理页面打底。

### 变更清单

- **Added：Vue 前端**。`frontend/` 使用 Vue 3 + TypeScript + Vite + Tailwind，shadcn-vue 组件约定（cva/clsx/tailwind-merge/reka-ui/lucide），路由级分包；初始化、登录/两步验证、面板、个人中心与 404 页面。
- **Added：四级静态来源**。`--web-dev[=URL]` > `--web-dir` > 工作目录 `web/` > 内嵌 `internal/web/dist`，缺失正式构建时使用受版本管理的占位壳；开发代理转发非后端路径（含 HMR WebSocket），`/api`、`/ws`、`/webhooks`、`/health` 由后端处理；SPA 回退只接管 HTML 导航，缺失静态资源 404。
- **Added：初始化**。无管理员时启动或 `puretun setup-token` 签发一次性令牌（仅控制台/本机 socket），`/setup` 事务内校验“无管理员”并消费令牌；并发仅允许一次成功，支持过期。
- **Added：Web 身份**（R-31–R-34）。Argon2id 登录、可撤销 `web_sessions`（token 摘要、设备、到期、认证级别）、登录/TOTP/再认证/初始化频控、CSRF 双提交与 Origin 校验、会话轮换与撤销。
- **Added：TOTP 与恢复码**（R-32）。30 秒/6 位 HMAC-SHA1、时间步原子推进防重放、10 个一次性恢复码、绑定/关闭/重生成；种子以 APP_SECRET_KEY 派生密钥加密并按用户绑定 AAD。
- **Added：个人中心**（R-33）。改密（撤销其他设备）、具名公钥管理、设备会话列表与撤销、再认证窗口、配额与有效期展示。
- **Added：最后管理员保护与救援**。停用/过期/降级/删除最后有效管理员返回 forbidden；`puretun account reset-totp` 与 `puretun setup-token` 提供本机救援。
- **Changed：配置**。新增 `web.session_ttl`（12h）、`web.reauth_ttl`（5m）、`web.setup_token_ttl`（30m）；`serve` 增加 `--web-dev`、`--web-dir`。
- **Changed：数据模型**。迁移 003 增加用户 TOTP 列与 `web_sessions`、`totp_recovery_codes`、`setup_tokens`。
- **Docs**：TAD 回写 Web API/认证/静态来源约定；OPERATIONS 增加控制台、TOTP、救援与前端开发流程；AGENTS 更新命令、结构与约束；CODING_PLAN 标记 M11 完成并记录验证。

### 影响面

- 新增 `frontend/`、`internal/api/`、`internal/gateway/`、`internal/web/`、`internal/auth/{totp,tokens}.go`、`internal/model/web.go`、迁移 003、`cmd/puretun/cmd/setup.go`。
- 修改 `cmd/puretun/cmd/{serve,account}.go`、`internal/{admin,config,model,repository,service}`、`Makefile`、`.gitignore`、`cmd/puretun/config.default.yaml`、`.env.example`。
- 首次访问根域需要完成 `/setup`；未构建前端时显示开发占位页。Windows/macOS 之外的 HTTPS cookie 行为需在具备证书的环境复测。

## [2026-12-12] M10 多用户多连接、具名公钥与持久映射

### 动机

M9 之后仍是一账号一连接、无持久映射、无公钥认证，账号独占与固定子域挂在用户上，无法支撑后续 Web 面板与在线保存。按 PRD R-01–R-05、R-07–R-10、R-19–R-21、R-24–R-25、R-28–R-30、R-34 落地 M10。

### 变更清单

- **Added：多用户多连接**（R-02/R-24）。`Registry` 改为 `byUser` 多连接索引，连接配额来自 `account_defaults.max_connections` 或用户覆盖，注册时原子校验；删除一账号一连接限制。
- **Added：具名 SSH 公钥认证**（R-34）。新增 `ssh_keys` 表与 `account key add/list/remove`，`PublicKeyCallback` 按 SHA256 指纹校验启用用户与启用的公钥；口令认证保持可用。
- **Added：持久映射**（R-19/R-20/R-28/R-30）。新增 `mappings` 表（协议、声明目标、enabled/anonymous、子域、公网 TCP 模式/固定端口、revision），子域与固定端口由部分唯一索引预约；`mapping add/list/show/update/enable/disable/remove` 与 `account set-quota`。
- **Added：命名映射协议**（R-01/R-03/R-04/R-05）。`tcpip-forward` 的 BindAddr 使用 `mp-<映射ID>` 且必须 `BindPort=0`；HTTP 回复 80/443，公网 TCP 回复预约或池端口，SSH/VNC/RDP Web-only 回复 `tcp_pool.web_only_range` 逻辑端口且不建公网监听；未知 `mp-*` 直接拒绝。删除 BindPort 命中 HTTP 监听的歧义分流。
- **Added：映射开关与在线维护**（R-29）。绑定跟踪承载业务连接，停用即关闭现有 HTTP/TCP 流并由网关返回 503，保留 SSH 连接与绑定；HTTP 子域可在线改名；协议/固定端口/声明目标变化关闭旧绑定并返回 `restart_required` 提示。
- **Added：在线保存临时隧道**。`mapping save` 沿用在线的子域/端口把临时绑定接管为持久映射。
- **Changed：数据模型**。迁移 002 把 `users.account` 改为 `username`、删除用户级 `fixed_subdomain`、新增配额列；`FixedSubdomain` 字段与 `account set-subdomain` 命令移除，子域归映射。
- **Changed：CLI/管理接口**。`account` 命令补齐配额与公钥；新增 `mapping` 命令组；admin API 新增 `/api/accounts/{user}/keys` 与 `/api/mappings*`，会话/统计视图改为用户名与映射信息。
- **Docs**：TAD 回写配置键、表结构约束、命名映射与逻辑端口规则、§6 生命周期；OPERATIONS 增加映射/公钥命令与真实命令示例；CODING_PLAN 标记 M10 完成并记录验证；README/AGENTS 更新基线。

### 影响面

- `internal/database/migrations/002_mappings.sql`（新增）、`internal/model/{user,mapping}.go`、`internal/repository/repository.go`、`internal/service/service.go`、`internal/session/{types,registry}.go`、`internal/sshd/{server,handle}.go`、`internal/proxy/http/router.go`、`internal/admin/handler.go`、`cmd/puretun/cmd/{serve,account,mapping,session,root}.go`、`cmd/puretun/config.default.yaml`、`.env.example`。
- 升级需执行迁移 002，旧库的 users 数据保留；用户级固定子域不迁移，需要在映射中重新预约。
- 客户端命令改为 `ssh -T -p <port> -R mp-<id>:0:<host>:<port> <username>@<root>`；协议或公网端口变化后需重新执行。

## [2026-12-12] M9 配置分层、SQLite 与业务服务

### 动机

为后续持久映射和 Web 管理提供单一业务存储、可追踪的配置来源与一致性恢复流程。关联 R-16–R-18、R-22、R-26、R-40、R-50–R-52。

### 变更清单

- **Added**：引入纯 Go SQLite、有校验的事务迁移和进程锁。增加设置版本、期望/生效值、在线备份、离线恢复和配置修复命令。
- **Added**：`APP_SECRET_KEY` 校验、版本化 AES-GCM 凭据存储和离线事务轮换；设置视图不返回密钥与凭据。
- **Changed**：账号迁入 SQLite，使用 Argon2id；管理 socket 与 SSH 鉴权共用业务服务。统一默认模板及环境变量，更新 Docker、Compose 和 systemd 部署配置。
- **Removed**：空账号开放模式、YAML 用户及业务写回、旧管理配置与重复监听覆盖参数。旧 YAML 不自动导入。密码重置改用标准输入或随机生成。

### 影响面

首次部署必须配置密钥并通过本地 CLI 创建账号。默认连接时长与账号默认有效期可按生效状态热更新，其他业务设置保存后重启应用。恢复及升级步骤见 [OPERATIONS](OPERATIONS.md)。M10 已在其基础上完成，见上一条。

## [2026-12-12] 文档一致性复核与开发交接补充

### 动机

逐项核对原始 Web 需求与资源评估结论，补足跨文档的实施边界及可独立指派的交接说明。

### 变更清单

- **Fixed**。补全 CLI 能力到 Web 的逐项对应，明确固定子域归属映射，加入版本信息，补充目标修改后的客户端重建及收回匿名访问时终止既有业务流的语义。关联 R-03、R-11–R-15、R-19、R-35。
- **Changed**。明确配置工作目录、开发代理与生产部署边界、整套前端来源选择及 PWA 平台验收，补充 RDP 服务端可信边界。关联 R-42–R-44、R-47、R-50–R-52。
- **Added**。编码计划增加阶段依赖、R-01–R-52 覆盖表、待实施锁定事项和参考资料入口。同步 AGENTS、README、OPERATIONS 与 ASSETS 的交接指引。

### 影响面

本次仅调整文档。远程资源体积与预压缩内嵌结论保持一致，M9–M16 均待开发，原型与最终构建验证按对应阶段执行。

## [2026-12-12] Web 应用升级方案与远程资源评估成文

### 动机

根据用户确认的升级方向，将多用户 Web 管理、在线远程访问、SQLite 配置及单端口 Web/PWA 交付形成可实施、可验收的文档。

### 变更清单

- **Added**。新增 `docs/ASSETS.md`，记录本机固定提交的 ghostty-web、noVNC、IronRDP 资源体积、复测口径及预压缩内嵌/可选镜像方案。
- **Changed**。PRD 整理为 R-01–R-52 目标需求，TAD 明确配置、身份、持久映射、HTTP 网关及远程协议架构，CODING_PLAN 增加 M9–M16 与验收项。
- **Changed**。同步 AGENTS 文档地图与目标约束，README 和 OPERATIONS 标明当前实现范围。关联需求为 PRD R-01–R-52。

### 影响面

本次仅修改 Markdown 文档。开发进入后续 M9–M16，资源数字来自参考样本，最终构建增量及浏览器行为待实施验证。

## [2026-12-12] session 请求按拒绝语义落地：pty-req / exec 拒绝，仅接受空 shell

### 动机

PRD §4、TAD §4.1/§8、CODING_PLAN M2 都声明"拒绝交互式请求"，但 `internal/sshd` 实际对所有 session 请求一律 `Reply(true)`（包含 `pty-req` / `exec` / `shell`），文档与行为不符；开发期直接按"拒绝"语义落地，不保留旧行为。

### 变更清单

- **Change：`serveSessionRequests`**：从 `serveChannels` 中抽出 session 请求处理，只有 `shell` 回成功（不提供 I/O，仅让 `ssh -R` 客户端保持连接并接收 stderr 回显，R-21），`pty-req` / `exec` 等一律拒绝。
- **Change：测试**：新增 `TestSessionRequestPolicy`，断言 `pty-req` / `exec` 被拒绝、`shell` 被接受。
- **Docs**：PRD（R-21、§4 非功能需求）、TAD（§4.1 第 6 条、§8 安全边界）、CODING_PLAN（M2）、OPERATIONS（`-T` 建议与提示说明）、README、AGENTS.md（实现约束）同步。

### 影响面

- `internal/sshd/handle.go`：新增 `serveSessionRequests`，`serveChannels` 改为调用它。
- `internal/sshd/doc.go`、`internal/sshd/sshd_test.go`。
- 行为变化：`ssh host <命令>` 收到 `exec request failed on channel 0` 并退出；交互终端（默认 `REQUEST_TTY_AUTO`）提示 `PTY allocation request failed on channel 0` 但隧道不受影响；显式 `-t` / `-tt` 会让客户端把 pty 失败视为致命错误并退出，需改用 `-T`（保留回显）或 `-N`（纯隧道）。
- 文档：`docs/PRD.md`、`docs/TAD.md`、`docs/CODING_PLAN.md`、`docs/OPERATIONS.md`、`README.md`、`AGENTS.md`。

## [2026-12-12] 规则文件 CLAUDE.md 整理并更名为 AGENTS.md

### 动机

`CLAUDE.md` 同时承载协作规则、架构蓝图、开发命令与目录结构，架构部分与 `docs/TAD.md` 大段重复且逐渐失真（端口默认值、`FixedPort` 等旧命名）；文件名也限制了其他编码 Agent（Codex / DSH）复用。

### 变更清单

- **Chore：`CLAUDE.md` → `AGENTS.md`**：重写为纯"工作规则"文档（速览 / 文档地图 / 更新决策 / 变更日志 / 开发命令 / 目录结构 / 实现约束 / 提交前检查），通用协作准则改为继承全局 `~/.agents/AGENTS.md`。
- **Change：去重**：架构蓝图、数据结构、关键流程以链接指向 `docs/TAD.md`，仅保留 3 条子系统速览，避免双份正文分裂。
- **Fix：纠正文档失真**：默认监听改为实际值（SSH `:42222`、TCP 池 `[40000, 42222]`），补充 `--root-domain` / `--admin-socket` flag，去掉不存在的"环境变量注入"，更新仓库结构树与依赖清单（Go 1.25、`log/slog`）。
- **Fix：`docs/TAD.md`**：§10 默认值表更正为代码实际默认值并补齐两个 flag；加载流程去掉不存在的 env 步骤；§8 `FixedPort` 改为 `AllowedPorts`。
- **Fix：`docs/CODING_PLAN.md`**：3 处"回写 `CLAUDE.md`"改为 `AGENTS.md`。

### 影响面

- `CLAUDE.md` → `AGENTS.md`（重命名 + 重写），`docs/TAD.md`（§8/§10），`docs/CODING_PLAN.md`。
- 无代码与配置变更，运行行为不受影响。

## [2026-08-22] account 支持改密码 + 完整操作手册

### 动机

账号密码此前只能在创建时生成一次，无法修改；同时缺少一份面向使用者的完整操作手册。

### 变更清单

- **Feature：`account set-password`**：新增 `set-password <account> [--password <明文>]` 子命令，`--password` 省略时自动生成并打印一次；admin `PATCH /api/accounts/{account}` 增加 `value_hash` 字段支持。
- **Docs：新增 `docs/OPERATIONS.md`**：覆盖配置字段、全部子命令与参数、客户端 OpenSSH 使用示例；README / CLAUDE.md 文档体系同步挂链。

### 影响面

- `cmd/puretun/cmd/account.go`：新增 `accountSetPasswordCmd`。
- `internal/admin/handler.go`：PATCH 支持 `value_hash`。
- `docs/OPERATIONS.md`（新增）、`README.md`、`CLAUDE.md`。

## [2026-08-22] 配置文件解析与默认值修正

### 动机

修正配置文件自动发现路径与两处默认值：`init` 生成的默认配置里 `egress.enabled` 应为 `true`（而非 `null`）、`ratelimit.enabled` 默认应为 `true`（而非 `false`），同时让 `serve` 未指定 `-c` 时按约定路径回退查找配置。

### 变更清单

- **Change：`serve` 配置文件自动发现**：`-c/--config` 未指定时，先找二进制所在目录的 `puretun.yaml`，不存在则回退 `/tmp/puretun.yaml`；显式指定则原样使用（新增 `resolveConfigPath`）。
- **Change：`ratelimit.enabled` 改为 `*bool`**：nil 视为默认开启，`ApplyDefaults` 物化为 `true`，新增 `RateLimit.IsEnabled()`；显式 `false` 仍可关闭频控。
- **Change：`egress.enabled` 默认物化为 `true`**：`ApplyDefaults` 在 nil 时填充 `true`，`init` 生成配置不再输出 `null`。

### 影响面

- `internal/config/config.go`：`RateLimit.Enabled` 类型变更 + `IsEnabled` + 默认值物化。
- `cmd/puretun/cmd/serve.go`：`resolveConfigPath`、`-c` 默认值改为空、`limiter` 改用 `IsEnabled()`。

## [2026-08-22] 新增 ssh -D 动态转发（SOCKS 出站代理）

### 动机

补齐与 `-R`（反向隧道）相对的另一方向：让客户端通过 `ssh -D [bind:]port` 在本地起 SOCKS5 代理，借 PureTun 服务器出口 IP 访问网络。所有处理在服务端完成，仍保持零客户端。

### 变更清单

- **Feature：`direct-tcpip` 出站代理**：`serveChannels` 新增 `direct-tcpip` 分支，解析 RFC 4254 §7.2 payload 后 `net.DialTimeout` 连接目标并复用 `tcpproxy.Forward` 双向桥接（half-close）。
- **Feature：`egress` 配置块**：`egress.enabled`（`*bool`，nil=默认开启）、`egress.dial_timeout`（默认 10s）、`egress.deny_cidrs`（可选目标 CIDR 拒绝，空=不限制）；`Validate` 校验 CIDR 与负超时，`Config.DenyPrefixes()` 解析前缀。
- **Feature：egress 可见可统计**：`session` 新增 `TunnelEgress` 类型；每条 SSH 连接懒创建一条聚合 `egress` TunnelBinding，`-D` 流量计入其 `BytesIn/Out`，`session show` / `stats` 可见。egress 不占端口/子域，无索引冲突。
- **Change：`Options` 扩展**：`sshd.Options` 新增 `EgressEnabled` / `EgressDialTimeout` / `EgressDenyPrefixes`，`serve` 装配时由 `cfg.Egress` 传入。

### 影响面

- `internal/config/config.go`：`EgressConfig` + `IsEnabled` + `DenyPrefixes` + 默认值与校验。
- `internal/session/types.go`：`TunnelEgress` 常量与 `String()`。
- `internal/sshd/handle.go`：`handleDirectTCPIP`、`getEgressBinding`、`egressDenied` 等；`serveChannels` 分发。
- `internal/sshd/server.go`：`Options` 字段扩展。
- `cmd/puretun/cmd/serve.go`：装配 egress 配置。
- `configs/puretun.yaml`、`README.md`、`docs/PRD.md`、`docs/TAD.md`：同步。

## [2026-06-05] forwarded-tcpip 路由修复、init 子命令、无配置启动

### 动机

修复 OpenSSH 客户端建立反向隧道时收到 "administratively prohibited" 拒绝的根本原因，同时补充开发体验改进（init 命令、无配置启动、Linux 构建目标）及账号模型扩展。

### 变更清单

- **Fix（关键）：HTTP/TCP forwarded-tcpip ConnectedAddr 填写客户端原始 BindAddr**：原实现硬编码 `ConnectedAddr = "0.0.0.0"`，导致 OpenSSH 服务端侧拒绝反向连接（"administratively prohibited"）。修复为使用客户端发送的实际 BindAddr，与 RFC 4254 §7.2 对齐。
- **Feature：`puretun init [path]` 子命令**：生成默认配置文件到指定路径（默认 `configs/puretun.yaml`）；文件已存在时自动备份为 `<path>.bak.<timestamp>`，不覆盖用户配置。
- **Feature：无配置文件直接启动**：`config.Load` 在目标文件不存在时 fallback 内置默认值，`serve` 不再因缺少配置文件而退出，方便快速体验与 CI 环境。
- **Change：默认值调整**：`domain.root` 默认值改为 `tunnel.example.com`；SSH 默认监听地址改为 `:42222`；TCP 端口池默认区间改为 `[40000, 42222]`，避免与常用端口冲突。
- **Feature：Makefile `build-linux` 目标**：`GOOS=linux GOARCH=amd64 CGO_ENABLED=0` 静态编译并 strip，方便在 macOS 开发机交叉编译部署到 Linux 服务器。
- **Feature：`startHTTP` 补充启动成功日志**：HTTP 监听器就绪后输出 `"HTTP server listening on <addr>"`，方便确认服务启动状态。
- **Feature：`account` 子命令扩展**：新增 `add / list / revoke / set-duration / set-expiry / set-port / set-subdomain` 完整子命令集；`set-port` 接受逗号分隔多端口；`set-expiry` 设置账号级有效期。
- **Feature：账号有效期（expiry）与 `account_defaults.default_expiry`**：`AccountEntry.Expiry duration` + `CreatedAt time.Time`；YAML 新增 `account_defaults.default_expiry` 全局默认值；`IsExpired()` 在鉴权时校验。
- **Feature：空 accounts 配置 = 开放模式**：`accounts` 列表为空时任意用户名/密码均可登录，方便本地开发测试；生产环境应显式配置账号。
- **Fix：`auth` 与 `byName` 分离，空密码不再绕过认证**：`AccountAuth`（鉴权入口，含 enabled / hash 非空 / 到期校验）与 `AccountByName`（内部查找）分离，防止 `value_hash` 为空的账号被任意密码通过。

### 影响面

- `internal/config/loader.go`：文件不存在时返回默认值而非错误；默认值更新。
- `internal/config/config.go`：`AccountDefaults.DefaultExpiry`；开放模式逻辑。
- `internal/config/config_test.go`：补充无文件启动、默认值测试用例。
- `internal/sshd/handle.go`：`forwarded-tcpip` ConnectedAddr 修复；`startHTTP` 日志。
- `cmd/puretun/cmd/init.go`：新文件，`init` 子命令实现。
- `cmd/puretun/cmd/serve.go`：无配置文件容错；`startHTTP` 日志行。
- `Makefile`：`build-linux` 目标新增。
- `configs/puretun.yaml`：默认值同步更新。

## [2026-06-04] 鉴权重构、账号模型升级与 UX 修正

### 动机

M2–M7 实现过程中发现若干安全缺陷、竞态条件和用户体验问题，本次统一修复并升级账号数据模型。

### 变更清单

- **Fix：空密码绕过鉴权**：将 `AccountLookup`（单一函数）拆分为 `AccountAuth`（鉴权用，含 enabled / hash 非空 / 到期校验）+ `AccountByName`（内部查找用），防止空 hash 账号被任意密码通过。
- **Fix：stderr 回显竞态**：为 pending 队列加 mutex 保护，避免多隧道并发写 session channel 时的数据竞争。
- **Fix：PTY 分配告警**：改为接受 `pty-req`（不分配真实 TTY），消除 OpenSSH 客户端的 "PTY allocation request failed" 警告。
- **Fix：Ctrl+C 终止 SSH 会话**：session channel 的 stdin goroutine 监听 0x03 字节，触发时主动关闭整条 SSH 连接，使交互模式下 Ctrl+C 行为符合预期。
- **Feature：BindAddr 语义扩展（HTTP 模式检测）**：`tcpip-forward` 的 `BindAddr` 字段值为 `"http"` 或 `"https"` 时触发 HTTP 模式（对应 `ssh -R http:0:localhost:8080` / `ssh -R https:0:...` 语法），取代原来依赖 BindPort 数值的判断。
- **Feature：URL scheme 跟随 BindAddr**：HTTP 隧道建立时，回显 URL 的 scheme 由 BindAddr 决定（`http://` vs `https://`）。
- **Feature：BindPort=0 回显实际端口**：TCP 模式下 `BindPort=0` 时，`tcpip-forward` reply 中携带实际分配的端口号，支持 `-N` 模式下的端口发现。
- **Feature：AllowedPorts 替代 FixedPort**：`AccountEntry.FixedPort int` 改为 `AllowedPorts []int`，支持账号绑定多个允许端口；TCP `BindPort=0` 始终走全局池随机分配，不受 AllowedPorts 约束。
- **Feature：账号到期（Account Expiry）**：`AccountEntry` 新增 `Expiry duration` 与 `CreatedAt time.Time` 字段；鉴权时 `IsExpired()` 检查 `CreatedAt + Expiry < now`（`Expiry=0` 永不过期）。
- **Feature：account_defaults.default_expiry 配置**：YAML 新增 `account_defaults` 块，`default_expiry` 为账号级到期的全局默认值。
- **Feature：CLI 新增 `account set-port`（多端口）与 `account set-expiry`**：`set-port` 接受逗号分隔的端口列表，`set-expiry` 设置账号到期时长。
- **Change：CLI 命名从 `token` 改为 `account`**：`puretun token *` 全部重命名为 `puretun account *`，语义更准确。
- **Change：TCP BindPort=0 始终全局池随机**：不再从 AllowedPorts 中取固定端口，保持动态分配的可预期性。

### 影响面

- `internal/session`：`AccountEntry` 字段变更，`AccountAuth` / `AccountByName` 分离，`IsExpired` 新增。
- `internal/sshd`：handle.go 鉴权路径、HTTP 模式判定逻辑、pty-req 处理、stdin Ctrl+C 监听、reply 端口回填。
- `internal/config`：`AccountDefaults` 新增，YAML schema 更新，`account_defaults.default_expiry` 字段。
- `cmd/puretun/cmd`：`token.go` → `account.go`，新增 `set-expiry` 子命令。
- `configs/puretun.yaml`：示例配置同步更新（`account_defaults`、`allowed_ports`、`expiry`）。
- `CLAUDE.md`：架构蓝图三大子系统、关键约束、CLI 清单同步更新。

## [2026-06-03] 初始化项目骨架与协作规则

- 新建 `CLAUDE.md`，沉淀项目目标、架构蓝图、协作规则。
- 新建本件，确立变更记录规范。
- 影响面：暂无代码，仅文档奠基。

## [2026-06-03] 隧道分流与时长策略细化

- HTTP / TCP 判定改为：`BindPort ∈ {80, 443, 8080, 8443}` → HTTP，其他 → TCP；二级域名随机分配。
- 引入 HTTPS 证书绑定（443 监听 + 配置加载，预留 SNI 与热加载位）。
- 引入隧道默认服务时长机制：到期自动断连；管理 API 支持按 token 覆盖时长，按会话续期 / 提前断开。
- 影响面：架构蓝图章节、后续 sshd / proxy / session / admin 模块的接口设计需对齐。

## [2026-06-03] 管理面改为 CLI 优先 + YAML 单文件存储

- 管理通道首选 **CLI 子命令**（Unix socket RPC），HTTP API 作为可选辅助默认关闭。
- 配置统一落在**单个 YAML 文件**，不引入数据库；token 数量小、独占连接，文件级原子写 + 进程内 mutex 即可。
- 新增 `docs/PRD.md`、`docs/TAD.md`、`docs/CODING_PLAN.md` 三份设计文档；本文件与 `CLAUDE.md` 同步更新。
- 影响面：`internal/admin`、`internal/config` 的接口契约确立；后续编码按 CODING_PLAN 里程碑推进。

## [2026-06-03] Token 支持固定子域 / 固定端口

- 新增需求 R-19、R-20：管理员可为 token 预绑定固定二级域名或固定 TCP 端口。
- `Token` 结构新增 `FixedSubdomain` 与 `FixedPort` 字段；连接时优先于动态分配。
- CLI 增补 `token set-subdomain / set-port / clear-subdomain / clear-port` 四条子命令。
- 校验规则：`FixedPort` 必须落在 `tcp_pool.range` 区间内且不在 HTTP 集合；冲突或被占用则拒绝建立隧道。
- 影响面：`internal/session`、`internal/proxy/{http,tcp}`、`internal/admin` 接口对齐；YAML 示例同步更新。

## [2026-06-03] 客户端回显分配信息

- 新增需求 R-21：隧道建立后，客户端终端可见分配的 URL / 端口。
- 实现方案：服务端接受 session channel → 通过 extended data (stderr) 输出；拒绝 exec / shell / pty 但不关闭 channel（连接挂起）。
- 使用 `-N` 时无 session channel，信息仅记录在服务端日志（标准 SSH 协议限制）。
- 影响面：`internal/sshd` 新增 session channel 处理逻辑，需在 M2 里程碑中实现。

## [2026-06-03] M0：项目骨架初始化

- `go mod init github.com/jenvan/puretun`，引入 `golang.org/x/crypto/ssh`、`gopkg.in/yaml.v3`、`spf13/cobra`。
- 建立目录树：`cmd/puretun`、`internal/{config,sshd,proxy/http,proxy/tcp,session,admin,util}`、`configs/`。
- 主入口 `cmd/puretun/main.go` + cobra 根命令；`serve / version / token / session` 子命令骨架就绪（仅占位输出）。
- `Makefile` 提供 `build / test / vet / run / clean`；`configs/puretun.yaml` 占位示例；`.gitignore` 屏蔽构建产物与 `.omc` 运行时。
- 验收：`go build ./...`、`go vet ./...` 通过；`puretun version` 与 `puretun serve --help` 正常输出。
- 影响面：仅项目骨架，无业务逻辑。下一步进入 M1（配置与 token 模型）。

## [2026-06-03] 启动参数化与鉴权频控

- 新增需求 R-22：`serve` 接受 `--ssh-listen / --http-listen / --https-listen / --tcp-port-min / --tcp-port-max` CLI flag，覆盖 YAML 同名字段。
- 新增需求 R-23：SSH 鉴权前置滑动窗口频控；YAML 新增 `ratelimit.{enabled,window,max_attempts,ban_duration}` 配置块。
- 新增 `internal/util/ratelimit` 子包（M2 与 sshd 同步落地）。
- 影响面：`internal/config` 加载链需加入 CLI 覆盖与频控字段；`internal/sshd` 的 `PasswordCallback` 需先经过频控判断。

## [2026-06-03] CCG 评审收敛 P0 决策

经 Codex + Gemini 双视角评审，固化以下架构决策（解决文档自相矛盾、协议合规性问题）：

- **HTTPS 模型锁定**：服务端 TLS 终止 → 客户端明文 HTTP（与 ngrok 一致）。80/443 共用 L7 反代（`httputil.ReverseProxy` + 自定义 `DialContext` 走 SSH 通道），WebSocket / SSE / HTTP/2 over TLS 自动透传。客户端无需自带证书。R-06 表述同步修订。
- **新增需求 R-24（多隧道单连接）**：单条 SSH 连接支持多个 `tcpip-forward`。数据结构由 `Session` 拆为 `ConnSession`（连接级）+ `TunnelBinding`（隧道级），定时器与 token 独占作用于 `ConnSession`，监听器与流量计数挂在 `TunnelBinding`。
- **R-02 鉴权方案锁定（方案 B）**：token 写在 SSH username 位置（`<token>@host`），密码任意；服务端 `PublicKeyCallback` 强制失败回退 password、`PasswordCallback` 从 `conn.User()` 取 token 校验。零交互一行命令。
- **R-03 端口集合语义修订**：HTTP 集合改名 `http_ports`（YAML 可配，默认 `{80,443,8080,8443}`），仅作分流判定 + TCP 自动分配排除项；token 固定端口允许显式落入该集合。
- **非 0 `BindPort` 拒绝策略**：客户端 `BindPort != 0` 仅在与 token `FixedPort` 完全匹配时接受，避免静默重映射。
- **安全收敛**：握手超时、并发握手上限、全局连接上限等 pre-auth 防护；token 落盘存 argon2id hash；管理面 token 独立于业务 token；`ConnSession.Close()` 必须 CAS 幂等。
- **测试缺口补全**：CODING_PLAN 新增协议边界用例（多 `-R`、`-N` 模式差异、non-0 BindPort 拒绝、revoke 时在线 kick、half-close、reload 并发）与 HTTP 路径专项（Host 归一化、SNI/Host 不一致、Upgrade / SSE）。
- **热加载行为矩阵**：TAD §11 列出 token revoke / fixed 字段变更 / 端口池缩容 / 证书替换失败的处理路径。
- 影响面：PRD（R-02/03/06 修订，新增 R-24，示例命令调整）、TAD（§3 数据结构 / §4 流程 / §5 配置示例 / §8 安全 / §11 风险）、CLAUDE.md（架构蓝图三大子系统）、CODING_PLAN（测试策略）。

## [2026-06-03] M1：配置加载、Token 模型与频控落地

- `internal/util/subdomain`：6-8 位无歧义子域生成，碰撞重试 5 次，独立单测覆盖字符集与重试。
- `internal/util/ratelimit`：滑动窗口 + 封禁表 + 后台 GC；可注入 clock 便于测试；单测覆盖窗口、封禁、滑过、IP 隔离。
- `internal/session`：`Token` / `TunnelBinding` / `ConnSession` 数据结构 + `Registry` 四索引；`Remove` 通过 CAS 保证幂等；`SetConnCloser` 用 `atomic.Pointer` 避免 race；单测覆盖 token 独占、子域 / 端口冲突、索引清理、到期回调。
- `internal/config`：YAML schema、`ApplyDefaults`、`Validate`、原子写（tmp + rename + 进程内 mutex）；CLI flag `Override` 在加载链中介于 YAML 与 Validate 之间；单测覆盖默认值、CLI 覆盖优先级、字段校验、保存往返、`IsHTTPPort`。
- `cmd/puretun/cmd/serve.go`：接入 `--ssh-listen / --http-listen / --https-listen / --tcp-port-min / --tcp-port-max`；`puretun serve -c configs/puretun.yaml --ssh-listen :2222 --tcp-port-min 30000 --tcp-port-max 40000` 验证 CLI 覆盖生效。
- `configs/puretun.yaml`：补 `domain.root` 与 `admin` 块以满足校验，使默认配置可加载。
- 验收：`go build ./...`、`go vet ./...`、`go test -race ./...` 全绿（4 个 ok 包）。
- 影响面：进入 M2，可基于 `config + session + ratelimit` 落 SSH 接入层。

## [2026-06-03] M2：SSH 接入层落地

- `internal/sshd/hostkey.go`：首次启动自动生成 ed25519 host key（0600），后续启动加载。
- `internal/sshd/server.go`：`NewServer` + `PasswordCallback`（忽略 password，从 `conn.User()` 取 token 校验）+ 频控前置（按来源 IP）+ `PublicKeyCallback` 强制返回失败 → 客户端回退 password。握手超时 10s。
- `internal/sshd/handle.go`：握手后创建 `ConnSession` 注册到 Registry → 解析 `tcpip-forward`（按 `http_ports` 分流，日志打印，M3/M4 后再真正分配）→ 接受 session channel（stderr 回显），拒绝 exec/shell/pty → 连接断开时 `Registry.Remove` 幂等清理。
- `cmd/puretun/cmd/serve.go`：接入 sshd 完整链路（HostKey / Registry / Limiter / TokenLookup），监听 SIGINT/SIGTERM 优雅退出。
- `config.HostKey` 字段新增，默认 `./puretun_host_ed25519`，`ApplyDefaults` 自动填充。
- `go get github.com/google/uuid`（用于生成 ConnSession ID）。
- 集成测试 5 项（真实 in-process SSH 握手）：有效 token 鉴权 / 无效 token 拒绝 / token 独占（第二次拒绝）/ IP 频控封禁 / tcpip-forward stderr 回显。
- 验收：`go build ./...`、`go vet ./...`、`go test -race ./...` 全绿（5 包 ok）。
- 影响面：M4 接入 HTTP/HTTPS 反代；`channelConn` 与 `tcpproxy.Forward` 在 HTTP 路径会被 `httputil.ReverseProxy` 间接复用。

## [2026-06-03] M4：HTTP/HTTPS L7 反向代理落地

- `internal/proxy/tcp/forward.go`：`channelConn` 升格为导出类型 `ChannelConn`，HTTP 与 TCP 路径共用同一套适配层。
- `internal/proxy/http`：`Router` 维护 subdomain → DialFunc 路由表；`httputil.ReverseProxy` 自定义 `Transport.DialContext` 走 SSH forwarded-tcpip；Host 归一化（去端口、转小写、取首标签）；`ServeHTTP` 路由到对应 DialFunc，子域不存在时返回 404。
- `internal/sshd/handle.go`：HTTP 路径 `allocateHTTP` 真实分配子域（随机或 token 固定）→ 注册 Router → binding 关闭时 Remove → stderr 回显 `HTTP tunnel: https://<sub>.<root>`。
- `internal/sshd/server.go`：`Options` 新增 `HTTPRouter *httpproxy.Router` 与 `SubdomainLength int`。
- `cmd/puretun/cmd/serve.go`：实例化 `httpproxy.Router`，启动 `http.Server` 监听 80（443 / TLS 留 M5）。
- 集成测试 5 项（proxy/http）：基础 GET / Host 归一化 / 404 / Remove / WebSocket 升级头透传。sshd `TestTcpipForwardEcho` 同步更新：HTTP 模式现在回 success 并输出 URL。
- 验收：`go build ./...`、`go vet ./...`、`go test -race ./...` 全绿（6 包 ok）。
- 影响面：M5 接入 HTTPS（443 TLS 终止），复用 Router 和 `ChannelConn`。

## [2026-06-03] M5：HTTPS / TLS 热加载落地

- `internal/proxy/http/tls.go`：`CertManager` 持有 `atomic.Pointer[[]*tls.Certificate]`，`Reload` 原子替换证书集合（任一失败整体不更新）；`GetCertificate` 按 SNI 精确匹配，无匹配回退第一个；`TLSConfig` 启用 h2 + http/1.1。
- `cmd/puretun/cmd/serve.go`：若 `tls.certs` 非空或 `listen.https` 有值则启动 TLS 监听器（`tls.Listen` + `certMgr.TLSConfig()`），与 80 复用同一 `Router`；`cert reload` 由 admin 路径后续接入。
- `cmd/puretun/cmd/tls.go`：小函数封装 `tls.Listen`，保持 serve.go 简洁。
- 集成测试 3 项（proxy/http）：`TestCertManagerReload`（SNI 匹配）/ `TestCertManagerEmpty`（无证书报错）/ `TestHTTPSRoundTrip`（真实 TLS 握手 → HTTP/S 反代 → 后端 echo）。
- 验收：`go build ./...`、`go vet ./...`、`go test -race ./...` 全绿（6 包 ok）。
- 影响面：M6 接入会话生命周期（到期定时器已在 M2 落地，M6 补 extend/shrink CLI 钩子）；M7 落 admin 接口后可暴露 `cert reload` 命令。

## [2026-06-03] M6：会话时长动态调整

- `internal/session/types.go`：`ConnSession.Reschedule(remaining, onExpire)` 在持锁前提下停旧定时器、按 remaining 重设；remaining<=0 表示永不过期。
- `internal/session/registry.go`：`Registry.Extend(connID, delta)` / `Reduce(connID, delta)` / `SetDuration(connID, duration)` / `Kick(connID)` 四个 admin 操作；缩短到 ≤0 直接走 `Remove` 路径立即关闭，永不过期连接的 extend/reduce 保持不变。
- 集成测试 6 项：Extend 推后到期 / Reduce 缩短自动关闭 / SetDuration(0) 永不过期 / Kick 立即关闭并清理索引 / Extend 不存在的 connID / Reduce 钳到 0。
- 验收：`go build ./...`、`go vet ./...`、`go test -race ./...` 全绿（6 包 ok，session 13 项测试 PASS）。
- 影响面：M7 admin RPC 直接调用这四个方法即可。

## [2026-06-03] M7：Admin Unix Socket RPC + CLI 完整实现

- `internal/admin/server.go`：在 Unix socket 上挂 `net/http`，`Start` 创建 socket 并 chmod 0600。
- `internal/admin/client.go`：CLI 侧通过 Unix socket 拨号发 HTTP，支持 Get/Post/Delete/Patch；连接失败时给出有用报错（"无法连接到 daemon"）。
- `internal/admin/handler.go`：Sessions（list/show/kick/extend/reduce）/ Tokens（list/add/revoke/patch）/ Stats / Cert reload，全部 JSON over HTTP；token CRUD 通过 `SaveConfig` 原子写回 YAML；token revoke 同步 kick 在线会话。
- CLI 子命令全部对接：
  - `token list/add/revoke/set-duration/set-subdomain/set-port`
  - `session list/show/kick/extend/shrink`
  - `cert reload`
  - `stats`
  - `--socket` 全局 flag 指定 Unix socket 路径（默认 `/var/run/puretun.sock`）
- `serve.go` 重构：`startHTTP` / `startHTTPS` / `startAdmin` 三个内联函数分离关注点；admin server 与 sshd 并行启动；config 写入通过 `cfgMu` RWMutex 与运行时 lookup 同步。
- 集成测试 8 项（internal/admin）：session list/kick/not-found / token add/revoke / stats / extend / HTTP 端点默认关闭。
- 验收：`go build ./...`、`go vet ./...`、`go test -race ./...` 全绿（7 包 ok）。
- 影响面：M8 补结构化日志增强、systemd/Docker 打包、README。

## [2026-06-03] M8：可观测、打包与文档

- `cmd/puretun/cmd/logger.go`：`buildLogger(level)` 输出 JSON 格式结构化日志，支持 `debug|info|warn|error` 级别。
- `puretun serve --log-level` flag 接入 logger 构建。
- `Dockerfile`：多阶段构建（golang:1.22-alpine → scratch），带 `-ldflags -s -w`，最终镜像仅含二进制 + CA 证书。
- `deploy/puretun.service`：systemd unit，`NoNewPrivileges` + `ProtectSystem=strict` 安全加固，`LimitNOFILE=65536`。
- `README.md`：快速上手、配置字段、CLI 命令表、Docker / systemd 部署、鉴权说明、架构要点。
- 验收：`go build ./...`、`go vet ./...`、`go test -race ./...` 全绿（7 包 ok）；`puretun --help` 输出所有子命令。
- 影响面：核心功能 M0–M7 完整，M8 为部署打磨；后续可接 ACME 自动证书、多实例分布式注册表、argon2id token 签发 CLI。

## [2026-06-03] 配置语义修正：去掉 http_ports，引入 tcp_pool.exclude

- `Config.HTTPPorts` 移除；HTTP 模式判定改为 `BindPort` 命中 `listen.http` 或 `listen.https` 解析端口（与服务端实际监听端口绑定，避免重复声明）。
- `TCPPool.Exclude` 新增：自动分配跳过该列表中的端口；管理员通过 token `FixedPort` 仍可显式占用。
- sshd `Options.HTTPPorts` 由 `cfg.HTTPModePorts()` 计算（仅含 listen.http / listen.https）。
- TCP Pool 排除集 = `mergeExclude(listen 端口, tcp_pool.exclude)`，去重后传入 `tcpproxy.New`。
- PRD R-03/05/20、TAD §4.2 / §5 / §8 / §11、CLAUDE.md、`configs/puretun.yaml`、`config_test.go` 同步修订。
- 验收：`go build ./...`、`go vet ./...`、`go test -race ./...` 全绿。
- 影响面：用户视角 — 配置从「同时声明 listen 端口和 http_ports」简化为「只声明 listen 端口」，语义更直观。

## [2026-06-03] token add 自动生成密码 + sha256 hash 存储

- `token add` 不再需要 `--hash` flag；系统通过 `crypto/rand` 生成 24 字节 base64url 密码（32 字符），打印明文后仅显示一次。
- `ValueHash` 存储 `sha256(明文)` 的 hex 字符串，明文不入磁盘。
- `serve.go` 的 TokenLookup 改为 `sha256(conn.User()) == entry.ValueHash` 比对，与生成逻辑对齐。
- CLI flag 新增：`puretun token add [--note ...] [--duration 2h] [--subdomain alice] [--port 15432]`。
- 影响面：存量手动写入 YAML 的 token（`value_hash` 填明文）需重新用 `token add` 生成；sha256 hash 可用 `echo -n 'plaintext' | sha256sum` 离线计算后手动填入。

## [2026-06-03] UX 修正：监听端口规范化、admin socket 路径默认改为 /tmp

- `Override.Apply` 调用 `normalizeListen`：`--ssh-listen 3222` 自动补全为 `:3222`。
- `serve` 新增 `--admin-socket` flag，覆盖配置中的 `listen.admin_socket`。
- 默认 `listen.admin_socket` 由 `/var/run/puretun.sock` 改为 `/tmp/puretun.sock`，开发模式无需 root；生产部署通过 systemd `RuntimeDirectory=puretun` 指向 `/run/puretun/puretun.sock`。
- `admin.Server.Start` 自动 `os.MkdirAll(filepath.Dir)`，错误提示给出 `--admin-socket` 替代建议。
- `deploy/puretun.service` 同步：`RuntimeDirectory=puretun` + `--admin-socket /run/puretun/puretun.sock`；`ReadWritePaths` 由 `/var/run` 改为 `/run/puretun`。
- 文档同步：CLAUDE.md / PRD R-02 R-12 R-16 / TAD §4.1/§5/§6/§8 / configs/puretun.yaml / README。
- 验收：`go build ./...`、`go vet ./...`、`go test -race ./...` 全绿。

## [2026-06-03] M3：TCP 反向代理落地

- `internal/proxy/tcp`：`Pool` 在 `[min,max]` 内随机选端口（排除 `http_ports`），单端口启动 `Listener`；`Forward` 双向 `io.Copy` 支持 half-close（`CloseWrite`）；`ForwardedTCPIPPayload` 手工序列化 RFC 4254 §7.2 通道头。
- `Pool.Allocate` 接受 `fixedPort` 参数：>0 时直接使用（用于 token `FixedPort`，可落在 `http_ports` 内）；=0 时随机分配。客户端非 0 BindPort 仅在与 fixedPort 完全匹配时接受，否则拒绝（避免静默重映射）。
- `internal/sshd/handle.go` 重写 `handleForward`：HTTP 模式仍走 placeholder（M4 接入），TCP 模式真实分配端口、注册 `TunnelBinding`、stderr 回显 `TCP tunnel: <root>:<port>`。`cancel-tcpip-forward` 释放对应 binding。
- `channelConn`：把 `ssh.Channel` 适配为 `net.Conn`，复用 `tcpproxy.Forward` 一套 half-close 逻辑。
- 集成测试 7 项：原 5 项 + `TestTcpForwardRoundTrip`（外部 TCP 连接 ↔ ssh -R 0:... ↔ 客户端 echo）+ `TestTcpForwardRejectsNonZeroBindPort`。验证连接断开后端口自动释放。
- Race 修复：listener Accept 在 Pool 选端口后立即启动，可能在 binding.Port 写入前触发回调；用一次性 channel 同步 port 公布后再桥接。
- 验收：`go build ./...`、`go vet ./...`、`go test -race ./...` 全绿（5 包 ok，sshd 7 项测试 PASS）。
- 影响面：M4 接入 HTTP/HTTPS 反代；`channelConn` 与 `tcpproxy.Forward` 在 HTTP 路径会被 `httputil.ReverseProxy` 间接复用。
