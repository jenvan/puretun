# PureTun 技术架构文档（TAD）

## 1. 架构总览

```
                     ┌──────────────────────────────────────────┐
  外部用户 (HTTP/S) ─▶│ :80/:443  HTTP 反向代理（按 Host 路由）   │
                     └────────────────┬─────────────────────────┘
                                      │
  外部用户 (TCP)  ──▶ :动态端口 ─────┤   会话注册表
                                      │   (sessionID ⇄ subdomain/port,
                                      │    token, channel, traffic, expiresAt)
  ssh -R 客户端  ──▶ :22  SSH 服务 ──┘
                     (token 鉴权 + tcpip-forward 处理)

  CLI / HTTP API ──▶ Unix Socket / :管理端口 ──▶ 同一组 Handler
```

单进程 Go 程序，对外暴露 5 类监听：SSH (22)、HTTP (80)、HTTPS (443)、TCP 动态池、管理 API（Unix socket + 可选 HTTP）。

## 2. 模块划分

| 包路径 | 职责 |
|--------|------|
| `cmd/puretun` | 主入口；CLI 解析；区分 `serve` 与客户端子命令 |
| `internal/config` | YAML 加载、原子写、SIGHUP 重载、字段校验 |
| `internal/sshd` | SSH 服务端、token 认证、`tcpip-forward` 处理 |
| `internal/proxy/http` | 80/443 监听、TLS 管理、Host 路由 |
| `internal/proxy/tcp` | 端口池、TCP 监听器生命周期 |
| `internal/session` | `Token` / `Session` 数据结构、注册表、定时器 |
| `internal/admin` | CLI ↔ daemon RPC（基于 Unix socket）、HTTP API、handler 复用 |
| `internal/util` | 子域生成器、流量统计、日志包装 |

## 3. 核心数据结构

一条 SSH 连接（一次 token 鉴权）下可承载多个 `tcpip-forward` 隧道（R-24），故模型拆为 `ConnSession`（连接级）+ `TunnelBinding`（隧道级）两层。

```go
type Token struct {
    Value           string        // token 字符串（YAML 中存 hash，运行时只比对）
    Enabled         bool
    Duration        time.Duration // 0 = 不过期；覆盖全局默认
    FixedSubdomain  string        // 空 = 随机分配
    FixedPort       int           // 0 = 动态分配；>0 优先使用，允许落在 HTTP 集合内
    Note            string
    CreatedAt       time.Time
}

type ConnSession struct {
    ID         string
    Token      string
    RemoteAddr string
    StartedAt  time.Time
    ExpiresAt  time.Time   // 零值 = 不过期；作用于整条 SSH 连接
    sshConn    ssh.Conn
    cancel     context.CancelFunc
    timer      *time.Timer
    bindings   []*TunnelBinding // 该连接持有的所有隧道
    mu         sync.Mutex       // 保护 bindings 与 Close 幂等
}

type TunnelBinding struct {
    ID        string
    ConnID    string
    Type      TunnelType  // HTTP | TCP
    Subdomain string      // HTTP 模式
    Port      int         // TCP 模式
    BytesIn   atomic.Int64
    BytesOut  atomic.Int64
    listener  net.Listener // 仅 TCP 模式持有
}

type Registry struct {
    mu          sync.RWMutex
    conns       map[string]*ConnSession
    byToken     map[string]*ConnSession   // 一 token 一连接（R-02）
    bySubdomain map[string]*TunnelBinding // 全局唯一
    byPort      map[int]*TunnelBinding    // 全局唯一
}
```

`ConnSession.Close()` 必须幂等：停定时器 → 关闭所有 binding 的 listener → 关闭 sshConn → 从注册表所有索引中摘除 binding 与 conn。所有清理路径（到期、kick、客户端断开）汇总到此函数。

## 4. 关键流程

### 4.1 SSH 鉴权与连接建立

