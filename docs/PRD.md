# PureTun 产品需求文档（PRD）

## 1. 产品定位

PureTun（纯洞）是一个**零客户端**内网穿透服务。用户仅需系统自带的 `ssh` 命令即可将本地 HTTP 或 TCP 服务暴露到公网，无需安装任何专用客户端。

## 2. 目标用户

- 开发者：快速向外部演示本地 Web 服务或调试 Webhook 回调。
- 运维 / 临时调试：在受限网络环境中将内网端口安全暴露到跳板机。
- 小团队：共享一组 token 来管理多条隧道。

## 3. 核心需求

### 3.1 隧道建立

| 编号 | 需求 | 说明 |
|------|------|------|
| R-01 | 客户端零安装 | 仅用 `ssh -R` 建立隧道 |
| R-02 | Token 鉴权 | Token 写在 SSH **username 位置**（`ssh -R ... <token>@host`），密码字段任意；服务端比对 `sha256(conn.User())` 与配置中的 `value_hash`。一个 token 同时只允许**一条 SSH 连接** |
| R-03 | 类型判定 | 客户端 `BindPort` 命中 `listen.http` 或 `listen.https` 端口 → HTTP 模式；否则 → TCP 模式 |
| R-04 | HTTP 子域分配 | 随机分配 6-8 位无歧义字符二级域名 |
| R-05 | TCP 端口分配 | 在可配置范围（默认 10000-20000）中取空闲端口；自动分配跳过 `listen.http/https` 端口与 `tcp_pool.exclude` 列表（token 固定端口除外） |
| R-06 | HTTPS 证书 | 服务端 443 端口绑定 TLS 证书，**TLS 在服务端终止**，向客户端转发明文 HTTP；证书支持 SNI 多证 + 热加载 |
| R-21 | 客户端回显 | 隧道建立后，分配的子域/端口信息在客户端终端可见（通过 session channel stderr 输出） |
| R-19 | 固定子域 | 管理员可为指定 token 预绑定固定二级域名，连接时优先使用 |
| R-20 | 固定 TCP 端口 | 管理员可为指定 token 预绑定固定 TCP 端口，连接时优先使用（允许落在 `listen.http/https` 端口或 `tcp_pool.exclude` 列表内） |
| R-22 | 监听参数可配 | `serve` 子命令支持通过 CLI flag 或 YAML 指定 sshd / http / https 监听端口及 TCP 端口范围；CLI 优先级高于配置文件 |
| R-23 | 鉴权频控 | 同一来源 IP 在滑动时间窗口内（默认 1 分钟）的认证尝试上限可配（默认 10 次），超限后短暂封禁；配置项可通过 YAML 调整 |
| R-24 | 多隧道单连接 | 单条 SSH 连接（一次 token 鉴权）支持多个 `tcpip-forward` 请求；连接断开时所有隧道一并释放，到期定时器作用于整条连接 |

### 3.2 生命周期管理

| 编号 | 需求 | 说明 |
|------|------|------|
| R-07 | 默认时长 | 隧道有全局默认时长（如 2h），到期自动断连 |
| R-08 | Token 级时长覆盖 | 管理员可为每个 token 单独配置时长，`0` 表示不过期 |
| R-09 | 会话续期/缩短 | 管理员可对在线会话动态续期或提前断连 |
| R-10 | 资源释放 | 到期 / 强制断开 / 客户端断开 三种路径均触发端口与子域释放 |

### 3.3 管理面

| 编号 | 需求 | 说明 |
|------|------|------|
| R-11 | CLI 子命令优先 | 管理操作首选 CLI，HTTP API 作为辅助 |
| R-12 | Token CRUD | `token add`（自动生成密码、打印明文一次、存 sha256）/ list / show / revoke / set-duration / **set-subdomain / set-port / clear-subdomain / clear-port** |
| R-13 | Session 管理 | list / show / kick / extend / shrink |
| R-14 | 证书管理 | list / reload |
| R-15 | 状态与统计 | 在线隧道数、流量 Top token、证书有效期 |

### 3.4 数据存储

| 编号 | 需求 | 说明 |
|------|------|------|
| R-16 | 纯 YAML 配置 | 所有持久化状态（含 token hash 列表）通过 YAML 文件管理，无数据库；运行时关键监听端口可被 CLI flag 覆盖 |
| R-17 | 原子写入 | 配置变更走 tmp + rename 确保不出现半写文件 |
| R-18 | 热加载 | `puretun reload` 或 SIGHUP 触发运行时重载配置 |

## 4. 非功能需求

- 并发：每 SSH 连接 + 每外部连接各一个 goroutine，支持至少 1000 并发隧道。
- 安全：拒绝 shell / exec 请求；token 独占连接防止横向串扰。
- 可观测：结构化日志、按 token 流量统计。
- 部署：单二进制、无外部依赖、支持 systemd / Docker 运行。

## 5. 用户交互示例

```bash
# 在服务端先生成 token，记录返回的明文（仅显示一次）
puretun token add --duration 4h --note "alice 演示"
# Token: kJ8h2XqL...（仅显示一次，请立即保存）

# 客户端建立 HTTP 隧道（本地 3000 端口）
ssh -R 80:localhost:3000 kJ8h2XqL...@tunnel.example.com
# 终端输出：HTTP tunnel: https://abc1234.tunnel.example.com

# 建立 TCP 隧道（本地 5432 端口，必须用 -R 0:）
ssh -R 0:localhost:5432 kJ8h2XqL...@tunnel.example.com
# 终端输出：TCP tunnel: tunnel.example.com:15432

# 一条连接同时暴露 HTTP + TCP（R-24）
ssh -R 80:localhost:3000 -R 0:localhost:5432 kJ8h2XqL...@tunnel.example.com

# 鉴权说明：token 放在 username 位置，密码任意；
# 推荐 `-N` 保持纯隧道模式，避免 OpenSSH 弹密码 prompt 时输入回显

# 管理
puretun token list
puretun session kick <id>
puretun token set-duration <hash> 4h
```
