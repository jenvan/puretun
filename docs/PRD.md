# PureTun 产品需求文档（PRD）

## 1. 产品定位

PureTun（纯洞）是一个**零客户端**内网穿透服务。用户仅需系统自带的 `ssh` 命令即可将本地 HTTP 或 TCP 服务暴露到公网，无需安装任何专用客户端。

## 2. 目标用户

- 开发者：快速向外部演示本地 Web 服务或调试 Webhook 回调。
- 运维 / 临时调试：在受限网络环境中将内网端口安全暴露到跳板机。
- 小团队：共享一组账号来管理多条隧道。

## 3. 核心需求

### 3.1 隧道建立

| 编号 | 需求 | 说明 |
|------|------|------|
| R-01 | 客户端零安装 | 仅用 `ssh -R` 建立隧道 |
| R-02 | 账号鉴权 | 账号名写在 SSH **username 位置**（`ssh -R ... account@host`），密码字段为生成的随机密码；服务端比对 `sha256(password)` 与配置中的 `value_hash`。一个账号同时只允许**一条 SSH 连接**。空 `accounts` 列表 = 开放模式（任意账号密码可登录） |
| R-03 | 类型判定 | **优先**：`BindAddr == "http"/"https"` → HTTP 模式（推荐 `ssh -R http:0:...` / `ssh -R https:0:...` 语法）；**兼容**：`BindPort` 命中 `listen.http/https` 端口 → HTTP 模式；其他 → TCP 模式。`forwarded-tcpip` 通道的 `ConnectedAddr` 必须使用客户端原始 `BindAddr`（如 "http"、"https"、"tcp"），否则 OpenSSH 客户端拒绝（"administratively prohibited"） |
| R-04 | HTTP 子域分配 | 随机分配 6-8 位无歧义字符二级域名 |
| R-05 | TCP 端口分配 | `BindPort=0` 走全局池随机（不受 AllowedPorts 约束）；`BindPort!=0` 必须在账号 `AllowedPorts` 列表内才接受 |
| R-06 | HTTPS 证书 | 服务端 443 端口绑定 TLS 证书，**TLS 在服务端终止**，向客户端转发明文 HTTP；证书支持 SNI 多证 + 热加载 |
| R-21 | 客户端回显 | 隧道建立后，分配的子域/端口信息在客户端终端可见（通过 session channel stderr 输出；服务端拒绝 `pty-req` / `exec`，仅接受空 `shell` 请求以保持连接）；`-N` 模式下通过 `tcpip-forward` reply 中的端口号让 OpenSSH 打印 "Allocated port X" |
| R-19 | 固定子域 | 管理员可为指定账号预绑定固定二级域名，连接时优先使用 |
| R-20 | 允许端口列表 | `AccountEntry.AllowedPorts []int` 支持账号绑定多个允许端口；客户端 `BindPort!=0` 必须在此列表内 |
| R-22 | 监听参数可配 | `serve` 子命令支持通过 CLI flag 或 YAML 指定 sshd / http / https 监听端口及 TCP 端口范围；CLI 优先级高于配置文件 |
| R-23 | 鉴权频控 | 同一来源 IP 在滑动时间窗口内（默认 1 分钟）的认证尝试上限可配（默认 10 次），超限后短暂封禁；配置项可通过 YAML 调整 |
| R-24 | 多隧道单连接 | 单条 SSH 连接（一次账号鉴权）支持多个 `tcpip-forward` 请求；连接断开时所有隧道一并释放，到期定时器作用于整条连接 |
| R-25 | 账号有效期 | `AccountEntry.Expiry duration` + `CreatedAt time.Time`，`IsExpired()` 检查 `time.Since(CreatedAt) > Expiry`；`Expiry=0` 表示永不过期；YAML `account_defaults.default_expiry` 提供全局默认 |
| R-26 | 无配置启动 | `serve` 在配置文件不存在时 fallback 内置默认值，方便快速体验与 CI；`puretun init [path]` 生成默认配置（已存在则备份） |
| R-27 | SOCKS 出站代理（`-D`） | 客户端 `ssh -D [bind:]port` 建立动态转发，服务端作为出站代理 `net.Dial` 目标并双向桥接。全局开关 `egress.enabled`（默认开启），`egress.dial_timeout` 出站拨号超时，`egress.deny_cidrs` 可选目标 CIDR 拒绝（空 = 不限制）；每条连接聚合一条 `egress` 隧道用于流量统计 |

### 3.2 生命周期管理

