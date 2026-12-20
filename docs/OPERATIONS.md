# PureTun 操作手册

本文对应 M18 已交付行为。Web 控制台（初始化、登录、映射页面、私有 HTTP 网关、个人中心、TOTP、公钥与设备会话）、管理后台（概览/用户/映射/连接/证书/设置/审计、备份上传恢复）、在线 SSH/VNC/RDP 和映射级 SSH 本地转发均已可用；RDP 首版支持启用 NLA 的 Windows 本地账号，域账号/剪贴板不在首版范围，见[编码计划](CODING_PLAN.md)。

## 1. 启动与升级

按 [README](../README.md) 构建并启动。`puretun init [path]` 默认生成工作目录下的 `config.yaml`，已有文件备份为 `config.yaml.bak.<timestamp>`。默认监听 SSH `:42222`、HTTP `:80`、HTTPS `:443` 和管理 socket `/tmp/puretun.sock`；显式设置 `listen.https: ''` 可关闭独立 HTTPS 监听。默认 DB 和 SSH host key 位于工作目录，建议部署在权限受控的持久目录。

`APP_SECRET_KEY` 必须为 32 个随机字节的标准 Base64，使用 `puretun generate-key` 生成，初次部署后保持不变。无密钥或密钥与已有数据库不匹配时拒绝启动。空库启动时会在控制台打印一次性管理员初始化令牌，打开根域 `/setup` 创建管理员；也可运行 `puretun setup-token` 重新签发。空库不会进入开放模式。

M9 不读取旧 YAML 账号及旧管理 API 配置，也不接受旧监听、日志级别或端口池覆盖 flag。可用 `init` 生成启动文件，按需重配环境变量、通过 `user add` 重建账号及凭据。要保留 SSH 服务端身份，可令 `PURETUN_HOST_KEY` 指向现有私钥。

## 2. 配置与生效

