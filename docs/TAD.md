# PureTun 技术架构文档（TAD）

## 1. 架构总览

```
                     ┌──────────────────────────────────────────┐
  外部用户 (HTTP/S) ─▶│ :80/:443  HTTP 反向代理（按 Host 路由）   │
                     └────────────────┬─────────────────────────┘
                                      │
  外部用户 (TCP)  ──▶ :动态端口 ─────┤   会话注册表
                                      │   (sessionID ⇄ subdomain/port,
                                      │    account, channel, traffic, expiresAt)
  ssh -R 客户端  ──▶ :22  SSH 服务 ──┘
                     (account 鉴权 + tcpip-forward 处理)

  ssh -D 客户端  ──▶ SSH 服务 ──▶ 目标公网（SOCKS 出站代理 / direct-tcpip）

  CLI / HTTP API ──▶ Unix Socket / :管理端口 ──▶ 同一组 Handler
```

单进程 Go 程序，对外暴露 5 类监听：SSH (默认 :42222)、HTTP (:80)、HTTPS (:443)、TCP 动态池（默认 [40000, 42222]）、管理 API（Unix socket + 可选 HTTP）。

## 2. 模块划分

| 包路径 | 职责 |
|--------|------|
| `cmd/puretun` | 主入口；CLI 解析；区分 `serve` / `init` 与客户端子命令 |
| `internal/config` | YAML 加载（无文件时 fallback 默认值）、原子写、字段校验、默认值填充 |
| `internal/sshd` | SSH 服务端、账号认证、`tcpip-forward` 处理、`forwarded-tcpip` 桥接、`direct-tcpip` 出站代理 |
| `internal/proxy/http` | 80/443 监听、`CertManager`（SNI 多证 + 热加载）、Host 路由 |
| `internal/proxy/tcp` | 端口池、TCP 监听器生命周期 |
| `internal/session` | `AccountEntry` / `ConnSession` / `TunnelBinding` / `Registry` 定时器 |
| `internal/admin` | CLI ↔ daemon RPC（Unix socket）、HTTP API、handler 复用 |
| `internal/util` | 子域生成器、滑动窗口频控 |

## 3. 核心数据结构

一条 SSH 连接（一次账号鉴权）下可承载多个 `tcpip-forward` 隧道（R-24），故模型拆为 `ConnSession`（连接级）+ `TunnelBinding`（隧道级）两层。

```go
type AccountEntry struct {
    Account        string        `yaml:"account"`         // SSH 登录用户名（唯一）
    ValueHash      string        `yaml:"value_hash"`      // sha256(明文密码) hex
    Enabled        *bool         `yaml:"enabled"`         // nil 视为 true
    Duration       time.Duration `yaml:"duration"`        // 0 = 不过期；覆盖全局默认
    FixedSubdomain string        `yaml:"fixed_subdomain"` // 空 = 随机分配
    AllowedPorts   []int         `yaml:"allowed_ports"`   // 允许客户端使用的 TCP 端口列表
    Expiry         time.Duration `yaml:"expiry"`          // 账号有效期；0 = 永不过期
    Note           string        `yaml:"note"`
    CreatedAt      time.Time     `yaml:"created_at"`
}

type ConnSession struct {
    ID         string
    Account    string             // 登录账号名
    RemoteAddr string
    StartedAt  time.Time
    ExpiresAt  time.Time          // 零值 = 不过期；作用于整条 SSH 连接
    sshConn    ssh.Conn
    cancel     context.CancelFunc
    timer      *time.Timer
    bindings   []*TunnelBinding   // 该连接持有的所有隧道
    mu         sync.Mutex         // 保护 bindings 与 Close 幂等
}

type TunnelBinding struct {
    ID        string
    ConnID    string
    Type      TunnelType          // HTTP | TCP | Egress
    Subdomain string              // HTTP 模式
    Port      int                 // TCP 模式
    BytesIn   atomic.Int64
    BytesOut  atomic.Int64
    listener  net.Listener        // 仅 TCP 模式持有
}

type Registry struct {
    mu          sync.RWMutex
    conns       map[string]*ConnSession
    byAccount   map[string]*ConnSession   // 一账号一连接（R-02）
    bySubdomain map[string]*TunnelBinding // 全局唯一
    byPort      map[int]*TunnelBinding    // 全局唯一
}
```