1. **频控前置**：连接到达 sshd 监听端口，先经 `internal/util/ratelimit` 检查 IP 是否在封禁期内（R-23）。
2. **`PublicKeyCallback`**：一律返回失败，强制客户端回退到 password 认证。
3. **`PasswordCallback`**：忽略 password 字段，从 `conn.User()` 取 token 明文：
   - 频控计数 +1。
   - `sha256(conn.User())` 在配置 `value_hash` 列表中查不到 / token 已 disable → 返回认证失败。
   - 该 token 已有在线 `ConnSession` → 拒绝（R-02）。
   - 通过则记录 token 上下文（通过 `Permissions.Extensions`）。
4. **不注册** `KeyboardInteractiveCallback`，避免协议层探测。
5. 连接握手完成后，创建 `ConnSession`，计算 `ExpiresAt = now + (token.Duration or globalDefault)`，启动 `time.AfterFunc` 关闭整条 sshConn。
6. 拒绝该连接发起的 `exec` / `shell` / `pty-req`，但**接受 session channel 本身**（用于 stderr 回显，R-21）。

### 4.2 隧道建立（每个 tcpip-forward）

客户端可在同一 SSH 连接上发起多个 `tcpip-forward`（R-24），每次执行：

1. 解析 `BindPort`：
   - 命中 `listen.http` 或 `listen.https` 解析出的端口 → HTTP 模式。
   - 否则 → TCP 模式。
2. **HTTP 分配**：
   - 若 `token.FixedSubdomain != ""` 且未被占用 → 使用固定子域；占用则拒绝该 forward。
   - 否则随机生成 6-8 位无歧义子域，碰撞重试最多 5 次后失败拒绝。
3. **TCP 分配**：
   - 若 `token.FixedPort != 0`：必须空闲；客户端 `BindPort` 须为 `0` 或与 `FixedPort` 完全一致，否则拒绝（避免静默重映射）。
   - 否则要求客户端 `BindPort == 0`（动态分配），在端口池中取空闲端口、排除 HTTP 集合。客户端非 0 且未匹配固定端口的请求一律拒绝。
4. 创建 `TunnelBinding`，注册到 `Registry`，挂到 `ConnSession.bindings`。
5. **应答 `tcpip-forward`**：TCP 模式回填实际分配端口；HTTP 模式回填客户端传入的 `BindPort`（保持协议合规）。
6. **客户端回显**：通过 session channel 的 stderr 输出：
   - HTTP：`HTTP tunnel: https://<subdomain>.<root_domain>`
   - TCP：`TCP tunnel: <root_domain>:<port>`
   - 若客户端用 `-N` 未打开 session channel，仅记录服务端日志。

### 4.3 HTTP / HTTPS 请求转发

**TLS 在服务端终止，客户端只需提供本地明文 HTTP 服务**（R-06）。80 与 443 共用同一套 L7 反代：

1. 80 监听器：明文 HTTP；443 监听器：外层套 `crypto/tls`，按 SNI 选证书。
2. `httputil.ReverseProxy` + 自定义 `Director`：取 `r.Host` → 注册表查 `bySubdomain` → 拿到对应 `TunnelBinding` 与 `ConnSession`。
3. `Transport.DialContext` 自定义为 `ssh.Conn.OpenChannel("forwarded-tcpip", payload)`，把 SSH 通道当 `net.Conn` 用。
4. WebSocket / SSE / `Upgrade` 由 `ReverseProxy` 自动透传（Go 1.20+ 支持）。
5. 字节计入 `TunnelBinding.BytesIn/Out`。
6. 客户端 → 服务端段保留 HTTPS / HTTP/2，服务端 → 客户端段降级为明文 HTTP/1.1（这是与 ngrok 一致的标准模型）。

### 4.4 TCP 转发

