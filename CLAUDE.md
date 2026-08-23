# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## 项目概述

**PureTun（纯洞）** 是一个用 Go 自研的全功能 SSH 服务端，目标是让用户**只用系统自带的 `ssh` 客户端**（如 `ssh -R`）即可建立 HTTP / TCP 内网穿透隧道，**无需任何客户端二进制**。所有协议解析、鉴权、资源分配和反向代理逻辑都在服务端完成。

代码已实现完整功能（M0–M8），包括 SSH 接入、HTTP/TCP 反代、账号管理、Admin CLI、频控与证书热加载。

## 协作与文档规则（强制）

- **语言**：所有对话、注释、文档（README、设计文档、commit message 摘要）一律使用**中文**。代码标识符仍用英文。
- **变更日志**：任何涉及代码改动的需求变更或 bug 修复，**必须**追加一条记录到 `docs/CHANGELOG.md`，格式 `## [YYYY-MM-DD] 简述`，下方列出动机与影响面。文档 / 配置类微调可豁免。
- **重要信息回流**：架构决策、外部依赖选型、账号与端口范围等长期约束，**必须**回写到本文件相应章节，避免只存在于一次性对话中。

## 架构蓝图

服务端是一个单进程 Go 程序，对外暴露三组监听端口；内部用一个**会话注册表**把 SSH 连接、分配到的资源、流量统计串起来。

```
                     ┌──────────────────────────────────────────┐
  外部用户 (HTTP) ──▶ │ :80/:443  HTTP 反向代理（按 Host 路由） │
                     └────────────────┬─────────────────────────┘
                                      │
  外部用户 (TCP)  ──▶ :动态端口 ─────┤   会话注册表
                                      │   (sessionID ⇄ subdomain/port,
                                      │    account, channel, traffic)
  ssh -R 客户端  ──▶ :22  SSH 服务 ──┘
                     (account 鉴权 + tcpip-forward 处理)

  ssh -D 客户端  ──▶ SSH 服务 ──▶ 目标公网（SOCKS 出站代理 / direct-tcpip）
```

### 三个核心子系统

1. **SSH 接入层**（`golang.org/x/crypto/ssh`）
   - 监听 22（或可配置端口）。**账号走 username 位置**：`PublicKeyCallback` 一律失败强制回退到 password；`PasswordCallback` 忽略 password 字段，从 `conn.User()` 取账号名，调用 `AccountAuth` 校验（先查找再检查 enabled / 非空 hash / 账号到期）。一个账号同时只允许一条 SSH 连接（R-02）。
   - 处理 `tcpip-forward` 全局请求：**HTTP 模式判定**：`BindAddr == "http"` 或 `BindAddr == "https"`（客户端 `ssh -R http:0:localhost:8080` 语法）→ HTTP 模式；否则视为 TCP 模式。HTTP → 随机分配二级域名（或账号固定子域），URL scheme 跟随 BindAddr（`http://` vs `https://`）；TCP → 在端口池中分配空闲端口（`BindPort=0` 始终使用全局池随机，忽略 AllowedPorts）。
   - **支持单 SSH 连接多隧道**（R-24）：客户端可在同一连接上发多个 `tcpip-forward`，数据模型分两层：`ConnSession`（连接级，持有账号 / sshConn / 到期定时器）+ `TunnelBinding`（隧道级，持有 subdomain/port/listener 与流量计数）。
   - **客户端回显**：接受客户端的 session channel，通过 **extended data (stderr)** 输出每条隧道的分配结果（每次新建隧道追加一行）；`BindPort=0` 时在 `tcpip-forward` reply 中返回实际分配端口。接受 `pty-req`（不分配真实 TTY），监听 stdin 中的 Ctrl+C（0x03）立即终止 SSH 连接。拒绝 exec / shell 请求。`-N` 模式无 session channel，仅日志记录。
   - 非 0 `BindPort` 仅在与账号 `AllowedPorts` 列表匹配时接受，避免静默重映射。

