# 安全审计与加固记录

审计日期：2026-12-20。范围：Web 鉴权/会话/CSRF、HTTP 网关与反向代理、SSH/TCP/远程访问、出站代理、配置/密钥/备份、管理面、部署与依赖。

## 本轮已修复

| 级别 | 问题 | 处理 |
|---|---|---|
| Critical | HTTP `Transport` 全局共享连接池，按 URL.Host 复用连接；`rewrite_host` 或子域复用时可把请求发往另一个映射/用户的后端 | 每个绑定独立 `http.Transport` 和 ReverseProxy；移除/替换路由时关闭空闲连接；匿名请求单独使用无 keep-alive 传输，避免复用所有者连接并保证匿名连接可撤销 |
| High | CSRF 与 WebSocket 的 Origin 只比较主机名，忽略 scheme/端口 | `sameOrigin` 比较完整方案、主机和有效端口；同时校验反代传入的 HTTPS 协议（仅采信可信反代） |
| High | 登录/TOTP 频控先检查后计数，并发请求可绕过；换随机用户名可绕过 IP 限制 | 放行时立即占用尝试额度，登录增加 IP 总桶；受限代理头只从可信反代读取；清理过期桶并修正 IPv6 封禁键解析 |
| High | `/api/setup` 在确认已初始化/令牌有效前先做 Argon2id；错误令牌可放大 CPU/内存 | 先检查管理员状态和令牌哈希，再在服务锁内计算密码哈希 |
| High | 管理员改密、重置 TOTP、禁用/过期后不撤销既有 Web 会话；创建用户可覆盖已存在账号并绕过最后管理员保护 | 管理员改密/重置 TOTP/禁用撤销目标会话；启用 TOTP 撤销其他旧会话；创建接口拒绝已存在用户名；最后管理员按启用且未过期计数 |
| Medium | Caddy 终止 TLS 部署下网关 cookie 非 Secure/无 `__Host-`，私有授权跳转写 `http://` | 网关 cookie 与授权跳转按每个请求的 TLS/可信反代协议判定 |
| High | 管理员改密/重置 TOTP 绕过个人设置的再认证，管理界面无再认证入口 | 管理员密码重置/TOTP 重置要求 fresh reauth，管理页提供重新验证卡（其余管理操作仍按 full 会话授权） |
| Medium | egress `deny_cidrs` 可被带 IPv6 zone 的地址绕过；默认 deny 列表为空 | 拒绝带 zone 地址；默认禁止回环、私网、链路本地、ULA、多播等网段（可在配置中显式调整） |
| Medium | 启用 TOTP 的绑定验证码未消费，可在同一时间步再次登录 | 启用 TOTP 时记录成功时间步，后续只能使用更大的时间步 |
| Medium | `db rotate-key` 未重加密 `users.totp_secret`，轮换后 TOTP 全部失效 | 同一事务内重加密 TOTP 种子并更新版本 |
| Medium | 上游 101/Upgrade 响应的 `Set-Cookie` 绕过保留 cookie 过滤 | ReverseProxy `ModifyResponse` 对所有响应（含 101）过滤 `puretun_*`/`__Host-puretun_*` cookie |
| Medium | HTTP(S) 服务无读头/空闲超时；慢连接可耗尽资源 | 根 HTTP/HTTPS 服务设置 `ReadHeaderTimeout`、`IdleTimeout` 与 `MaxHeaderBytes` |
| Medium | `/tmp` 管理 socket 创建到 chmod 之间存在权限窗口 | 创建期间临时收紧 umask，并继续 chmod 0600 |
| Medium | 构建上下文未排除真实 `.env`/host key/SQLite WAL；开发 compose 未 drop capabilities | 补齐 `.dockerignore`；开发 compose 增加 `cap_drop: ALL` |
| High | Go 1.26.0 与 x/crypto v0.52.0 存在已知可达漏洞 | 升级 Go toolchain 到 1.26.12、x/crypto 到 v0.62.0；Docker 构建镜像固定到 Go 1.26.12 |
| Low | Service Worker 安装时可能用登录态缓存带 manifest 票据的 `/` | shell 预缓存改用 `credentials: "omit"` |
| Low | 直连客户端可伪造 `X-Forwarded-Proto`/`X-Forwarded-For` | 新增 `internal/util/httpinfo`，只从回环/私网反代采信转发头，并取 XFF 最右侧客户端地址 |

其余管理操作（创建用户、修改配额、系统设置等）仍只要求管理员 full 会话，不再逐一强制 fresh reauth。

## 仍待处理

1. **TOTP 强制策略**：PRD/TAD 写了“管理员可要求管理员/全部用户启用 TOTP”，配置模型和 UI 尚无对应策略字段及强制流程。
2. **绑定数量与端口预约配额**：单条 SSH 连接可无限发起 `tcpip-forward`；动态端口池未排除数据库中已预约的固定端口。需要补充每连接/每用户绑定上限，并让端口池与固定预约原子互斥。
3. **管理 socket**：默认路径 `/tmp/puretun.sock` 仍可能被本地用户预先创建 socket 造成启动抢占/DoA；客户端未校验对端 UID。生产 compose/systemd 已使用私有目录；建议默认路径也迁到仅服务用户可访问的目录并增加 peer credential 校验。
4. **信任反代配置**：当前按“直连对端为回环/私网”识别可信反代；若反代不在本机/私网，建议新增显式可信代理配置，并同步 `X-Forwarded-*` 采信范围。
5. **部署供应链**：compose 镜像 tag `:latest`、上游镜像/actions 未按 digest/SHA 固定；开发依赖 `minimatch` 有 2 个 moderate 告警（不影响生产依赖）。建议发版时固定 digest/SHA，并升级前端开发工具链。
6. **其他加固**：管理面 HTTP server 尚无读头超时；根域未设置 CSP；Docker 运行进程仍为 root；PWA manifest 票据 30 天不绑定会话（仅能读取 HTTP 子域清单，不授予访问权限）；noVNC 的 `vendor/novnc/app` 尚未记录上游校验值。

## 验证

- `go test -race ./...`
- `go vet ./...`
- `go build ./...`
- `go run golang.org/x/vuln/cmd/govulncheck@latest ./...`（本轮升级后无漏洞）
- 前端 `pnpm run build`、`make build`、`scripts/release-check.sh`