`ConnSession.Close()` 必须幂等：停定时器 → 关闭所有 binding 的 listener → 关闭 sshConn → 从注册表所有索引中摘除 binding 与 conn。所有清理路径（到期、kick、客户端断开）汇总到此函数。

## 4. 关键流程

### 4.1 SSH 鉴权与连接建立

1. **频控前置**：连接到达 sshd 监听端口，先经 `internal/util/ratelimit` 检查 IP 是否在封禁期内（R-23）。
2. **`PublicKeyCallback`**：一律返回失败，强制客户端回退到 password 认证。
3. **`PasswordCallback`**：从 `conn.User()` 取账号名，从 password 字段取明文密码：
   - 频控计数 +1。
   - **空账号列表 = 开放模式**：任意账号密码均通过（方便本地开发）。
   - 否则查找账号：`AccountAuth(account, password)` 校验 `enabled / sha256(password)==value_hash / !IsExpired()`。
   - 该账号已有在线 `ConnSession` → 拒绝（R-02）。
   - 通过则记录账号上下文（通过 `Permissions.Extensions["puretun-account"]`）。
4. **不注册** `KeyboardInteractiveCallback`，避免协议层探测。
5. 连接握手完成后，通过 `AccountByName(account)` 查找账号配置（不再校验密码），创建 `ConnSession`，计算 `ExpiresAt = now + (account.Duration or globalDefault)`，启动 `time.AfterFunc` 关闭整条 sshConn。
6. 拒绝该连接发起的 `pty-req` / `exec` 等交互式请求，但**接受 session channel 与空 `shell` 请求**（不提供 I/O，仅用于 stderr 回显并让客户端保持连接，R-21）；监听 stdin 的 0x03/0x04 字节，触发整条连接关闭以支持 Ctrl+C / Ctrl+D。

### 4.2 隧道建立（每个 tcpip-forward）

1. 客户端发送 `tcpip-forward` 全局请求：`{BindAddr, BindPort}`。
2. **HTTP 模式判定**：
   - 优先：`BindAddr == "http"` 或 `BindAddr == "https"` → HTTP 模式（支持 `ssh -R http:0:...` / `ssh -R https:0:...` 语法）
   - 兼容：`BindPort` 命中 `listen.http` 或 `listen.https` 的端口号 → HTTP 模式
3. **HTTP 模式**：
   - 分配随机子域（或使用 账号的 `FixedSubdomain`）
   - 注册到 `httpproxy.Router`，DialFunc 中每次外部请求到达时 `OpenChannel("forwarded-tcpip", payload)` 建立通道
   - **关键**：`forwarded-tcpip` payload 的 `ConnectedAddr` 使用客户端原始 `BindAddr`（"http" 或 "https"），`ConnectedPort` 使用服务端实际监听端口（80 或 443），确保 OpenSSH 客户端转发表匹配成功
   - Reply 返回实际监听端口（80 或 443），客户端打印 "Allocated port X"
   - 通过 session channel stderr 输出 `HTTP tunnel: http://subdomain.example.com`
4. **TCP 模式**：
   - 从端口池分配（`BindPort=0` 走全局池随机，`BindPort!=0` 需在 账号 `AllowedPorts` 内）
   - `net.Listen` 启动监听器，每个外部连接触发回调 → `OpenChannel("forwarded-tcpip", payload)` → 双向 `io.Copy`
   - **关键**：`forwarded-tcpip` payload 的 `ConnectedAddr` 使用客户端原始 `BindAddr`（如 "tcp" 或 "localhost"），`ConnectedPort` 使用分配的实际端口
   - Reply 返回分配的端口号
   - 通过 session channel stderr 输出 `TCP tunnel: example.com:port`
5. 创建 `TunnelBinding` 注册到 `Registry`，关联到当前 `ConnSession`。
6. 任一资源分配失败 → reply `false`，回滚已分配资源。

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

### 4.4.1 SOCKS 出站代理（direct-tcpip）

`ssh -D` 动态转发在客户端本地起 SOCKS5，每次代理请求触发服务端收到 `direct-tcpip` channel（RFC 4254 §7.2，payload 与 `forwarded-tcpip` 同构，含目标 `host/port` 与 originator）：