2. **资源分配与反向代理**
   - **HTTP / HTTPS（L7 反代，TLS 服务端终止）**：80 与 443 共用 `httputil.ReverseProxy`，自定义 `DialContext` 走 `ssh.Conn.OpenChannel("forwarded-tcpip", ...)`。443 外层套 TLS（SNI 多证 + 热加载），客户端只需提供本地明文 HTTP 服务，不必自签证书；客户端 → 服务端段保留 HTTPS / HTTP/2，服务端 → 客户端段降级为明文 HTTP/1.1。WebSocket / SSE / Upgrade 由 `ReverseProxy` 自动透传。
   - **TCP**：在 `[10000, 20000]`（可配置）范围内取空闲端口，自动分配时排除 `listen.http/https` 端口与 `tcp_pool.exclude` 列表，单独 `net.Listen`，每个新连接 `OpenChannel("forwarded-tcpip", ...)` 双向 `io.Copy`，支持 half-close。
   - **生命周期**：默认服务时长（如 2 小时，可配置）作用于整条 `ConnSession`，到期主动 `Close` 整条 SSH 连接，所有隧道一并释放。账号级覆盖 `0` = 不过期；CLI/API 修改仅影响新建连接，已存在连接需显式 `extend / shrink`。
   - **`Close()` 幂等**：到期 / API 强制断开 / 客户端断开三路径汇总到 `ConnSession.Close()`，CAS 控制重入；遍历 bindings 关闭 listener、摘除注册表索引、关闭 sshConn。

3. **管理面（CLI 优先）**
   - 内存中的 `Registry`：索引 `conns / byAccount / bySubdomain / byPort`，连接级与隧道级两层模型，读多写少使用 `sync.RWMutex`。
   - 账号存储**落盘存 hash**（`sha256(明文)` hex，由 `puretun account add` 自动生成 24 字节随机明文 + 计算 hash）：字段顺序 `account / value_hash / enabled / duration / fixed_subdomain / allowed_ports / expiry / note / created_at`。`AllowedPorts []int` 替代旧 `FixedPort int`，支持多端口绑定。`Expiry` 为账号级有效期（duration，相对 `CreatedAt` 计算），`0s` 表示永不过期；鉴权时调用 `AccountAuth` = `AccountByName` + enabled + hash + `IsExpired` 检查。明文密码仅 CLI 创建时打印一次。YAML 新增 `account_defaults.default_expiry` 全局默认值。
   - **管理面 token 与业务账号完全隔离**：`admin.admin_token_hash` 独立配置，IP 白名单兜底，HTTP 管理 API 默认关闭。
   - **管理通道 = CLI 子命令**（基于本地 Unix socket 的 RPC，默认 `/tmp/puretun.sock`，可由 `--admin-socket` flag 或 `listen.admin_socket` 覆盖；生产建议 `/run/puretun/puretun.sock`），HTTP API 作为可选辅助默认关闭。CLI 子命令清单：
     - 进程：`serve / version`
     - 账号：`account add`（自动生成 + sha256 hash）/ `list` / `revoke` / `set-duration` / `set-subdomain` / `set-port`（多端口）/ `set-expiry` / `set-password`（密码轮换，`--password` 省略自动生成）
     - Session：`session list / show / kick / extend / shrink`（操作单位为 `ConnSession`）
     - 证书：`cert reload`
     - 统计：`stats`

### 关键设计约束