完整层级及基础设施白名单见 [TAD §3](TAD.md#3-配置分层与生效)，默认值及环境变量分别见[模板](../cmd/puretun/config.default.yaml)和[示例](../.env.example)。`serve -c <path>` 仅替换工作目录 `config.yaml`，不改变 `.env` 或数据路径的相对基准。`.env` 每行 `KEY=VALUE`，支持整行注释、单引号和双引号，不执行 shell 展开。环境变量的非字符串值使用 YAML 值，如 `false`、`0`、`[40000, 42222]`。

管理命令均通过 Unix socket 鉴权；自定义监听路径时，在客户端传 `--socket /path/to/puretun.sock`。socket 模式为 `0600`，使用服务账号或受信任运维本机身份操作。

```bash
puretun settings show
printf '0\n' | puretun settings set session.default_duration 0
puretun settings unset session.default_duration 1
```

`set` 从标准输入读取一个 YAML 值；字符串空值写为 `''`，不留空输入。命令最后的数字是 `show` 返回的 `revision`。并发更新返回冲突，先查最新版本再提交。`unset` 删除 SQLite 覆盖并回到下层配置。凭据值不出现在配置视图和错误信息中。

- 没有待重启修改时，默认连接时长、新建账号的默认有效期和官网首页域名可热生效，只影响新连接/新账号/后续页面加载。`web.homepage_hosts` 控制允许显示官网首页的域名（逗号分隔，默认 `puretun.cn`；对应环境变量 `PURETUN_WEB_HOMEPAGE_HOSTS`），配置域名同时作为根域别名受理；`web.unknown_host_status` / `web.unknown_host_body` 控制未配置域名的 HTTP 状态与纯文本正文（对应环境变量 `PURETUN_WEB_UNKNOWN_HOST_STATUS` / `PURETUN_WEB_UNKNOWN_HOST_BODY`）；`web.session_ttl` / `web.totp_session_ttl` / `web.reauth_ttl` / `web.gateway_ttl` / `web.gateway_code_ttl` 控制 Web 会话（密码登录/完成 TOTP 后）、再认证、子域网关会话（默认 720h，仍与根会话绑定）与一次性授权码有效期；`retention.audit_days` / `connection_days` / `traffic_days` 控制审计、连接历史与流量保留期，`traffic.flush_interval` 控制流量汇总周期；`remote.max_sessions` 限制单个映射的并发 SSH/VNC 会话，`remote.idle_timeout` 控制空闲关闭。
- 其他 M9 设置暂存为 `pending`，重启应用。`effective` 是在用值，`desired` 是下次应用值。以 `status=applied` 和 `applied_revision` 确认生效。
- 启动应用失败时标记 `failed` 并停止提供服务。停服后用 `puretun settings inspect` 查看数据库版本，使用 `settings set/unset --offline` 校正后再启动。离线命令可加 `-c <path>`，并应使用与服务相同的工作目录及环境。
- `puretun cert reload` 热加载当前已生效证书清单中的文件；修改清单后需先重启应用。读取或解析新证书失败时保留旧证书。

## 3. 备份、恢复与轮换

```bash
puretun db backup /受保护目录/puretun.snapshot.db
# 停止服务后，在原工作目录使用相同配置和密钥恢复：
puretun db restore /受保护目录/puretun.snapshot.db
```

备份命令由服务进程执行，目标目录必须已存在且允许服务账号写入，目标文件不能已存在。快照包含 WAL 已提交数据。数据库、对应 `APP_SECRET_KEY` 和 SSH host key 分开备份，不要复制正在运行的单个 SQLite 主文件。恢复会替换目标库；CLI 恢复持有离线锁，先校验快照完整性、迁移记录和密钥，失败不替换目标数据。

管理后台“系统设置 → 数据库备份”也支持上传 `.db` 备份：服务端先校验 SQLite 完整性、外键、迁移记录和 `APP_SECRET_KEY`，通过后写入 `backups/` 并排队；运行中的数据库不会被在线替换，重启服务时在打开数据库前离线应用，成功后清除待恢复标记。上传失败或重启前可继续使用当前数据库。

轮换前备份数据库并保留旧密钥，停止服务。将新密钥作为一行标准输入交给 `puretun db rotate-key`，命令用当前启动配置中的旧密钥验证安装记录，并事务化重加密。成功后用新密钥启动；历史备份使用各自对应的旧密钥。不要把密钥放进命令行参数。

## 4. 账号、连接与统计

| 命令 | 行为 |
|---|---|
| `user list` | 列出账号，不输出密码或散列 |
| `user add <account> [--duration 4h] [--expiry 720h] [--subdomain alice] [--note ...]` | 新增或覆盖账密，生成随机密码并只输出一次 |
| `user revoke <username>` | 删除用户并关闭其在线的全部连接与绑定 |
| `user set-duration <username> <duration>` | 设置新连接时长；`0` 使用全局默认 |
| `user set-expiry <username> <duration>` | 设置从创建时间计的有效期，`0` 为不限；创建时未指定则继承默认值 |
| `user set-port <username> [port...]` | 设置允许显式预约/使用的公网 TCP 端口；省略端口清空列表 |
| `user set-quota <username> [--max-connections N] [--max-mappings N] [--allow-tcp=bool] [--allow-egress=bool] [--reset]` | 设置配额覆盖；`--reset` 回退到 `account_defaults` 默认值 |
| `user set-password <username> [--password-stdin]` | 重置密码；默认随机生成并输出一次，标准输入方式不回显 |
| `user key add <username> --name <name> [--key-file <path>]` | 登记具名 SSH 公钥，`--key-file` 为 `-` 时读标准输入 |
| `user key list <username>` | 列出公钥名称、算法、指纹与启用状态 |
| `user key remove <username> <name>` | 删除具名公钥（即时影响新连接） |
| `audit list [--limit] [--actor] [--action]` | 查看审计记录（敏感字段已脱敏） |
| `history list [--limit] [--username]` | 查看已结束连接与结束原因 |
| `ratelimit list` / `ratelimit unban <ip>` | 查看/解除 SSH 鉴权封禁 |
| `cert list` | 列出证书主题、域名与到期时间 |
| `connection list/show/kick/extend/shrink` | 列出、查看、踢出、续期或缩短在线 SSH 连接（原 `session` 命令已重命名） |
| `stats` | 统计在线连接与按账号聚合的流量 |
| `version` | 显示版本与构建时间 |

密码以 Argon2id 散列保存。重置密码影响新登录；可通过 `connection kick` 关闭已有连接。自定义密码长度为 12–1024 字节。具名公钥认证与口令认证并存，SSH 客户端默认优先进公钥。

## 4.1 持久映射

映射是持久配置，断线不删除；绑定（binding）只描述本次在线接入。`mapping` 命令均通过 Unix socket 调用，`--user` 归属由映射记录决定。

```bash
# HTTP 映射：省略 --subdomain 时服务端生成 7 位固定子域
puretun mapping add alice web --protocol http --target localhost:3000 --subdomain alice
puretun mapping add alice dsh --protocol http --target 127.0.0.1:3080 --subdomain dsh --rewrite-host

# 公网 TCP：auto 用端口池随机，fixed 需先给用户授权端口
puretun mapping add alice db --protocol tcp --target localhost:5432 --tcp-mode fixed --tcp-port 15432
puretun user set-port alice 15432
puretun user set-quota alice --allow-tcp=true --max-mappings 10

# 仅 SSH 本地转发：不开放公网端口（Web 新建 TCP 默认此方式）
puretun mapping add alice dbssh --protocol tcp --tcp-access ssh --target localhost:5432

# Web-only 远程类型（SSH/VNC/RDP）：不分配公网端口
puretun mapping add alice shell --protocol ssh --target localhost:22

puretun mapping list alice
puretun mapping show mp-kvdqamut82
puretun mapping update mp-kvdqamut82 --name web2 --subdomain web2   # 子域可在线切换
puretun mapping disable mp-kvdqamut82     # 拒绝新访问并终止已有业务流，保留绑定
puretun mapping enable mp-kvdqamut82
puretun mapping remove mp-kvdqamut82      # 释放子域/端口预约并终止绑定
```

协议、固定公网端口、访问方式或声明目标变化时，命令输出 `restart_required` 提示：服务端已关闭旧绑定，需客户端重新执行 `ssh -R` 命令；同一 SSH 连接上的其他映射不受影响。`--tcp-access direct` 保留公网裸 TCP，`--tcp-access ssh` 仅使用 SSH 本地转发；CLI 的 `mapping add` 默认 `direct`，Web 新建 TCP 默认 `ssh`。声明目标只用于面板展示与命令生成，实际目标仍由客户端 `-R` 决定。

HTTP 映射默认保留原始 Host 和 Origin；在映射页开启“Host 与 Origin 使用目标地址”，或执行 `mapping add ... --rewrite-host` / `mapping update ... --rewrite-host`，转发到目标时会把 Host 改为声明目标主机:端口（例如 `127.0.0.1:3080`），并把非空 Origin 改为 `http://目标主机:端口`。该选项只影响 HTTP 映射，配置即时生效且不需要重建隧道；适合 DSH 等校验 Host/Origin 的目标应用。关闭可执行 `mapping update ... --rewrite-host=false`。如果目标应用生成绝对链接或重定向，仍应在目标应用配置对外的公网 URL（如 DSH 的 `--public-url`）。

把正在运行的临时隧道保存为持久映射（先 `connection list` / `connection show <id>` 取得连接与绑定 ID）：

```bash
puretun mapping save <conn-id> <binding-id> --username alice --name saved --target localhost:3000
```

### 4.1.1 SSH 本地转发与映射级访问密钥

TCP 映射选择 `tcp_access=ssh` 后不创建公网 TCP listener，发布端仍执行：

```bash
ssh -T -p 42222 alice@tunnel.example.com -R mp-id:0:localhost:3306
```

映射所有者可用自己的账号公钥或密码访问本人映射：

```bash
ssh -N -p 42222 alice@tunnel.example.com -L 13306:mp-id:3306
mysql -h 127.0.0.1 -P 13306 -u root -p
```

如果要让其他机器的用户访问，在映射页点击“访问 / 访问密钥”，让对方在本机生成 SSH 密钥并把公钥发给映射所有者；所有者添加公钥后，对方使用私钥执行：

```bash
ssh-keygen -t ed25519 -f ~/.ssh/puretun-mp-id -C "puretun-mp-id"
ssh -i ~/.ssh/puretun-mp-id -N -p 42222 alice@tunnel.example.com -L 13306:mp-id:3306
```

- 映射访问公钥只能访问所属映射，不能 shell、`exec`、`-R` 或出站代理；
- 访问公钥与账号公钥指纹不能重复，撤销后拒绝新连接；
- 所有者自己的账号公钥/密码和映射公钥都不能访问其他用户的映射，管理员不绕过归属；
- 映射访问公钥通过管理面板的“访问”入口管理；Web API 为 `GET/POST /api/mappings/{id}/keys`、`DELETE /api/mappings/{id}/keys/{keyID}`。

### 4.1.2 管理后台与审计

管理员（`role=admin`）登录后访问根域 `/admin`：

- **概览**：在线用户/连接/映射、近 7 天 Top 用户流量、证书到期、版本与构建时间；统计按约 30 秒刷新，流量按周期汇总，异常退出可能丢失最后一个窗口。
- **用户**：创建、编辑、启停、删除、重置 TOTP；重置密码/重置 TOTP 需要管理员在管理页先完成重新验证。状态列使用开关直接启停。编辑抽屉支持启用状态、子域前缀、HTTP 映射开关、TCP/公网 TCP 开关、允许端口、并发/映射配额、连接时长（数字+单位）、账户有效期（日期，当天 23:59 到期）和出站代理。子域前缀唯一且不可是保留名；设置后 HTTP 子域必须等于前缀或以 `前缀-` 开头，已有不符合的映射需先调整。收回 HTTP 或 TCP 权限时，依赖该权限的映射会被停用并终止业务流，需管理员显式重新启用。
- **映射/连接**：查看全部用户资源，状态列使用开关启停映射并显示在线/离线，支持删除映射、踢出、续期或缩短连接；管理员**不会**获得用户私有 HTTP 服务的访问权限。
- **证书**：展示当前生效证书与上传证书；可上传 PEM 证书/私钥（同名覆盖）、删除上传证书、重新加载。上传证书优先于 `tls.certs` 文件，私钥加密保存在数据库；证书 SAN 必须包含根域名且未过期。“热加载”即重新组装并原子替换证书集合，无需重启，失败保留旧证书。
- **系统设置**：按“键 / 有效值 / 期望值 / 来源”展示并保留 revision；保存可热生效项立即生效，其余按状态提示重启。数据库备份卡支持一键生成一致性快照、查看时间/大小、下载，以及上传 `.db` 备份进行恢复；上传后会校验完整性、迁移记录与 `APP_SECRET_KEY`，校验通过后排队，重启服务时离线替换数据库。文件保存在数据库同目录 `backups/`。
- **安全审计**：登录、TOTP、用户/公钥/映射/连接/设置/证书/备份/解封等操作；支持按操作者/动作筛选、每页 20 条分页与总数显示，敏感字段脱敏。
- **导航与移动端**：顶部 Tab 为概览/用户/映射/连接/证书/设置/审计（手机折叠下拉）；用户、映射、连接、设置、审计在手机端为纵向卡片，避免横向滚动；用户/映射状态使用开关，证书上传区按“当前生效/上传证书”分区。
- 频控封禁可通过 `ratelimit list/unban` 或后续接口查看/解除；连接历史通过 `history list` 查看。

## 4.2 Web 控制台与身份

首次启动（或尚无管理员时）在控制台获取一次性令牌，或在服务本机执行：

```bash
puretun setup-token   # 覆盖旧令牌并打印新令牌与有效期
```

浏览器打开 `https://<根域>/setup`（未启用 HTTPS 时为 `http://<根域>/setup`），提交令牌、管理员用户名与 12 字节以上密码。初始化接口在同一事务内保证只有一个管理员产生；完成后令牌立即失效。

登录后可用根域页面：

- `/`：账号状态、配额、公钥与两步验证概览。
- `/settings`：修改密码（会撤销其他设备会话）、SSH 公钥增删、TOTP 启用/绑定/关闭/恢复码重生成、登录设备查看与撤销、重新验证。TOTP 未启用时只显示“启用”；点击后显示二维码、动态码输入和“绑定”，绑定完成后才切换为“动态码 / 恢复码”及恢复码/关闭操作。
- 敏感操作（改密、公钥、TOTP、撤销其他设备）需要在 `web.reauth_ttl`（默认 5 分钟）内重新输入密码；启用 TOTP 后还需动态码或恢复码。
- TOTP 使用 30 秒步长、6 位数字；绑定成功时展示 10 个一次性恢复码，仅显示一次。启用 TOTP 时当前 Web 会话立即延长到 `web.totp_session_ttl`（默认 720h / 30 天），并撤销其他旧会话；后续完成 TOTP 的登录同样使用该有效期。启用码记录时间步，不能同一时间步重放。
- 最后有效管理员不能被停用、过期、降级或删除；忘记 TOTP 时用本机 `puretun user reset-totp <username>` 救援，忘记密码用 `puretun user set-password <username>`。

- **官网首页**：未登录访问 `web.homepage_hosts` 配置的域名根路径时显示软件介绍页（功能、使用流程、安全边界与部署方式），页面提供登录控制台入口；默认 `puretun.cn`，支持管理后台“设置 → `web.homepage_hosts`”或环境变量 `PURETUN_WEB_HOMEPAGE_HOSTS` 配置多个域名（逗号分隔）。配置域名同时作为根域别名受理；其他域名未登录根路径仍直接进入登录页，登录后根路径仍显示控制台首页。每个配置域名需要 DNS 指向当前服务，并确保证书 SAN 覆盖该域名；首页资源随前端构建内嵌，不依赖外部托管服务。
- **未配置域名响应**：管理后台“设置 → `web.unknown_host_status` / `web.unknown_host_body`”可配置未配置为根域/首页别名、非法子域或未匹配任何映射的域名/子域名的 HTTP 状态（400–599，默认 404）与纯文本正文（默认 `404 page not found`，最大 4096 字节）；也可用 `PURETUN_WEB_UNKNOWN_HOST_STATUS` / `PURETUN_WEB_UNKNOWN_HOST_BODY`。响应为 `text/plain; charset=utf-8`，正文为空时回退状态标准文本；设置可热更且响应禁止缓存。已停用/离线的映射仍保留各自状态；上游 Caddy 需将未知 Host 也代理到 PureTun（例如 catch-all 站点），否则由 Caddy 自己返回错误页。

用户面板首屏为首页 `/`：顶部为在线映射/配额卡片，下方按组列出在线映射，点击卡片直接打开。桌面与手机均不再显示页面级大标题/副标题；首页卡片在手机端作为第二行浮动，映射筛选与设置标签固定在全局导航下方，不随内容滚动。底部导航为首页/映射/设置（管理员多一个管理）。设置页分为“账户”“安全”两个标签，账户在前；安全页集中重新验证、改密、两步验证、SSH 公钥与登录设备。安全页顶部的“重新验证”是改密、公钥、TOTP、撤销设备等敏感操作的一次性校验；修改密码只需在新密码框输入，不再重复当前密码。

映射页面 `/mappings`：

- 新建/编辑映射：名称、分组、协议（HTTP/TCP/SSH/VNC/RDP）、声明目标与端口。选择 SSH/VNC/RDP 时目标端口分别自动填 22/5900/3389；HTTP 默认 80。HTTP 映射可留空子域自动生成。
- **TCP 访问方式**：TCP 类型可选择「公网 TCP 直连」或默认的「仅 SSH 本地转发」。公网直连时显示「公网 TCP 端口」输入框，留空从端口池随机分配，填写固定端口要求已授权；仅 SSH 时隐藏公网端口且不创建 listener。SSH/VNC/RDP 只允许 Web 入口，不分配公网 TCP；需要公网端口请在 TCP 类型中显式开启公网直连。
- 列表按分组展示，支持搜索、协议与状态（在线/离线/停用）筛选；手机端顶部只保留一行搜索 + 协议筛选，状态筛选在桌面显示；复制、编辑、删除按钮保留文字，避免仅图标误触。每行显示访问入口、累计流量、客户端命令。TCP 行提供“访问”入口，可查看自己的 SSH `-L` 命令、生成对方密钥命令、添加/撤销映射级访问公钥；命令把 `账号@主机` 放在前面，`-R` 放在后面，可直接在末尾追加；复制图标紧随命令。
- 行首复选框支持多选（按组或逐条选择）；选中后页面底部直接浮动显示自动拼接的 SSH 命令与复制按钮，不需要额外弹窗。命令条有两个复制按钮：普通命令，以及带 `trap`/`while true`/`sleep 3` 的一行自动重连命令；Ctrl+C 会输出 `Bye ~` 并退出。启停使用开关，打开/编辑/删除图标靠右排列。手机端隐藏页面标题，新建映射使用底部靠上的浮动按钮。
- 协议或公网端口变化会关闭在线绑定并提示重新执行客户端命令；同名连接上的其他映射不受影响。
- HTTP 映射默认仅所有者可访问。匿名访问关闭时，子域会跳转根域授权：必须是已登录的映射所有者（管理员不例外），授权后返回子域并写入 host-only 网关会话；切换为「允许匿名」后未登录访问直接放行，切回私有会立即断开既有匿名 HTTP/SSE/WebSocket 流。

Web 会话与 CSRF cookie 按请求实际协议选择：HTTPS（或回环/私网反代传入 `X-Forwarded-Proto=https`）使用 `__Host-` 前缀与 Secure/HttpOnly/SameSite=Lax，纯 HTTP 使用无前缀名；因此同一实例可同时提供 HTTP 与 HTTPS，不会因 Secure cookie 在 HTTP 下缺失而报 CSRF 错误。所有写请求要求 CSRF 双提交 token 与同源 Origin。完成 TOTP 的完整会话默认 30 天；密码-only 会话默认 12 小时。生产部署建议由外部反向代理统一 TLS，并把根域指向服务 Web 监听。

## 4.3 前端开发与静态来源

前端源码位于 `frontend/`，构建产物写入 `internal/web/dist` 并嵌入二进制（仓库不提交 dist）。

```bash
make web-install     # pnpm install --frozen-lockfile
make web-build       # vue-tsc 类型检查 + vite build
make web-dev         # Vite 开发服务器（默认 127.0.0.1:5173）
```

开发联调让 Go 充当入口，HMR 与 API 同源：

```bash
./bin/puretun serve --web-dev                       # 代理 http://127.0.0.1:5173
./bin/puretun serve --web-dev=http://127.0.0.1:5173
./bin/puretun serve --web-dir=./internal/web/dist   # 指定静态目录
```

未加参数时按“工作目录 `web/` → 内嵌资源”选择；`/api`、`/ws`、`/webhooks`、`/health` 始终由后端处理。缺少正式构建时使用开发占位页，发布前必须执行 `make web-build` 并复测。

## 4.3 在线 SSH 与 VNC

SSH/VNC 映射建立后，在“映射”页面点击“打开”进入根域 `/ssh/<映射ID>` 或 `/vnc/<映射ID>`；仅映射所有者可访问，管理员也不例外。

- **页面形态**：SSH/VNC/RDP 都在新标签页打开独立全屏页面，不显示根域导航、卡片边框或页面 padding；控制菜单以半透明浮动条显示在右上角（VNC 使用 noVNC 自带控制栏）。
- **SSH**：TTY 登录流程已在 mock 目标验证；真实目标请使用客户端侧可达的 SSH 主机（映射目标由客户端 `-R` 决定）。终端内依次提示 `login as:` 与 `password:`，凭据直接输入 TTY；浮动菜单“私钥”可加载仅本次会话有效的临时私钥，加载后输入 `login as` 即用私钥认证。首次连接的指纹确认也在终端中以 yes/no 完成。目标主机密钥变化会显示警告，输入 yes 才会替换并写入审计。终端支持 UTF-8、窗口 resize 与退出状态；凭据不写入数据库、日志或浏览器持久存储；浮动菜单可断开、重连或退出。
- **VNC**：已在真实 Windows VNC 目标上通过密码认证并显示桌面（noVNC 原生界面/控制栏）。使用 noVNC 原生 `vnc.html` 控制界面（`?ui=lite` 切换 `vnc_lite.html`），支持 URL 参数 `resize=scale|remote`、`view_only`、`quality`、`compression`、`show_dot`、`reconnect`。RFB 与认证在目标端完成，密码由 noVNC 的凭证面板输入；缩放、全屏、剪贴板等使用 noVNC 原生控制。VNC 的 AES 认证依赖 Web Crypto，页面必须运行在 HTTPS 或 localhost 安全上下文，HTTP 公网访问会报 `crypto.subtle` 不可用。
- **RDP**：独立全屏页面，登录面板与右上角控制条浮动显示；桌面尺寸按当前视口计算并使用 fit 缩放，避免固定高度裁切。关闭登录面板后可随时从浮动条重新打开。
- **会话边界**：每映射并发受 `remote.max_sessions` 限制，空闲超过 `remote.idle_timeout` 自动断开；映射停用、用户停用、会话撤权或隧道断开时连接关闭。WebSocket 要求同源且校验映射归属、协议、enabled/online。
- **资源与镜像**：SSH/VNC 客户端按路由懒加载，静态资源带 gzip/ETag；配置 `assets_base_url` 后仅 ghostty-web 支持同版本完整性校验镜像，失败回退内嵌，详见[资源评估](ASSETS.md)。
- **可信边界**：服务端参与目标 SSH 认证与解密，能接触目标凭据和终端数据；这是产品设计的一部分，部署方需按同等敏感级别保护服务端与数据库。

## 4.4 PWA、主题与移动端

- **安装**：根域在安全上下文（HTTPS 或 localhost）下提供 `manifest.webmanifest`、192/512/maskable 图标和公共壳 Service Worker。登录后进入“设置 → 配额与账户”的“安装应用”卡片，浏览器提供安装入口时显示“安装到桌面”；Chrome/Edge/Android 也可从地址栏或菜单安装，iOS Safari 用“分享 → 添加到主屏幕”。HTTP 公网地址不会注册 Service Worker，也没有安装入口，页面会明确提示改用 HTTPS。standalone 启动进入根域，映射子域是独立 origin，跨子域按普通浏览器导航打开，根域会话与子域 cookie 各自独立。
- **多标签**：manifest 使用 Chrome tabbed 应用模式，home tab 固定根域首页，新标签按钮打开映射页；首页和映射页的在线服务使用 `target=_blank` 链接，不替换当前页面；RDP/VNC/SSH 进入新的应用标签，页面标题显示“映射名 · 协议 - PureTun”。HTTP 子域通过 manifest `scope_extensions` 接入：登录后服务端返回的 HTML 直接带签名 manifest link（30 天票据），最多枚举 10 个已启用 HTTP 映射；HTTP 入口直接打开子域 URL，不再经过同源占位跳转页（旧 `/open/{id}` 路径重定向到映射页）；支持的 Chrome 桌面会把子域作为应用内标签，不支持/超出上限时回退浏览器标签。前端不会在认证状态未加载时把带票据 manifest 重置为静态清单，映射列表加载后刷新 manifest；子域统一由网关返回 `/.well-known/web-app-origin-association`。
- **离线与缓存边界**：SW 只缓存应用壳、图标和带指纹的静态资源；认证、API、私有内容、`/authorize`、`/__puretun/`、WebSocket 与远程会话字节不进入缓存。离线时导航回退缓存的壳或 `offline.html`；升级后构建号变化会清理旧缓存，API 实时请求，不会复用失效会话。清除站点数据可移除已安装的 PWA 与缓存。
- **协议切换**：从 HTTP 切到 HTTPS 时服务端使用 `__Host-` cookie；旧 HTTP cookie 不会再被前端用于 CSRF。页面异常时可硬刷新或清除站点数据后重新登录。
- **主题**：默认跟随系统 `prefers-color-scheme`，右上角按钮在浅色/深色间切换并写入 `localStorage`；刷新不闪白。终端固定深色画布，VNC 画布由目标画面决定。
- **移动端**：页头在窄屏换行、导航横向滚动，映射列表保持可读；SSH 使用隐藏 textarea 接收虚拟键盘输入，VNC 使用触摸手势。全屏依赖 Fullscreen API（桌面与 Android 可用，iOS Safari 对任意元素全屏支持有限）；剪贴板只在 SSH 选区/复制与 VNC 显式“发送剪贴板”时使用，不自动读取系统剪贴板。
- **平台记录**：桌面 Chrome/Edge 已验证安装入口、standalone 启动、主题切换、离线壳与 API 不缓存；移动视口 390×844 验证布局、安装卡与主题；真实 iOS/Android 设备安装与剪贴板/全屏差异需在目标设备复测。

## 4.5 RDP（首版）

- **入口**：创建 `rdp` 映射（目标通常 `3389`），客户端执行 `-R mp-<id>:0:<目标>:3389`，在映射页点击“打开”进入 `/rdp/<映射ID>`。页面标注“NLA 本地账号”。
- **证书**：进入页面会先探测目标 TLS 证书并显示 SHA256、subject/issuer/到期。首次必须勾选确认；证书变化时显示新指纹，需重新勾选确认才会替换 `rdp_known_certs` 并写审计。探测失败通常表示映射离线或目标不是可握手的 RDP/TLS 服务。
- **凭据**：输入 `DOMAIN\user`、`user@domain` 或本地用户名与密码；凭据只进入浏览器 IronRDP 的 CredSSP 会话。服务端终结目标 TLS，因此能接触 CredSSP 材料；不会写入数据库、日志或审计。
- **首版支持范围**：在启用 NLA 的真实 Windows 目标上，证书探测/确认、本地账号登录、桌面显示、全屏、错误凭据提示（CredSSP STATUS_LOGON_FAILURE）与停用映射关闭会话均通过；浏览器已连接时 heap 约 40 MB。目标须支持 `SSL|HYBRID|HYBRID_EX` 协商。页面标注“NLA 本地账号”。
- **不在首版范围**：RDP 域账号、剪贴板、其他 Windows/服务端版本；IronRDP 资源（约 5.8 MB 原始 / 2.1 MB gzip）仅在 RDP 路由加载。
- **安全边界**：仅映射所有者可访问；管理员不绕过归属；同一映射并发受 `remote.max_sessions` 限制；断开/停用/撤权会关闭会话。
- **当前验收矩阵**：真实 Windows 已验证证书确认、NLA 本地账号登录、桌面显示、全屏、错误凭据与停用断开；VNC 在 HTTPS 下验证 noVNC 原生界面与真实 Windows 桌面；SSH 在真实 Debian 12 上验证 TTY 密码登录。域账号、RDP 剪贴板与其他 Windows/服务端版本不在首版范围。

## 5. OpenSSH 用法

映射命令由映射 ID 生成，`BindAddr` 使用 `mp-<id>`，端口固定写 0，由服务端回复实际端口。命令采用 `账号@主机` 在前、`-R` 在后的形式，方便在末尾继续追加映射：

```bash
# HTTP 映射（Gateway 按子域路由）
ssh -T -p 42222 alice@tunnel.example.com -R mp-kvdqamut82:0:localhost:3000
# Allocated port 80 for remote forward to localhost:3000
# HTTP tunnel: http://alice.tunnel.example.com

# 公网 TCP 映射（fixed 回复预约端口，auto 回复池端口）
ssh -T -p 42222 alice@tunnel.example.com -R mp-5vsn888bsx:0:localhost:5432
# Allocated port 15432 for remote forward to localhost:5432
# TCP tunnel: tunnel.example.com:15432

# Web-only 远程映射：回复 Web-only 逻辑端口，不开放公网监听
ssh -T -p 42222 alice@tunnel.example.com -R mp-evryhnvtqb:0:localhost:22
# Allocated port 61003 for remote forward to localhost:22
# Web-only mapping mp-evryhnvtqb ready (ssh) at logical port 61003

# TCP 仅 SSH 本地转发：发布端仍用 -R，访问端用 -L 指向映射 ID
ssh -T -p 42222 alice@tunnel.example.com -R mp-dbssh:0:localhost:5432
# 所有者自己的账号（公钥/密码）
ssh -N -p 42222 alice@tunnel.example.com -L 13306:mp-dbssh:5432
# 映射级访问公钥（B 机器）
ssh -i ~/.ssh/puretun-mp-dbssh -N -p 42222 alice@tunnel.example.com -L 13306:mp-dbssh:5432

# 临时快捷隧道（不建持久映射）：HTTP 或 TCP
ssh -T -p 42222 alice@tunnel.example.com -R http:0:localhost:3000
ssh -T -p 42222 alice@tunnel.example.com -R tcp:0:localhost:5432
```

`-T` 保留分配回显；`-N` 只建隧道，不开启 session channel，也看不到回显。服务端拒绝 PTY 与 `exec`；交互终端会提示 `PTY allocation request failed on channel 0`（隧道不受影响），显式 `-t`/`-tt` 会因此退出。同一用户可同时保持多条 SSH 连接（受 `max_connections` 配额），单条连接可承载多个 `-R`；同一映射同时只允许一个有效绑定，重复绑定会在 stderr 返回明确错误。命名映射与非 HTTP 临时隧道的公网 TCP 都要求用户具备原生 TCP 权限（`account_defaults.allow_tcp` 或用户覆盖）。仅 SSH 访问的 TCP 映射在 `-R` 时回复逻辑端口但不开放公网 listener；`-L` 的映射目标必须是 `mp-<映射ID>` 且只能访问当前账号拥有的映射或映射公钥授权的映射。`ssh -D` 出站代理需全局 `egress.enabled` 与用户 `allow_egress` 双重授权；默认 `egress.deny_cidrs` 拒绝回环、私网、链路本地、ULA 与多播网段，可按实际网络调整，详见 TAD §9。

## 6. 部署

### 6.1 构建与发布检查

```bash
make web-build       # 前端 + gzip/许可/清单/SW 构建号，产物写入 internal/web/dist
make release         # web-build + Linux x86_64 静态二进制 bin/puretun-linux-amd64
make release-check   # 内嵌资源、gzip、PWA 清单、单 Web 端口、无 --web-dev
```

`internal/web/dist` 不入库；Docker/二进制构建必须先生成该目录（Docker 在前端阶段生成）。发布前用 `make release-check` 验证 `bin/puretun`，生产运行时不需要 Vite/Node。

### 6.2 Docker Compose

先在 `.env` 或进程环境配置 `APP_SECRET_KEY`（`bin/puretun generate-key`），执行 `docker compose up -d --build`。镜像使用 Node 26 + Go 1.26 双阶段构建，运行层为 scratch；容器只读根文件系统、`/tmp` 使用 tmpfs，数据卷 `/data` 保存 DB、host key 与管理 socket。示例发布 SSH `42222` 与 Web `8080`；HTTPS 和 TCP 池端口按实际证书/授权取消注释。公网部署由独立入口提供 TLS。容器内管理：

```bash
docker compose exec puretun /puretun --socket /data/puretun.sock user list
```

构建参数 `PURETUN_VERSION` / `PURETUN_BUILD_TIME` 写入版本信息。镜像构建需 Docker；本机无 Docker 时至少执行 `make release-check` 验证二进制。

GitHub Actions 的 `Release` 工作流**仅在推送 tag 时**构建二进制并创建 GitHub Release；`main` 分支推送不构建二进制，矩阵为 `linux/amd64`、`darwin/arm64`、`windows/amd64`，不再构建 `linux/386`。发布示例：`git tag v1.2.3 && git push origin v1.2.3`。

### 6.3 使用已构建镜像直接部署

仓库根目录提供两套发布镜像 Compose：

#### 6.3.1 Caddy + bridge：`compose.prod.yaml`

适合上游已有 Caddy 提供 HTTPS 的部署：

```bash
# 在工作目录准备 .env（APP_SECRET_KEY、PURETUN_DOMAIN_ROOT 等）
# 镜像仓库为公开仓库，无需 docker login；若改为私有仓库再登录
docker compose -f compose.prod.yaml up -d
docker compose -f compose.prod.yaml logs puretun  # 首次启动的一次性初始化令牌
```

- 只把 Web 发布到宿主 `127.0.0.1:40080`，SSH 发布到 `:42222`；容器内只监听 HTTP `:40080`，`PURETUN_LISTEN_HTTPS` 为空，不创建 443 listener，也不需要上传证书；
- Caddy 负责终止 HTTPS 并代理根域/子域到 `127.0.0.1:40080`，保留 Host 并传递 `X-Forwarded-Proto: https`；Caddy 默认会设置该头；PureTun 只在直连对端为回环/私网反代时采信该头，据此使用 Secure/`__Host-` cookie；
- HTTP 映射子域需要 Caddy 通配站点（如 `*.puretun.cn`）；通配证书通常使用 DNS challenge；Caddyfile 示例见 README；
- 如果 Caddy 也是容器，使用同一 Docker 网络（如 `puretun:40080`）或 `host.docker.internal:40080`，不能使用容器内 `127.0.0.1`；
- `/data` 保存 SQLite、host key、管理 socket 与备份，`/tmp` 为 tmpfs；非 host 模式不发布公网 TCP 池，优先使用 SSH 本地转发，公网 TCP 直连建议改用 host 模式或显式发布端口。

#### 6.3.2 host 网络：`compose.host.yaml`

```bash
docker compose -f compose.host.yaml up -d
```

容器使用 host 网络，直接监听 `:80`、`:443`、`:42222` 以及 TCP 端口池；`/data`
保存 SQLite、host key、管理 socket 与备份。适合需要 PureTun 自行终止 HTTPS 或使用
动态公网 TCP 端口池的单机部署；首次启动无证书时可通过 HTTP 登录并上传证书，上传后
443 热加载生效。已有 systemd/PureTun 进程需先停止以免端口冲突；该模式仅适用于
Linux 服务器。

### 6.4 systemd

[systemd 单元](../deploy/puretun.service)在 `/var/lib/puretun` 运行，从 `/etc/puretun/puretun.env` 注入基础配置；`StateDirectory`/`RuntimeDirectory` 创建 0700 数据与 socket 目录。单元启用 `ProtectSystem=strict`、`ProtectHome`、`PrivateDevices`、`ProtectKernel*`、`RestrictSUIDSGID`、`LockPersonality` 与地址族限制，仅保留 `CAP_NET_BIND_SERVICE`。部署时保护密钥文件，只给服务账号数据目录和证书读取权限；升级时替换二进制并 `systemctl restart puretun`，数据与 host key 保留。