1. `serveChannels` 分发 `direct-tcpip` 分支（区别于 `session`）。
2. 校验 `egress.enabled`：关闭则 `ssh.Prohibited` 拒绝（"administratively prohibited"）。
3. 解析目标 `host:port` → 若命中 `egress.deny_cidrs`（先 `LookupIP` 再前缀匹配）则在拨号前 `Prohibited` 拒绝。
4. `net.DialTimeout("tcp", target, egress.dial_timeout)` 拨号目标；失败 `ConnectionFailed`。
5. `Accept` 通道 → 复用 `tcpproxy.Forward` 双向 `io.Copy`（half-close）。
6. 流量计入当前连接唯一一条聚合 `egress` TunnelBinding（懒创建，`getEgressBinding`），`session show` / `stats` 可见。

`egress` 隧道不占用端口/子域，无索引冲突；生命周期随 SSH 连接结束由 `ConnSession.Close()` 一并清理。

### 4.5 时长控制

- 全局默认在 YAML 中：`session.default_duration: 2h`。
- 账号级覆盖：`accounts[*].duration: 4h`（`0` 不过期）。
- 优先级：`account.duration > global.default`。
- 定时器作用于整条 `ConnSession`（含其所有 binding）；CLI/API 修改账号 duration 仅影响新建连接。
- 续期 / 缩短：调整定时器与 `ExpiresAt`，作用于在线连接。
- 账号有效期（`Expiry`）独立于会话时长：每次连接前校验 `time.Since(CreatedAt) > Expiry`，过期账号无法再次登录但已建立连接不强制断开。

### 4.6 资源释放

`ConnSession.Close()` 幂等执行：
1. CAS 进入 closing 状态，第二次调用直接 return。
2. 停止定时器。
3. 遍历 `bindings`：关闭 listener（TCP）、从 `bySubdomain/byPort` 摘除。
4. 关闭 sshConn，触发 in-flight `forwarded-tcpip` 通道收尾（half-close + 等待 `io.Copy` 退出）。
5. 从 `conns / byAccount` 摘除，释放账号独占。

到期、`session kick`、客户端主动断开 三路径均收敛到此函数。

## 5. 配置文件示例

```yaml
# /etc/puretun/config.yaml（可由 `puretun init` 生成）
listen:
  ssh: ":42222"
  http: ":80"
  https: ":443"
  admin_socket: "/tmp/puretun.sock"   # 默认开发友好；生产建议 /run/puretun/puretun.sock

host_key: "/tmp/puretun_host_ed25519"  # 首次启动自动生成

domain:
  root: "tunnel.example.com"
  subdomain_length: 7

# 客户端 BindPort 命中 listen.http / listen.https 解析端口 → HTTP 模式（R-03）。
# tcp_pool.exclude 是普通用户自动分配的排除项；账号 AllowedPorts 不受此约束。

tcp_pool:
  range: [40000, 42222]
  exclude: []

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

# ssh -D 动态转发（SOCKS 出站代理，R-27）
egress:
  enabled: true         # 全局开关，默认开启
  dial_timeout: 10s     # 出站拨号超时
  deny_cidrs: []        # 拒绝访问的目标 CIDR；空 = 不限制

admin:
  http_enabled: false
  http_listen: "127.0.0.1:9000"
  admin_token_hash: ""   # 管理 token 的 sha256 hex；与业务账号完全隔离
  ip_allowlist: ["127.0.0.1/32"]

account_defaults:
  default_expiry: 0s     # 新建账号默认有效期；0=永不过期

# 空 accounts 列表 = 开放模式（任意账号密码可登录），适合本地开发
accounts:
  - account: "alice"
    value_hash: "<sha256-hex>"           # 由 `puretun account add alice` 自动生成；明文仅显示一次
    enabled: true
    duration: 4h                          # 0 表示不过期
    fixed_subdomain: "alice"              # 可选；为空则随机
    allowed_ports: []                     # 允许客户端使用的 TCP 端口；空 = 仅允许 BindPort=0 随机分配
    expiry: 720h                          # 30 天有效；0 = 永不过期
    note: "Alice 演示"
    created_at: 2026-06-04T10:00:00+08:00
  - account: "bob"
    value_hash: "<sha256-hex>"
    duration: 0
    allowed_ports: [15432, 15433]         # Bob 仅允许使用 15432/15433
    expiry: 0
    note: "Bob 数据库直连"
    created_at: 2026-06-04T11:00:00+08:00
```

