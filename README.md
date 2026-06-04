# PureTun（纯洞）

零客户端 SSH 内网穿透服务。用户只需系统自带的 `ssh` 命令，无需安装任何客户端。

## 快速上手

```bash
# 服务端生成账号（明文密码仅显示一次）
puretun account add alice --duration 4h --note "alice 演示"
# Account:  alice
# Password: kJ8h2XqL...

# 客户端建立 HTTP 隧道（推荐：BindAddr=http，BindPort=0）
ssh -R http:0:localhost:3000 alice@tunnel.example.com
# Password: kJ8h2XqL...
# Allocated port 80 for remote forward to localhost:3000
# HTTP tunnel: https://abc1234.tunnel.example.com   ← 完整 URL（无 -N 模式下可见）

# 兼容写法：直接指定 listen.http 端口（默认 80）
ssh -R 80:localhost:3000 alice@tunnel.example.com

# TCP 隧道
ssh -R 0:localhost:5432 alice@tunnel.example.com
# Allocated port 15432 for remote forward to localhost:5432

# 后台运行（-N，不开 session channel）
ssh -N -R http:0:localhost:3000 alice@tunnel.example.com &
# 此时只能看到 "Allocated port 80"，完整 URL 需要：
puretun session list

# 退出隧道：直接 Ctrl+C 即可（无 pty，SIGINT 直达 ssh 进程）
```

## 安装

```bash
go install github.com/jenvan/puretun/cmd/puretun@latest
# 或直接构建
make build
```

## 配置文件

```yaml
listen:
  ssh: ":22"
  http: ":80"
  https: ":443"
  admin_socket: "/tmp/puretun.sock"   # 默认开发友好；生产建议 /run/puretun/puretun.sock

host_key: "/etc/puretun/host_ed25519"  # 首次启动自动生成

domain:
  root: "tunnel.example.com"
  subdomain_length: 7

# 客户端 BindPort 命中 listen.http / listen.https 端口 → HTTP 模式；其他 → TCP 模式

tcp_pool:
  range: [10000, 20000]
  exclude: []                          # 普通用户自动分配跳过；token FixedPort 仍可显式占用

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

admin:
  http_enabled: false
  admin_token_hash: ""   # 管理端独立 token（与业务 token 隔离）
  ip_allowlist: ["127.0.0.1/32"]

accounts:
  - account: "alice"              # SSH 用户名
    value_hash: "<sha256-hex>"    # sha256(token)，由 `token add` 自动生成
    duration: 4h                  # 0 表示不过期
    fixed_subdomain: "alice"      # 可选；空则随机
    note: "Alice 演示"
  - account: "bob"
    value_hash: "<sha256-hex>"
    duration: 0
    fixed_port: 15432
    note: "Bob 数据库"
```

## CLI 命令

```
puretun serve [-c config] [--ssh-listen :22] [--http-listen :80]
              [--https-listen :443] [--tcp-port-min 10000] [--tcp-port-max 20000]
              [--admin-socket /tmp/puretun.sock]
              [--log-level debug|info|warn|error]

# Token 管理（按 account 操作）
puretun token list
puretun token add <account> [--duration 2h] [--subdomain alice] [--port 15432] [--note "..."]
# → 输出 Account + Password（密码一次性显示）
puretun token revoke <account>
puretun token set-duration <account> <duration|0>
puretun token set-subdomain <account> <subdomain>
puretun token set-port <account> <port|0>

# 会话管理
puretun session list
puretun session show <id>
puretun session kick <id>
puretun session extend <id> <duration>
puretun session shrink <id> <duration>

# 证书热加载
puretun cert reload

# 统计
puretun stats

# 全局 flag
puretun --socket /tmp/puretun.sock <subcommand>
```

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
  -p 22:22 -p 80:80 -p 443:443 \
  -v /etc/puretun:/etc/puretun:ro \
  -v /var/run:/var/run \
  puretun
```

## 鉴权说明

账号（`account`）为 SSH 用户名，密码（`token`）为 `puretun token add` 生成的随机字符串：

```bash
ssh -R 80:localhost:3000 alice@tunnel.example.com
# Password: <token>
```

使用 `sshpass` 实现无交互：
```bash
sshpass -p "$TOKEN" ssh -R 80:localhost:3000 alice@tunnel.example.com
```

或写入 `~/.ssh/config`：
```
Host tunnel
  HostName tunnel.example.com
  User alice
  RequestTTY no
```
然后 `SSH_ASKPASS_REQUIRE=force SSH_ASKPASS=echo sshpass -p "$TOKEN" ssh -R 80:localhost:3000 tunnel`。

## 架构要点

- SSH 服务端（`golang.org/x/crypto/ssh`）在鉴权阶段从 username 取 token；`PasswordCallback` 忽略密码字段。
- HTTP/HTTPS L7 反代：`httputil.ReverseProxy` 自定义 `DialContext` 走 SSH `forwarded-tcpip` 通道；TLS 在服务端终止，客户端只需明文 HTTP。
- 支持单 SSH 连接多条隧道（`-R -R`），到期定时器作用于整条连接。
- 所有状态（包括 token 列表）通过单个 YAML 文件管理，无数据库；token CRUD 走原子写（tmp + rename）。
- 管理面通过 Unix socket（权限 0600）暴露，CLI 子命令通过 JSON over HTTP 调用，与可选 HTTP 管理 API 共用同一组 handler。