| 编号 | 需求 | 说明 |
|------|------|------|
| R-07 | 默认时长 | 隧道有全局默认时长（如 2h），到期自动断连 |
| R-08 | 账号级时长覆盖 | 管理员可为每个账号单独配置时长，`0` 表示不过期 |
| R-09 | 会话续期/缩短 | 管理员可对在线会话动态续期或提前断连 |
| R-10 | 资源释放 | 到期 / 强制断开 / 客户端断开 三种路径均触发端口与子域释放 |

### 3.3 管理面

| 编号 | 需求 | 说明 |
|------|------|------|
| R-11 | CLI 子命令优先 | 管理操作首选 CLI（基于 Unix socket RPC），HTTP API 作为辅助 |
| R-12 | Account CRUD | `account add <name>`（自动生成密码、打印明文一次、存 sha256）/ `list` / `revoke` / `set-duration` / `set-subdomain` / `set-port`（多端口逗号分隔）/ `set-expiry` / `set-password <name> [--password <明文>]`（改密码，省略自动生成） |
| R-13 | Session 管理 | `session list` / `show` / `kick` / `extend` / `shrink` |
| R-14 | 证书管理 | `cert list` / `cert reload` |
| R-15 | 状态与统计 | 在线隧道数、流量 Top 账号、证书有效期 |

### 3.4 数据存储

| 编号 | 需求 | 说明 |
|------|------|------|
| R-16 | 纯 YAML 配置 | 所有持久化状态（含账号 hash 列表）通过 YAML 文件管理，无数据库；运行时关键监听端口可被 CLI flag 覆盖 |
| R-17 | 原子写入 | 配置变更走 tmp + rename 确保不出现半写文件 |
| R-18 | 热加载 | `puretun reload` 或 SIGHUP 触发运行时重载配置 |

## 4. 非功能需求

- 并发：每 SSH 连接 + 每外部连接各一个 goroutine，支持至少 1000 并发隧道。
- 安全：拒绝 `pty-req` / `exec` 等交互式请求（`shell` 请求仅回成功用于保持连接与回显，不提供 I/O）；账号独占连接防止横向串扰；空密码不绕过认证。
- 可观测：结构化日志（启动、鉴权、隧道分配、连接断开）、按账号流量统计。
- 部署：单二进制、无外部依赖、支持 systemd / Docker / 跨平台交叉编译（`make build-linux`）。
- 易用：`puretun init` 一键生成默认配置；无配置文件可直接启动（开放模式）。

## 5. 用户交互示例

```bash
# 初始化：生成默认配置文件
puretun init configs/puretun.yaml
# 已存在则自动备份为 puretun.yaml.bak.<timestamp>

# 无配置文件启动（开放模式：任意账号密码可登录）
puretun serve
# 默认监听 :42222 (SSH), :80 (HTTP), :443 (HTTPS)
# TCP 端口池 [40000, 42222]

# 在服务端生成账号，记录返回的明文密码（仅显示一次）
puretun account add alice --duration 4h --expiry 720h --note "演示用户"
# Account: alice
# Password: kJ8h2XqL...（仅显示一次，请立即保存）

# 客户端建立 HTTP 隧道（本地 3000 端口）
ssh -R http:0:localhost:3000 alice@tunnel.example.com -p 42222
# 终端输出：
# Allocated port 80 for remote forward to localhost:3000
# HTTP tunnel: http://abc1234.tunnel.example.com

# 建立 TCP 隧道（本地 5432 端口）
ssh -R tcp:0:localhost:5432 alice@tunnel.example.com -p 42222
# 终端输出：
# Allocated port 41234 for remote forward to localhost:5432
# TCP tunnel: tunnel.example.com:41234

# SOCKS 出站代理（动态转发 -D，R-27）
ssh -D 1080 alice@tunnel.example.com -p 42222
# 让本地应用走 socks5://127.0.0.1:1080，即可通过服务器出口 IP 访问网络

# 一条连接同时暴露 HTTP + TCP（R-24）
ssh -R http:0:localhost:3000 -R tcp:0:localhost:5432 alice@tunnel.example.com -p 42222

# 鉴权说明：账号名放在 username 位置，密码为生成的随机密码
# 推荐 `-N` 保持纯隧道模式

# 账号管理
puretun account list
puretun account set-duration alice 8h
puretun account set-expiry alice 1440h
puretun account set-port alice 15432,15433  # 限制可用端口
puretun account set-password alice --password 'NewPass123'  # R-12 新增
puretun account revoke alice

# 会话管理
puretun session list
puretun session kick <id>
puretun session extend <id> 2h
```