## 6. CLI ↔ Daemon 通信

- 走本地 Unix socket（默认 `/tmp/puretun.sock`，可由 `--admin-socket` flag 或 `listen.admin_socket` 配置覆盖；生产建议 `/run/puretun/puretun.sock` 配合 systemd），权限 `0600`。
- 协议采用 JSON over HTTP，handler 与对外 HTTP API 复用同一套实现，CLI 只是另一个调用方。
- CLI 子命令清单：
  - 进程：`serve` / `init [path]` / `version`
  - 账号：`account add <name>`（自动生成密码 + sha256 hash 写入）/ `list` / `revoke` / `set-duration` / `set-subdomain` / `set-port` / `set-expiry` / `set-password <name> [--password <明文>]`
  - 会话：`session list` / `show` / `kick` / `extend` / `shrink`
  - 证书：`cert reload`
  - 统计：`stats`

## 7. 配置原子写策略

1. 读取当前 YAML 到内存。
2. 修改后序列化到同目录 `config.yaml.tmp`。
3. `os.Rename` 原子替换。
4. 持有进程内 `sync.Mutex`，避免并发写竞争。
5. 与运行中状态同步：写完成后立即热加载（无需 SIGHUP）。

## 8. 安全与边界

- SSH 服务**接受 session channel**（用于 stderr 回显，R-21）：拒绝 `pty-req` / `exec`，`shell` 请求回成功但不提供终端与命令执行。交互终端下客户端会提示 `PTY allocation request failed on channel 0`（隧道不受影响），可用 `ssh -T` / `-N` 规避；显式 `-t` / `-tt` 会因 pty 失败被客户端视为致命错误而退出。
- **预鉴权防护**：握手超时（10s）、单 IP 并发握手数上限、全局 in-flight 连接上限，避免握手洪水耗尽。
- **账号密码落盘存 hash**（sha256 hex，由 `puretun account add` 自动生成 24 字节随机明文 + 计算 hash），创建时由 CLI 打印一次明文，原文不入磁盘。
- **管理面 token 与业务账号 完全隔离**：`admin.admin_token_hash` 独立配置；HTTP 管理 API 默认关闭，开启时强制 token + IP 白名单。
- 管理 socket 默认 `0600`，仅本机访问。
- 子域池避免易混淆字符（去掉 `0/o/1/l/I`）。
- TCP 端口分配「随机 + 探测可用」，自动分配跳过 `listen.http/https` 端口与 `tcp_pool.exclude` 列表，账号 `AllowedPorts` 不受此约束（`BindPort=0` 始终走全局池随机）。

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
| `--ssh-listen` | `listen.ssh` | `:42222` |
| `--http-listen` | `listen.http` | `:80` |
| `--https-listen` | `listen.https` | `:443` |
| `--tcp-port-min` | `tcp_pool.range[0]` | `40000` |
| `--tcp-port-max` | `tcp_pool.range[1]` | `42222` |
| `--root-domain` | `domain.root` | `tunnel.com` |
| `--admin-socket` | `listen.admin_socket` | `/tmp/puretun.sock` |

`internal/config` 加载流程：load YAML（文件缺失则纯默认值）→ `ApplyDefaults` → apply CLI flags → `Validate`。

## 11. 风险与未决项

- **HTTPS 证书来源**：MVP 仅支持本地文件，ACME / Let's Encrypt 留作后续。
- **HTTP 反代采用 L7 模型**（`httputil.ReverseProxy` + 自定义 `DialContext`）：客户端 → 服务端段保留 HTTPS / HTTP/2，服务端 → 客户端段降级为明文 HTTP/1.1，与 ngrok 模式一致。客户端无需自带 TLS 证书。
- **多实例**：当前为单进程；横向扩展需引入分布式注册表，暂不规划。
- **热加载行为矩阵**（待 M7 落地时细化）：
  - `account revoke / disable` → 立即关闭对应在线 `ConnSession`。
  - `fixed_subdomain / fixed_port` 变更 → 仅影响下一次连接，在线连接不动。
  - `tcp_pool.range / tcp_pool.exclude` 缩容 / 扩展 → 缩容后**已分配的端口不回收**，避免误杀；新分配遵循新规则。
  - `tls.certs` 替换失败 → 保留旧证书在内存中，记录错误日志。