- **零客户端**意味着所有协商必须能用标准 OpenSSH 表达。账号走鉴权阶段（username 位置）、资源类型走 `tcpip-forward` 的 `BindAddr`（`"http"/"https"` 触发 HTTP 模式）和 `BindPort` 参数，不要发明需要自定义客户端才能发出的扩展请求。
- **HTTP 模式不解析业务请求**：服务端只看 `Host` 头做路由，body / header 透传给客户端，避免成为应用层瓶颈，也保留 WebSocket / SSE 兼容。
- **并发模型**：每个 SSH 连接、每个外部连接各一个 goroutine，通过 `context.Context` 统一控制生命周期；注册表读多写少，用 `sync.RWMutex` 即可。
- **配置 = 唯一可信源**：所有可变状态（含账号列表、账号时长覆盖、账号到期、证书路径）都落到**单个 YAML 文件**，**不引入数据库**。CLI 与 daemon 通过同一原子写策略（tmp + rename + 进程内 mutex）维护一致性，写完立即热加载。会话状态仍纯内存，不持久化。`account_defaults.default_expiry` 为全局账号到期默认值，`0s` 表示永不过期。
- **启动参数优先级**：`serve` CLI flag > YAML > 内置默认。CLI 至少覆盖 `--ssh-listen / --http-listen / --https-listen / --tcp-port-min / --tcp-port-max`（R-22）。
- **鉴权频控**：SSH 服务端口前置滑动窗口限速器，按来源 IP 计数，超限直接拒绝认证并短暂封禁；窗口、阈值、封禁时长均走 YAML 配置（R-23）。
- **配置**：HTTP 根域名、TCP 端口区间、账号列表、全局默认时长等通过 YAML 配置文件 + 环境变量注入，不要硬编码。`egress.enabled` 控制 `-D` 出站代理开关；`egress.deny_cidrs` 可选目标 CIDR 拒绝（防 SSRF）。

## 技术栈与依赖

- Go（最低版本待定，建议 1.22+）
- `golang.org/x/crypto/ssh`：SSH 服务端
- 标准库 `net/http`、`net`、`context`：反向代理与连接管理
- 日志 / 配置库等待落地时再选型，选型决策需写回本文件

## 开发命令

> 模块已初始化（`go.mod`：`github.com/jenvan/puretun`）。新增构建 / 测试入口时同步更新本节。

```bash
go mod tidy            # 同步依赖
go build ./...         # 全量编译
go test ./...          # 运行所有测试
go test -run TestName ./path/to/pkg   # 运行单个测试
go vet ./...           # 静态检查
make build-linux       # 编译 Linux x86_64 静态二进制（strip）
./bin/puretun init [path]  # 生成默认配置文件（已存在则备份）

# 无配置文件直接启动（使用内置默认值，开放模式 - 任意账号密码可登录）
./bin/puretun serve
```

## 文档体系

- `docs/PRD.md`：产品需求与编号化需求清单（R-01 起）。
- `docs/TAD.md`：技术架构、模块职责、关键流程、配置示例。
- `docs/CODING_PLAN.md`：里程碑式编码计划与测试策略。
- `docs/OPERATIONS.md`：操作手册（CLI 子命令与参数文档、客户端使用）。
- `docs/CHANGELOG.md`：所有代码相关变更追溯。
- 设计文档与本文件互为镜像：行为或选型变更必须**同步更新**到对应章节，避免分裂。

## 仓库结构

```
cmd/puretun/
├── main.go
└── cmd/                          # cobra 子命令
    ├── root.go / version.go
    ├── serve.go / logger.go / tls.go
    ├── account.go / session.go / cert / stats.go

internal/
├── config/      # YAML 加载、Override（CLI flag 覆盖）、原子写、HTTPModePorts/IsHTTPPort
├── session/     # AccountEntry / TunnelBinding / ConnSession / Registry（Extend/Reduce/Kick）
├── sshd/        # ServerConfig + handle.go：tcpip-forward 分流、stderr 回显、forwarded-tcpip 桥接
├── proxy/
│   ├── http/    # Router + httputil.ReverseProxy + CertManager（SNI 热加载）
│   └── tcp/     # Pool（端口池）+ Forward（half-close）+ ChannelConn 适配
├── admin/       # Unix socket Server + Client + Handler（Account/Session/Stats/Cert REST API）
└── util/{subdomain, ratelimit}/

configs/puretun.yaml              # 示例配置
deploy/puretun.service            # systemd unit
Dockerfile                        # 多阶段构建（builder → scratch）
docs/{PRD,TAD,CODING_PLAN,CHANGELOG}.md
README.md
Makefile                          # build / test / vet / run / clean
```

模块路径：`github.com/jenvan/puretun`。Go 1.22+。依赖：`x/crypto/ssh`、`yaml.v3`、`spf13/cobra`、`google/uuid`。
