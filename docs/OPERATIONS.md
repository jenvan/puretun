# PureTun 操作手册

> 本手册对应当前 M0–M8 实现，包括现有 YAML、CLI 参数和认证行为。Web、SQLite 与多用户升级按 [PRD](PRD.md)、[TAD](TAD.md) 和 [编码计划](CODING_PLAN.md) 分阶段开发，届时逐项更新操作步骤。开发任务按 [编码计划的交接约定](CODING_PLAN.md#4-开发交接与任务指派) 指派，目标配置与认证行为以 PRD/TAD 为准。

本手册面向**运维 / 使用者**，覆盖 PureTun 的部署、配置、CLI 子命令与客户端使用。面向开发的架构细节见 `TAD.md`，需求清单见 `PRD.md`。

## 目录

1. [快速开始](#1-快速开始)
2. [配置文件](#2-配置文件)
3. [CLI 子命令总览](#3-cli-子命令总览)
4. [serve（启动服务端）](#4-serve启动服务端)
5. [init（生成默认配置）](#5-init生成默认配置)
6. [account（账号管理）](#6-account账号管理)
7. [session（会话管理）](#7-session会话管理)
8. [cert（证书管理）](#8-cert证书管理)
9. [stats（统计）](#9-stats统计)
10. [version](#10-version)
11. [客户端使用（OpenSSH）](#11-客户端使用openssh)
12. [全局 flag](#12-全局-flag)

---

## 1. 快速开始

```bash
# 1) 启动服务端（无配置文件 → 开放模式，任意账号密码可登录）
./bin/puretun serve

# 2) 生成默认配置文件（推荐先 init）
./bin/puretun init /tmp/puretun.yaml

# 3) 创建账号（密码自动生成，仅显示一次）
./bin/puretun account add alice --duration 4h --expiry 720h
# Account:  alice
# Password: kJ8h2XqL...（仅显示一次）

# 4) 客户端建立 HTTP 隧道
ssh -R http:0:localhost:3000 alice@tunnel.example.com -p 42222
```

## 2. 配置文件

### 2.1 加载优先级

1. `serve` 的 `-c/--config` 显式指定；
2. 未指定 → 二进制文件所在目录下的 `puretun.yaml`；
3. 仍不存在 → `/tmp/puretun.yaml`；
4. 以上均不存在 → 使用内置默认值（开放模式）。

> 优先级：`serve` CLI flag > YAML 配置 > 内置默认值。

### 2.2 配置字段

| 字段 | 类型 | 默认 | 说明 |
|------|------|------|------|
| `listen.ssh` | string | `:42222` | SSH 监听地址 |
| `listen.http` | string | `:80` | HTTP 反向代理监听地址 |
| `listen.https` | string | `:443` | HTTPS 反向代理监听地址 |
| `listen.admin_socket` | string | `/tmp/puretun.sock` | 管理 Unix socket 路径 |
| `host_key` | string | `/tmp/puretun_host_ed25519` | SSH 主机私钥路径（首次启动自动生成） |
| `domain.root` | string | `tunnel.example.com` | HTTP 隧道根域名 |
| `domain.subdomain_length` | int | 6 | 随机子域名长度（4~16） |
| `tcp_pool.range` | [int, int] | `[40000, 42222]` | TCP 隧道端口池区间 |
| `tcp_pool.exclude` | []int | `[]` | 自动分配时排除的端口 |
| `tls.certs[].cert` / `.key` | string | - | TLS 证书 / 私钥路径（SNI 多证） |
| `session.default_duration` | duration | `2h` | 会话默认时长，`0` 不过期 |
| `ratelimit.enabled` | bool | `true` | 鉴权频控开关 |
| `ratelimit.window` | duration | `1m` | 频控滑动窗口 |
| `ratelimit.max_attempts` | int | `10` | 窗口内最大尝试次数 |
| `ratelimit.ban_duration` | duration | `5m` | 超限封禁时长 |
| `egress.enabled` | bool | `true` | `ssh -D` SOCKS 出站代理开关 |
| `egress.dial_timeout` | duration | `10s` | 出站拨号超时 |
| `egress.deny_cidrs` | []string | `[]` | 拒绝访问的目标 CIDR，空 = 不限制 |
| `admin.http_enabled` | bool | `false` | HTTP 管理 API 开关（默认关闭） |
| `admin.http_listen` | string | - | HTTP 管理 API 监听地址 |
| `admin.admin_token_hash` | string | `""` | 管理 token 的 sha256 hex |
| `admin.ip_allowlist` | []string | - | 管理 API 来源 IP 白名单 |
| `account_defaults.default_expiry` | duration | `0s` | 新建账号默认有效期，`0` 永不过期 |
| `accounts` | []AccountEntry | - | 账号列表（空 = 开放模式） |

### 2.3 账号条目字段（`accounts[*]`）

| 字段 | 类型 | 说明 |
|------|------|------|
| `account` | string | SSH 登录用户名（唯一） |
| `value_hash` | string | `sha256(明文密码)` hex（落盘只存 hash） |
| `enabled` | bool | 是否启用（缺省 true） |
| `duration` | duration | 单次连接时长，`0` 不过期 |
| `fixed_subdomain` | string | 固定子域名（空则随机） |
| `allowed_ports` | []int | 允许的 TCP 端口，空 = 仅 `BindPort=0` 随机 |
| `expiry` | duration | 账号有效期（相对 `created_at`），`0` 永不过期 |
| `note` | string | 备注 |
| `created_at` | time | 创建时间 |

### 2.4 完整示例

```yaml
listen:
  ssh: ":42222"
  http: ":80"
  https: ":443"
  admin_socket: "/run/puretun/puretun.sock"

host_key: "/etc/puretun/host_ed25519"

domain:
  root: "tunnel.example.com"
  subdomain_length: 7

tcp_pool:
  range: [40000, 42222]
  exclude: []

tls:
  certs:
    - cert: "/etc/puretun/wildcard.pem"
      key:  "/etc/puretun/wildcard.key"

session:
  default_duration: 2h

ratelimit:
  enabled: true
  window: 1m
  max_attempts: 10
  ban_duration: 5m

egress:
  enabled: true
  dial_timeout: 10s
  deny_cidrs: []   # 例 ["10.0.0.0/8"] 防 SSRF

admin:
  http_enabled: false
  http_listen: "127.0.0.1:40000"
  admin_token_hash: ""
  ip_allowlist: ["127.0.0.1/32"]

account_defaults:
  default_expiry: 0s

accounts:
  - account: "alice"
    value_hash: "<sha256-hex>"
    enabled: true
    duration: 4h
    fixed_subdomain: "alice"
    allowed_ports: []
    expiry: 720h
    note: "Alice 演示"
    created_at: 2026-08-22T10:00:00+08:00
```

## 3. CLI 子命令总览

```
puretun
├── serve            # 启动服务端
├── init [path]      # 生成默认配置
├── version          # 打印版本
├── account          # 账号管理
│   ├── list
│   ├── add <account>
│   ├── revoke <account>
│   ├── set-duration <account> <duration|0>
│   ├── set-subdomain <account> <subdomain>
│   ├── set-port <account> [port...]
│   ├── set-expiry <account> <duration|0>
│   └── set-password <account> [--password <明文>]
├── session          # 会话管理
│   ├── list
│   ├── show <id>
│   ├── kick <id>
│   ├── extend <id> <duration>
│   └── shrink <id> <duration>
├── cert
│   └── reload
└── stats
```

## 4. serve（启动服务端）

```bash
puretun serve [flags]
```

| flag | 说明 | 覆盖的 YAML |
|------|------|-------------|
| `-c, --config` | 配置文件路径（默认自动发现，见 2.1） | - |
| `--ssh-listen` | SSH 监听 | `listen.ssh` |
| `--http-listen` | HTTP 监听 | `listen.http` |
| `--https-listen` | HTTPS 监听 | `listen.https` |
| `--tcp-port-min` | TCP 端口池下限 | `tcp_pool.range[0]` |
| `--tcp-port-max` | TCP 端口池上限 | `tcp_pool.range[1]` |
| `--root-domain` | 根域名 | `domain.root` |
| `--admin-socket` | admin Unix socket 路径 | `listen.admin_socket` |
| `--log-level` | `debug\|info\|warn\|error` | - |

```bash
# 示例
./bin/puretun serve -c /etc/puretun/config.yaml --ssh-listen :2222 --log-level debug
```

## 5. init（生成默认配置）

```bash
puretun init [path]
```

- 默认路径 `configs/puretun.yaml`（若存在则备份为 `<path>.bak.<timestamp>`）。
- 生成配置中 `ratelimit.enabled` 与 `egress.enabled` 均为 `true`。

## 6. account（账号管理）

### 6.1 list

```bash
puretun account list
```

列出所有账号（不含密码 hash 明文，仅账号属性）。

### 6.2 add

```bash
puretun account add <account> [--duration 2h] [--expiry 720h] [--subdomain alice] [--note "..."]
```

自动生成随机密码，落盘只存 `sha256`，**明文仅打印一次**。

| flag | 默认 | 说明 |
|------|------|------|
| `--duration` | `0` | 单次连接时长，`0` 不过期 |
| `--expiry` | `0` | 账号有效期，`0` 永不过期 |
| `--subdomain` | `""` | 固定子域名 |
| `--note` | `""` | 备注 |

> 同名账号再次 `add` 会**覆盖并重置密码**。

### 6.3 revoke

```bash
puretun account revoke <account>
```

删除账号，并立即踢掉该账号所有在线会话。

### 6.4 set-duration

```bash
puretun account set-duration <account> <duration|0>
```

设置账号单次连接时长（仅影响后续新建连接）。

### 6.5 set-subdomain

```bash
puretun account set-subdomain <account> <subdomain>
```

设置账号固定子域名。

### 6.6 set-port

```bash
puretun account set-port <account> [port...]
```

设置账号允许的 TCP 端口列表；不传端口则清空（回到仅 `BindPort=0` 随机）。

### 6.7 set-expiry

```bash
puretun account set-expiry <account> <duration|0>
```

设置账号有效期（`0` 永不过期）。

### 6.8 set-password

```bash
puretun account set-password <account> [--password <明文>]
```

重置账号密码。

| flag | 说明 |
|------|------|
| `--password` | 新密码明文；省略则自动生成并打印一次 |

```bash
# 自动生成
./bin/puretun account set-password alice
# Account:  alice
# Password: aB3...（仅显示一次）

# 指定明文
./bin/puretun account set-password alice --password 'MyStr0ng!Pass'
```

> 修改密码不影响该账号已有的在线连接（连接建立后不再校验密码变更）；新连接使用新密码。

## 7. session（会话管理）

操作单位为 `ConnSession`（一条 SSH 连接）。

### 7.1 list

```bash
puretun session list
```

列出在线会话（ID / token / remote / 起止时间 / 隧道数）。

### 7.2 show

```bash
puretun session show <id>
```

查看会话详情，含其所有隧道（`http` / `tcp` / `egress`）与流量统计。

### 7.3 kick

```bash
puretun session kick <id>
```

强制断开会话。

### 7.4 extend / shrink

```bash
puretun session extend <id> <duration>
puretun session shrink <id> <duration>
```

延长 / 缩短会话剩余时长。

## 8. cert（证书管理）

### 8.1 reload

```bash
puretun cert reload
```

按当前配置文件 `tls.certs` 列表热加载证书，不中断已有连接。

## 9. stats（统计）

```bash
puretun stats
```

输出 JSON：`active_sessions` 与按账号聚合的 `tokens`（含 `bytes_in` / `bytes_out`，其中 egress 出站流量计入对应账号）。

## 10. version

```bash
puretun version
# puretun dev (built unknown)
```

## 11. 客户端使用（OpenSSH）

零客户端：所有能力都用系统自带 `ssh` 表达。

### 11.1 HTTP 隧道（反向代理）

```bash
ssh -R http:0:localhost:3000 alice@tunnel.example.com -p 42222
# 终端输出：HTTP tunnel: http://<随机子域>.tunnel.example.com
```

HTTPS 同理：

```bash
ssh -R https:0:localhost:3000 alice@tunnel.example.com -p 42222
```

### 11.2 TCP 隧道

```bash
ssh -R tcp:0:localhost:5432 alice@tunnel.example.com -p 42222
# 终端输出：TCP tunnel: tunnel.example.com:<分配端口>
```

指定端口（须在账号 `allowed_ports` 内）：

```bash
ssh -R tcp:15432:localhost:5432 alice@tunnel.example.com -p 42222
```

### 11.3 同一连接多隧道

```bash
ssh -R http:0:localhost:3000 -R tcp:0:localhost:5432 alice@tunnel.example.com -p 42222
```

### 11.4 SOCKS 出站代理（动态转发 `-D`）

```bash
ssh -D 1080 alice@tunnel.example.com -p 42222
```

之后让本地应用走 `socks5://127.0.0.1:1080`，通过服务器出口 IP 访问网络。

### 11.5 无交互 / 后台运行

```bash
# 纯隧道模式（-N，不申请 session channel，最省资源）
sshpass -p "$PASSWORD" ssh -N -R http:0:localhost:3000 alice@tunnel.example.com -p 42222

# 需要看到子域名回显：保留 session channel 但不申请 pty
sshpass -p "$PASSWORD" ssh -T -R http:0:localhost:3000 alice@tunnel.example.com -p 42222
```

`~/.ssh/config` 示例：

```
Host tunnel
  HostName tunnel.example.com
  Port 42222
  User alice
  RequestTTY no
```

### 11.6 退出

无 pty 分配，`Ctrl+C` 直达 ssh 进程；或直接断开连接，服务端自动释放该连接的所有隧道。

> 服务端拒绝 `pty-req` / `exec`：
> - 交互终端下会提示 `PTY allocation request failed on channel 0`，属预期，隧道不受影响；加 `-T` / `-N` 可消除。
> - 显式 `-t` / `-tt` 会因 pty 申请失败被客户端视为致命错误而直接退出（OpenSSH 行为），请改用 `-T` 或 `-N`。
> - `ssh host <命令>` 会因 `exec` 被拒立即退出。

## 12. 全局 flag

| flag | 默认 | 说明 |
|------|------|------|
| `--socket` | `/tmp/puretun.sock` | admin Unix socket 路径（适用于 `account` / `session` / `cert` / `stats`） |

```bash
./bin/puretun --socket /run/puretun/puretun.sock account list
```
