# PureTun 编码计划

按里程碑组织，每个里程碑结束应可运行可验证；上一里程碑稳定后再进入下一个。

**整体进度**：M0 → M8 全部完成（7 包测试全绿，可一键构建）。下方各里程碑保留作历史与设计参考。

## 里程碑 M0：项目骨架（半天）✓ 完成

- `go mod init github.com/.../puretun`（路径在落地时决定并写回 `AGENTS.md`）。
- 建立目录树：`cmd/puretun`、`internal/{config,sshd,proxy/http,proxy/tcp,session,admin,util}`、`configs/`。
- 引入基础依赖：`golang.org/x/crypto/ssh`、`gopkg.in/yaml.v3`、`github.com/spf13/cobra`、`log/slog`。
- 编写最小 `main.go`，能识别 `serve` / `version` 子命令但不实际启动。
- `Makefile` 或 `taskfile`：`build / test / vet / run`。
- **验收**：`go build ./...`、`go vet ./...` 通过；`puretun version` 可输出。

## 里程碑 M1：配置加载与 token 模型（1 天） ✓ 完成

- `internal/config`：YAML schema、加载器、字段校验、原子写。
  - 字段覆盖优先级：CLI flag > YAML > 默认值（R-22）。
  - 新增 `ratelimit` 配置块（R-23）。
- `internal/session`：`Token`、`Session`、`Registry` 数据结构与单元测试。
- `internal/util/subdomain`：随机子域生成器（去歧义字符）。
- `internal/util/ratelimit`：滑动窗口频控（按 IP 计数 + 封禁表）。
- `cmd/puretun/cmd/serve.go` 新增 flag：`--ssh-listen / --http-listen / --https-listen / --tcp-port-min / --tcp-port-max`。
- 配置变更触发：先支持启动时加载；SIGHUP 留预留位。
- **验收**：单元测试覆盖配置往返、CLI 覆盖 YAML、token CRUD、注册表索引一致性、频控窗口与封禁解除。

## 里程碑 M2：SSH 接入与 token 鉴权（2 天） ✓ 完成

- `internal/sshd`：实例化 `ssh.ServerConfig`，注册 `PasswordCallback` 校验 token。
- **认证前置频控**：`PasswordCallback` 内首先调用 `ratelimit.Check(remoteIP)`，超限直接返回认证失败（R-23）。
- 拒绝 `exec` / `pty-req` 请求；接受 session channel 与空 `shell` 用于 stderr 输出（R-21）。
- 解析 `tcpip-forward` 全局请求，根据 `BindPort` 分流；当前仅打印日志，不分配资源。
- token 独占检测：进入 `Registry.byToken` 前判断重复连接。
- **验收**：用 `ssh -R` 连接成功，日志正确打印 token 与 BindPort 解析结果；重复 token 被拒绝；连续错误密码触发频控封禁。

## 里程碑 M3：TCP 反向代理（1.5 天） ✓ 完成

- `internal/proxy/tcp`：端口池、`net.Listen` 管理、回收逻辑。
- 对接 `sshd`：在 `tcpip-forward` 命中 TCP 时分配端口、启动监听器、每个外部连接 `OpenChannel("forwarded-tcpip", ...)` 双向 `io.Copy`。
- 流量统计写入 `Session.BytesIn/Out`。
- **验收**：`ssh -R 0:localhost:5432 token@host` 后用 `psql -h host -p <分配端口>` 连通本地服务；断开后端口自动释放。

## 里程碑 M4：HTTP 反向代理（2 天） ✓ 完成

- `internal/proxy/http`：80 监听、Host 路由、子域注册表。
- 转发实现：保持透传，避免修改 body / header；WebSocket / SSE 兼容验证。
- 子域分配走 `util/subdomain`，写回 `Session.Subdomain`，并通过 SSH banner 输出最终 URL。
- **验收**：`ssh -R 80:localhost:3000 token@host` 后 `curl http://<子域>.tunnel.example.com` 命中本地服务；WebSocket demo 可连。

## 里程碑 M5：HTTPS 与证书管理（1 天） ✓ 完成

- 443 监听复用 80 的路由层，外层套 `crypto/tls`。
- 配置加载：`tls.certs` 列表 → 构建 SNI 选证逻辑。
- `cert reload` 命令：内存中替换 `tls.Config.GetCertificate` 闭包持有的证书结构。
- **验收**：自签证书或本地 mkcert 测试 HTTPS 路由通；reload 不中断已有连接。

## 里程碑 M6：会话生命周期（1 天） ✓ 完成

- 实现 `Session` 定时器：到期自动 `Close`，触发资源释放。
- 全局默认 + token 级覆盖的优先级解析。
- 续期 / 缩短：调整定时器与 `ExpiresAt`。
- **验收**：单元测试覆盖时长解析；集成测试用短时长（如 5s）验证到期断连。

## 里程碑 M7：管理面（CLI 优先）（2 天） ✓ 完成

- `internal/admin`：基于 Unix socket 的 JSON over HTTP handler。
- CLI 子命令实现（cobra）：`token / session / cert / status / stats / reload`。
- 同一组 handler 暴露为可选的 HTTP API（默认关闭，需显式开启 + token + IP 白名单）。
- 写入路径与 YAML 原子写打通。
- **验收**：CLI 完整跑一遍 token 生命周期、session kick / extend、cert reload。

## 里程碑 M8：可观测与打磨（1 天） ✓ 完成

- 结构化日志（`log/slog`）：连接建立 / 关闭、流量 summary、错误。
- 流量统计接口、Top token。
- README 与运行手册。
- systemd unit 与 Docker 镜像草稿。
- **验收**：长跑 1 小时无泄漏；`puretun stats` 输出符合预期。

## 时间汇总

约 **11.5 工作日**（不含联调与文档润色）。建议每完成一个里程碑写一条 `docs/CHANGELOG.md` 并把外部依赖、目录变化回写到 `AGENTS.md`。

## 测试策略

- 单元测试：`config`（含 CLI 覆盖、HTTP 模式判定）、`session`（注册表索引一致性、Close 幂等）、`util/subdomain`、`util/ratelimit` 优先覆盖。
- 集成测试：起一个内嵌服务端 + `golang.org/x/crypto/ssh/test` 模拟客户端，覆盖 HTTP / TCP / 时长 / 重复 token / 多 binding。
- **协议边界用例**（必须保留真实 OpenSSH 二进制脚本回归）：
  - 一条连接发多个 `-R`（R-24）
  - `-N` 模式 vs 默认 shell 模式（验证 session channel 处理与回显）
  - 非 0 `BindPort` 与 `FixedPort` 不匹配 → 拒绝
  - `token revoke / disable` 时在线 ConnSession 立即被 kick
  - listener 创建成功但 reply 失败的回滚（无残留监听器）
  - half-close / backpressure（`io.Copy` 一端 EOF 后另一端能继续传）
  - reload 与新连接并发（无注册表撕裂）
- **HTTP 路径专项**：Host 归一化（带 / 不带 port、大小写）、非法 Host、SNI 与 Host 不一致、HTTP/1.1 keep-alive、WebSocket Upgrade、SSE 长连接、HTTP/2 over TLS。
- 并发验证：`-race` 始终启用；M7 后跑一次 1k 并发隧道压测。

## 文档同步要求

- 每个里程碑结束：
  - 更新 `docs/CHANGELOG.md` 一条。
  - 把新增依赖 / 选型 / 目录变更回写 `AGENTS.md`。
  - 接口或行为变化体现在 `docs/TAD.md`。
