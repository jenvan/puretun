# PureTun（纯洞）

> 本文描述当前 M0–M8 实现与操作。2026-12-12 已整理 Web 应用升级方案，M9–M16 待开发，目标需求见 [PRD](docs/PRD.md)，技术方案见 [TAD](docs/TAD.md)，交付顺序及开发交接见 [编码计划](docs/CODING_PLAN.md#4-开发交接与任务指派)。正文中的开放模式、YAML 账号和现有监听参数属于当前基线，目标升级以 PRD/TAD 为准。

零客户端 SSH 内网穿透服务。用户只需系统自带的 `ssh` 命令，无需安装任何客户端二进制。

## 特性

- **零客户端**：标准 OpenSSH `ssh -R` 即可建立 HTTP / TCP 隧道
- **HTTP/HTTPS 反向代理**：自动分配二级域名、TLS 服务端终止、SNI 多证 + 热加载、WebSocket / SSE 透传
- **TCP 隧道**：动态端口池分配、账号级允许端口列表
- **SOCKS 出站代理**：`ssh -D` 动态转发，借服务器出口 IP 访问网络（`egress` 可开关 + `deny_cidrs` 兜底）
- **多隧道单连接**：单条 SSH 连接支持多个 `-R`，到期定时器作用于整条连接
- **账号管理**：sha256 密码 hash 落盘、账号有效期、固定子域、允许端口
- **管理面**：Unix socket CLI 优先（`account` / `session` / `cert` / `stats`）
- **生产就绪**：滑动窗口频控、原子写配置、单二进制部署

## 快速上手

```bash
# 1. 无配置文件直接启动（开放模式：任意账号密码可登录，方便本地测试）
./bin/puretun serve
# 默认监听 :42222 (SSH), :80 (HTTP), :443 (HTTPS)；TCP 池 [40000, 42222]

# 2. 或先生成默认配置文件（已存在则备份为 *.bak.<timestamp>）
./bin/puretun init configs/puretun.yaml

# 3. 服务端创建账号（密码自动生成，仅显示一次）
./bin/puretun account add alice --duration 4h --expiry 720h --note "Alice 演示"
# Account:  alice
# Password: kJ8h2XqL...

# 4. 更改账号密码（不传 --password 则自动生成）
./bin/puretun account set-password alice --password 'MyStr0ng!Pass'
# Account:  alice
# Password: MyStr0ng!Pass（仅显示一次）

# 4. 客户端建立 HTTP 隧道（推荐 BindAddr=http 语法）
ssh -R http:0:localhost:3000 alice@tunnel.example.com -p 42222
# Password: kJ8h2XqL...
# Allocated port 80 for remote forward to localhost:3000
# HTTP tunnel: http://abc1234.tunnel.example.com

# 5. TCP 隧道（动态端口）
ssh -R tcp:0:localhost:5432 alice@tunnel.example.com -p 42222
# Allocated port 41234 for remote forward to localhost:5432
# TCP tunnel: tunnel.example.com:41234

# 6. 同一连接多隧道
ssh -R http:0:localhost:3000 -R tcp:0:localhost:5432 alice@tunnel.example.com -p 42222

# 7. SOCKS 出站代理（动态转发 -D）：本地起 1080 端口，借服务器访问网络
ssh -D 1080 alice@tunnel.example.com -p 42222
# 之后让任意支持 SOCKS5 的应用走 socks5://127.0.0.1:1080

# 退出：Ctrl+C 即可（无 pty 分配，SIGINT 直达 ssh 进程）
# 注：服务端拒绝 pty-req / exec：交互终端会提示 "PTY allocation request failed on channel 0"
#     （隧道不受影响）；显式 -t/-tt 会因 pty 失败直接退出，请用 -T（保留回显）或 -N（纯隧道）；
#     `ssh <命令>` 会因 exec 被拒立即退出。
```

## 安装

```bash
# 本地构建（自动选择当前平台）
make build

# 交叉编译 Linux x86_64 静态二进制（部署服务器用）
make build-linux

# 通过 go install
go install github.com/jenvan/puretun/cmd/puretun@latest
```

## 配置文件

```yaml
# 由 `puretun init` 生成
listen:
  ssh: ":42222"
  http: ":80"
  https: ":443"
  admin_socket: "/tmp/puretun.sock"   # 生产建议 /run/puretun/puretun.sock

host_key: "/tmp/puretun_host_ed25519"  # 首次启动自动生成

domain:
  root: "tunnel.example.com"
  subdomain_length: 7

# 客户端 BindPort 命中 listen.http / listen.https 端口 → HTTP 模式；其他 → TCP 模式
# 也可使用 BindAddr="http"/"https" 显式触发 HTTP 模式

tcp_pool:
  range: [40000, 42222]
  exclude: []

tls:
  certs:
    - cert: "/etc/puretun/wildcard.pem"
      key:  "/etc/puretun/wildcard.key"

session:
  default_duration: 2h   # 0 表示不过期

ratelimit:
  enabled: true
  window: 1m
  max_attempts: 10
  ban_duration: 5m

# ssh -D 动态转发（SOCKS 出站代理）
egress:
  enabled: true         # 全局开关，默认开启；false 则拒绝所有 direct-tcpip
  dial_timeout: 10s     # 出站拨号超时
  deny_cidrs: []        # 拒绝访问的目标 CIDR；空 = 不限制（防 SSRF 可选）

admin:
  http_enabled: false
  admin_token_hash: ""   # 管理 token 的 sha256 hex（与业务账号完全隔离）
  ip_allowlist: ["127.0.0.1/32"]

account_defaults:
  default_expiry: 0s     # 新建账号默认有效期；0=永不过期

# 空 accounts 列表 = 开放模式（任意账号密码可登录）
accounts:
  - account: "alice"
    value_hash: "<sha256-hex>"      # sha256(随机密码)，由 `account add` 自动生成
    enabled: true
    duration: 4h                     # 单次连接时长，0 表示不过期
    fixed_subdomain: "alice"         # 可选，空则随机
    allowed_ports: []                # 客户端可使用的 TCP 端口；空 = 仅允许 BindPort=0
    expiry: 720h                     # 账号有效期（30 天），0 = 永不过期
    note: "Alice 演示"
  - account: "bob"
    value_hash: "<sha256-hex>"
    allowed_ports: [15432, 15433]    # Bob 仅允许使用这两个端口
    note: "Bob 数据库直连"
```

## CLI 命令

```bash
# 进程
puretun serve [-c config] [--ssh-listen :42222] [--http-listen :80]
              [--https-listen :443] [--tcp-port-min 40000] [--tcp-port-max 42222]
              [--root-domain tunnel.example.com]
              [--admin-socket /tmp/puretun.sock]
              [--log-level debug|info|warn|error]
puretun init [path]              # 生成默认配置（已存在则备份）
puretun version

# 账号管理
puretun account list
puretun account add <name> [--duration 2h] [--expiry 720h] [--subdomain alice] [--note "..."]
# → 输出 Account + Password（密码一次性显示，立即保存）
puretun account revoke <name>
puretun account set-duration <name> <duration|0>
puretun account set-expiry <name> <duration|0>
puretun account set-subdomain <name> <subdomain>
puretun account set-port <name> <port1,port2,...>
puretun account set-password <name> [--password <明文>]
# → 不传 --password 则自动生成并打印一次

# 会话管理（操作单位为 ConnSession）
puretun session list
puretun session show <id>
puretun session kick <id>
puretun session extend <id> <duration>
puretun session shrink <id> <duration>

# 证书热加载（不中断已有连接）
puretun cert reload

# 统计
puretun stats

# 全局 flag
puretun --socket /tmp/puretun.sock <subcommand>
```

## 鉴权与连接

账号名（`account`）写在 SSH **username 位置**，密码为 `account add` 生成的随机字符串：

```bash
ssh -R http:0:localhost:3000 alice@tunnel.example.com -p 42222
# Password: <随机密码>
```

无交互方式（`sshpass`）：

```bash
sshpass -p "$PASSWORD" ssh -R http:0:localhost:3000 alice@tunnel.example.com -p 42222
```

或 `~/.ssh/config`：

```
Host tunnel
  HostName tunnel.example.com
  Port 42222
  User alice
  RequestTTY no
```

然后 `sshpass -p "$PASSWORD" ssh -R http:0:localhost:3000 tunnel`。

## 部署

### systemd

```bash
sudo cp deploy/puretun.service /etc/systemd/system/
sudo systemctl enable --now puretun
```

### Docker

```bash
docker build -t puretun .
docker run -d \
  -p 42222:42222 -p 80:80 -p 443:443 \
  -v /etc/puretun:/etc/puretun:ro \
  -v /var/run:/var/run \
  puretun
```

## 架构要点

- **SSH 接入层**：`PublicKeyCallback` 强制失败 → 客户端回退 password；`PasswordCallback` 校验 `sha256(password)==value_hash` + `enabled` + `!IsExpired()`；空 accounts 列表 = 开放模式。
- **HTTP/HTTPS L7 反代**：`httputil.ReverseProxy` 自定义 `DialContext` 走 SSH `forwarded-tcpip` 通道；TLS 在服务端终止，客户端只需提供明文 HTTP；WebSocket / SSE / HTTP/2 over TLS 自动透传。
- **forwarded-tcpip 关键约束**：通道 `ConnectedAddr` 必须使用客户端原始 `BindAddr`（如 "http"、"https"、"tcp"），否则 OpenSSH 客户端拒绝（"administratively prohibited"）。
- **多隧道单连接**：单条 SSH 连接支持多个 `tcpip-forward`（R-24），数据模型 `ConnSession`（连接级）+ `TunnelBinding`（隧道级），到期定时器作用于整条连接。
- **SOCKS 出站代理**：`ssh -D` 走 `direct-tcpip` 通道，服务端 `net.Dial` 目标并双向桥接；每条连接聚合一条 `egress` 隧道用于流量统计（`session show` / `stats` 可见），`egress.enabled` 全局开关、`egress.deny_cidrs` 可选目标限制。
- **配置即真理**：所有持久状态（含账号 hash 列表）通过单个 YAML 文件管理，无数据库；CRUD 走原子写（tmp + rename + 进程内 mutex）。
- **管理面隔离**：Unix socket（权限 0600）暴露 CLI；HTTP API 默认关闭，开启需配置 `admin_token_hash` + IP 白名单。

## 文档

- [产品需求（PRD）](docs/PRD.md)：产品定位与编号化需求清单
- [技术架构（TAD）](docs/TAD.md)：模块职责、关键流程、配置示例
- [编码计划（CODING_PLAN）](docs/CODING_PLAN.md)：里程碑式编码计划与测试策略
- [资源评估（ASSETS）](docs/ASSETS.md)：ghostty-web、noVNC、IronRDP 体积与交付方案
- [操作手册（OPERATIONS）](docs/OPERATIONS.md)：CLI 子命令与参数文档、客户端使用
- [变更日志（CHANGELOG）](docs/CHANGELOG.md)：所有代码相关变更追溯