1. 动态/固定端口监听器 `Accept` 新连接。
2. 每个外部连接发起 `OpenChannel("forwarded-tcpip", payload)` 并双向 `io.Copy`，支持 half-close。
3. 字节计入 `TunnelBinding.BytesIn/Out`。

### 4.5 时长控制

- 全局默认在 YAML 中：`session.default_duration: 2h`。
- Token 级覆盖：`tokens[*].duration: 4h`（`0` 不过期）。
- 优先级：`token.duration > global.default`。
- 定时器作用于整条 `ConnSession`（含其所有 binding）；CLI/API 修改 token duration 仅影响新建连接。
- 续期 / 缩短：调整定时器与 `ExpiresAt`，作用于在线连接。

### 4.6 资源释放

`ConnSession.Close()` 幂等执行：
1. CAS 进入 closing 状态，第二次调用直接 return。
2. 停止定时器。
3. 遍历 `bindings`：关闭 listener（TCP）、从 `bySubdomain/byPort` 摘除。
4. 关闭 sshConn，触发 in-flight `forwarded-tcpip` 通道收尾（half-close + 等待 `io.Copy` 退出）。
5. 从 `conns / byToken` 摘除，释放 token 独占。

到期、`session kick`、客户端主动断开 三路径均收敛到此函数。

## 5. 配置文件示例

```yaml
# /etc/puretun/config.yaml
listen:
  ssh: ":22"
  http: ":80"
  https: ":443"
  admin_socket: "/tmp/puretun.sock"   # 默认开发友好；生产建议 /run/puretun/puretun.sock

domain:
  root: "tunnel.example.com"
  subdomain_length: 7

# 客户端 BindPort 命中 listen.http / listen.https 解析端口 → HTTP 模式（R-03）。
# tcp_pool.exclude 是普通用户自动分配的排除项，token FixedPort 不受此约束。

tcp_pool:
  range: [10000, 20000]
  exclude: []  # 普通用户自动分配跳过；token FixedPort 仍可显式占用

tls:
  certs:
    - cert: "/etc/puretun/certs/wildcard.pem"
      key:  "/etc/puretun/certs/wildcard.key"

session:
  default_duration: 2h

ratelimit:
  enabled: true
  window: 1m
  max_attempts: 10
  ban_duration: 5m

admin:
  http_enabled: false
  http_listen: "127.0.0.1:9000"
  admin_token_hash: ""   # sha256 hex；与业务 token 完全隔离
  ip_allowlist: ["127.0.0.1/32"]

tokens:
  - value_hash: "<sha256-hex>"           # 由 `puretun token add` 自动生成；明文仅显示一次
    duration: 4h                         # 0 表示不过期
    fixed_subdomain: "alice"             # 可选；为空则随机
    note: "Alice 演示"
  - value_hash: "<sha256-hex>"
    duration: 0
    enabled: true
    fixed_port: 15432                    # 可选；允许落在 listen.http/https 端口或 tcp_pool.exclude 列表内
    note: "Bob 数据库直连"
```

## 6. CLI ↔ Daemon 通信

- 走本地 Unix socket（默认 `/tmp/puretun.sock`，可由 `--admin-socket` flag 或 `listen.admin_socket` 配置覆盖；生产建议 `/run/puretun/puretun.sock` 配合 systemd），权限 `0600`。
- 协议采用 JSON over HTTP，handler 与对外 HTTP API 复用同一套实现，CLI 只是另一个调用方。
- CLI 子命令清单：
  - `serve` / `version`
  - `token add`（自动生成密码 + sha256 hash 写入）/ `list` / `revoke` / `set-duration` / `set-subdomain` / `set-port`
  - `session list` / `show` / `kick` / `extend` / `shrink`
  - `cert reload`
  - `stats`

## 7. 配置原子写策略

1. 读取当前 YAML 到内存。
2. 修改后序列化到同目录 `config.yaml.tmp`。
3. `os.Rename` 原子替换。
4. 持有进程内 `sync.Mutex`，避免并发写竞争。
5. 与运行中状态同步：写完成后立即热加载（无需 SIGHUP）。

