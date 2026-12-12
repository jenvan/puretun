# AGENTS.md

本文件是本仓库唯一的**工作规则**来源，面向所有编码 Agent（Claude Code / Codex / DSH 等）。通用协作准则继承全局 `~/.agents/AGENTS.md`（由 `~/.agents/sync-agents.sh` 分发）；项目需求、架构、变更历史**不在本文件重复**，见第 3 节文档地图。

## 1. 项目速览

**PureTun（纯洞）**：Go 编写的**零客户端**内网穿透服务端。用户只用系统自带 `ssh`（`-R` 建隧道、`-D` 走出站代理），协议解析、鉴权、资源分配、反向代理全部在服务端完成，不需要任何客户端二进制。

功能已完整（M0–M8）：SSH 接入、HTTP/HTTPS 与 TCP 反代、`ssh -D` 出站代理、账号管理、Admin CLI、鉴权频控、证书热加载。

默认监听（`serve` 无配置时）：SSH `:42222`、HTTP `:80`、HTTPS `:443`、TCP 池 `[40000, 42222]`、Admin Unix socket `/tmp/puretun.sock`。

架构速览（细节见 `docs/TAD.md` §1–§4）：

- **SSH 接入层**（`internal/sshd`）：账号走 username 位置；`tcpip-forward` 按 `BindAddr`/`BindPort` 分流 HTTP / TCP；session channel 的 stderr 回显分配结果。
- **资源分配与反代**（`internal/proxy/{http,tcp}`）：80/443 共用 L7 反代 + 服务端 TLS 终止；TCP 走端口池 + `forwarded-tcpip` 桥接。
- **管理面**（`internal/admin` + `cmd/puretun/cmd`）：本地 Unix socket RPC 的 CLI 子命令优先，HTTP API 可选且默认关闭。

## 2. 协作规则（项目强制）

- **语言**：对话、注释、文档（README / 设计文档 / commit message）一律**中文**，代码标识符用英文。
- **先读后改**：改代码前先读 `docs/PRD.md` / `docs/TAD.md` / `docs/CHANGELOG.md` 的相关部分，不凭印象改。
- **不确定先问**：需求含糊先问；已有行为不确定先查代码（仓库根存在 `.codegraph/` 时优先用 CodeGraph 定位）。
- **方案先行**：用户就方案/设计征询意见时，先给分析与推荐，确认后再写代码。
- **同步改名**：函数/类型/文件/目录/子命令随语义变化同步改名；未上线阶段直接删旧命名，不写兼容分支。
- **信息回流**：架构决策、依赖选型、端口与账号约束等长期约定，必须回写到 `docs/TAD.md` 或本文件对应章节，不能只存在于一次性对话。

## 3. 文档地图（单一事实源）

| 内容 | 文件 | 职责 |
|---|---|---|
| 工作规则 | `AGENTS.md` | 本文件：协作规则、开发命令、仓库结构、实现约束 |
| 需求 | [`docs/PRD.md`](docs/PRD.md) | 产品定位与编号化需求（R-01 起） |
| 架构 | [`docs/TAD.md`](docs/TAD.md) | 架构总览、模块划分、数据结构、关键流程、配置示例 |
| 编码计划 | [`docs/CODING_PLAN.md`](docs/CODING_PLAN.md) | 里程碑历史与测试策略 |
| 操作手册 | [`docs/OPERATIONS.md`](docs/OPERATIONS.md) | CLI 子命令与参数、客户端 OpenSSH 用法 |
| 变更历史 | [`docs/CHANGELOG.md`](docs/CHANGELOG.md) | 所有代码相关变更的动机与影响面 |
| 使用说明 | [`README.md`](README.md) | 面向使用者的特性、快速上手、配置样例 |

- 各文档各司其职：跨文档只做链接与一句话摘要，**不复制正文**。
- 行为或选型变化必须同步更新对应文档章节，禁止只改一边造成分裂。

## 4. 文档更新决策

| 变更类型 | PRD | TAD | CHANGELOG | AGENTS.md |
|---|---|---|---|---|
| 用户可见功能变化 | 必须 | 影响接口/数据则更新 | 必须 | 通常不需要 |
| 技术架构变化 | 影响需求则更新 | 必须 | 必须 | 命令/结构/约束变化则更新 |
| Bug 修复 | 通常不需要 | 暴露架构问题则更新 | 用户可见则更新 | 通常不需要 |
| 内部重构 | 不需要 | 结构变化则更新 | 通常不需要 | 通常不需要 |
| 开发命令/目录/规范变化 | 不需要 | 通常不需要 | 不需要 | 必须 |
| 纯文档/配置微调 | 视内容 | 视内容 | 可豁免 | 视内容 |

## 5. 变更日志要求

任何涉及代码改动的需求变更或 bug 修复，都必须在 [`docs/CHANGELOG.md`](docs/CHANGELOG.md) **顶部**（倒序）新增一条：

```
## [YYYY-MM-DD] 简述

### 动机
### 变更清单
### 影响面
```

## 6. 开发命令

> 模块路径 `github.com/jenvan/puretun`。新增构建 / 测试入口时同步更新本节。

```bash
go mod tidy                  # 同步依赖
go build ./...               # 全量编译
go vet ./...                 # 静态检查
go test -race ./...          # 全量测试（并发相关必须带 -race）
go test -run TestName ./internal/xxx   # 单个测试

make build                   # 编译本机二进制到 bin/puretun
make build-linux             # 交叉编译 Linux x86_64 静态二进制（strip）
make test                    # go test -race ./...
make run                     # 用 configs/puretun.yaml 启动

./bin/puretun init [path]    # 生成默认配置（已存在则备份）
./bin/puretun serve          # 无配置文件启动：内置默认值 + 开放模式（任意账号密码可登录）
./bin/puretun serve -c configs/puretun.yaml --log-level debug
```