## 8. 安全与边界

- SSH 服务**接受 session channel**（用于 stderr 回显，R-21），但拒绝 `exec` / `shell` / `pty-req` 请求。
- **预鉴权防护**：握手超时（10s）、单 IP 并发握手数上限、全局 in-flight 连接上限，避免握手洪水耗尽。
- **Token 落盘存 hash**（sha256 hex，由 `puretun token add` 自动生成 24 字节随机明文 + 计算 hash），创建时由 CLI 打印一次明文，原文不入磁盘。
- **管理面 token 与业务 token 完全隔离**：`admin.admin_token_hash` 独立配置；HTTP 管理 API 默认关闭，开启时强制 token + IP 白名单。
- 管理 socket 默认 `0600`，仅本机访问。
- 子域池避免易混淆字符（去掉 `0/o/1/l/I`）。
- TCP 端口分配「随机 + 探测可用」，自动分配跳过 `listen.http/https` 端口与 `tcp_pool.exclude` 列表，token `FixedPort` 不受约束。

## 9. 鉴权频控

`internal/sshd` 在 `PasswordCallback` 之前接入 `internal/util/ratelimit`：

- 数据结构：`map[string]*window`，key 为 `RemoteAddr().IP`（去端口）。
- 窗口算法：滑动窗口计数（`time.Time` 列表 + 旧值剔除），无外部依赖；过期窗口由懒清理 + 后台 goroutine 定期 GC 兜底。
- 配置：
  ```yaml
  ratelimit:
    enabled: true
    window: 1m
    max_attempts: 10
    ban_duration: 5m   # 触发封禁后的拒绝时长
  ```
- 命中策略：当前窗口内尝试数 ≥ `max_attempts` → 直接拒绝认证（返回认证失败），并写入 `bans[ip] = expireAt`；后续连接若 `now < expireAt` 立即拒绝。
- 成功认证不重置计数（避免破解者用一次成功掩盖多次失败），但封禁期满后窗口自然衰减。
- 仅作用于 SSH 服务端口；HTTP / TCP 反向代理路径不计入。

## 10. 启动参数与配置优先级

`serve` CLI flag > YAML 配置 > 内置默认值。受影响字段（覆盖 R-22）：

| flag | YAML key | 默认值 |
|------|----------|--------|
| `--ssh-listen` | `listen.ssh` | `:22` |
| `--http-listen` | `listen.http` | `:80` |
| `--https-listen` | `listen.https` | `:443` |
| `--tcp-port-min` | `tcp_pool.range[0]` | `10000` |
| `--tcp-port-max` | `tcp_pool.range[1]` | `20000` |

`internal/config` 加载流程：load YAML → apply env → apply CLI flags → validate → freeze。

## 11. 风险与未决项

- **HTTPS 证书来源**：MVP 仅支持本地文件，ACME / Let's Encrypt 留作后续。
- **HTTP 反代采用 L7 模型**（`httputil.ReverseProxy` + 自定义 `DialContext`）：客户端 → 服务端段保留 HTTPS / HTTP/2，服务端 → 客户端段降级为明文 HTTP/1.1，与 ngrok 模式一致。客户端无需自带 TLS 证书。
- **多实例**：当前为单进程；横向扩展需引入分布式注册表，暂不规划。
- **热加载行为矩阵**（待 M7 落地时细化）：
  - `token revoke / disable` → 立即关闭对应在线 `ConnSession`。
  - `fixed_subdomain / fixed_port` 变更 → 仅影响下一次连接，在线连接不动。
  - `tcp_pool.range / tcp_pool.exclude` 缩容 / 扩展 → 缩容后**已分配的端口不回收**，避免误杀；新分配遵循新规则。
  - `tls.certs` 替换失败 → 保留旧证书在内存中，记录错误日志。