`serve` 覆盖配置的 flag：`--ssh-listen`、`--http-listen`、`--https-listen`、`--tcp-port-min`、`--tcp-port-max`、`--root-domain`、`--admin-socket`（优先级 CLI flag > YAML > 内置默认）。

账号 / 会话 / 证书 / 统计子命令清单见 [`docs/OPERATIONS.md`](docs/OPERATIONS.md)。

## 7. 仓库结构

```
cmd/puretun/
├── main.go                    # 入口
└── cmd/                       # cobra 子命令
    ├── root.go                # 根命令、admin socket 解析、RPC client
    ├── serve.go               # 服务装配（config → sshd / http / tcp / admin）
    ├── init.go                # puretun init 生成默认配置
    ├── logger.go              # slog 日志构造
    ├── account.go             # account add / list / revoke / set-*
    ├── session.go             # session list / show / kick / extend / shrink
    ├── tls.go                 # cert reload
    └── stats.go               # stats

internal/
├── config/                    # YAML 加载（缺文件回退默认）、CLI 覆盖、原子写、HTTPModePorts
├── session/                   # AccountEntry / ConnSession / TunnelBinding / Registry（两层模型）
├── sshd/                      # SSH 接入：鉴权、tcpip-forward 分流、forwarded-tcpip 桥接、direct-tcpip 出站
├── proxy/http/                # Router（按 Host 路由）+ ReverseProxy + CertManager（SNI 热加载）
├── proxy/tcp/                 # Pool（端口池）+ Forward（双向 io.Copy + half-close）
├── admin/                     # Unix socket Server + Client + Handler（CLI 与 HTTP API 共用）
└── util/                      # subdomain（去歧义子域）+ ratelimit（滑动窗口频控）+ duration

configs/puretun.yaml           # 示例配置
deploy/puretun.service         # systemd unit
Dockerfile                     # 多阶段构建
docs/                          # PRD / TAD / CODING_PLAN / OPERATIONS / CHANGELOG
Makefile                       # build / build-linux / test / vet / run / clean
```

## 8. 实现约束（改动前必读）

- **零客户端**：所有协商必须能用标准 OpenSSH 表达——账号走鉴权阶段 username 位置，资源类型走 `tcpip-forward` 的 `BindAddr`（`"http"/"https"` 触发 HTTP 模式）与 `BindPort`。不要发明需要自定义客户端才能发出的扩展请求。
- **会话请求策略**：session channel 只为 stderr 回显与保活存在——`pty-req` / `exec` 一律拒绝，`shell` 回成功但不提供 I/O（客户端 `-t` / `-tt` 会因 pty 失败而退出，需 `-T` / `-N`）；改这里需同步 PRD R-21、TAD §4.1/§8。
- **HTTP 模式不做应用层解析**：只按 `Host` 头路由，body / header 透传；WebSocket / SSE / Upgrade 依赖 `httputil.ReverseProxy` 自动透传，不要手写转发。
- **双层会话模型**：一条 SSH 连接 = 一个 `ConnSession`（账号 / sshConn / 到期定时器），其下可挂多个 `TunnelBinding`（子域 / 端口 / listener / 流量）。`ConnSession.Close()` 必须幂等，到期 / kick / 客户端断开三条路径都收敛到它。
- **账号与端口**：一个账号同时只允许一条 SSH 连接（R-02）；`BindPort=0` 一律走全局端口池随机并忽略 `AllowedPorts`，非 0 必须命中账号 `AllowedPorts`。
- **配置 = 唯一可信源**：所有可变状态（账号、时长、到期、证书路径）落在单个 YAML，**不引入数据库**；写入用 tmp + rename + 进程内 mutex，写完立即热加载；会话状态纯内存、不持久化。
- **配置优先级**：`serve` CLI flag > YAML > 内置默认，新增配置项必须同时支持这三层。
- **并发模型**：每条 SSH 连接、每个外部连接各一个 goroutine，`context.Context` 统一生命周期；注册表读多写少用 `sync.RWMutex`。
- **鉴权与安全**：频控在 `PasswordCallback` 之前按来源 IP 滑动窗口计数并短暂封禁；密码只落 `sha256` hash，明文仅创建/改密时打印一次；管理面 token 与业务账号完全隔离，HTTP 管理 API 默认关闭，Unix socket 权限 `0600`。
- **egress（`ssh -D`）**：`direct-tcpip` 受 `egress.enabled`、`egress.dial_timeout`、`egress.deny_cidrs`（防 SSRF）约束，流量计入该连接的聚合 egress binding。

## 9. 技术栈与依赖

- Go 1.25（见 `go.mod`），产物为单二进制。
- `golang.org/x/crypto/ssh`：SSH 服务端；`net/http`（`httputil.ReverseProxy`）、`net`、`context`：反代与连接管理；`log/slog`：日志；`gopkg.in/yaml.v3`：配置；`github.com/spf13/cobra`：CLI；`github.com/google/uuid`：ID 生成。
- 新增依赖或替换选型必须写回本节与 `docs/TAD.md`。

## 10. 提交前检查

- [ ] `go build ./...`、`go vet ./...`、`go test -race ./...` 通过
- [ ] 需求变了 → `docs/PRD.md`；架构 / 流程变了 → `docs/TAD.md`；代码改动 → `docs/CHANGELOG.md`
- [ ] 命令、目录结构、实现约束变了 → 本文件
- [ ] 文档之间没有矛盾，验收标准可测试
- [ ] 未上线阶段不留兼容分支、旧命名或双写路径
