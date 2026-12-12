# PureTun（纯洞）

PureTun 是 Go 编写的内网穿透服务。客户端使用标准 OpenSSH，通过 `ssh -R` 建立 HTTP/HTTPS 或 TCP 隧道，不需要安装专用客户端。

**当前已完成 M9。** SSH 接入、反代、证书热加载和本机管理 CLI 可用。用户与业务配置使用 SQLite，空库拒绝 SSH 登录。Web 管理面板、持久映射、PWA 和在线远程访问仍待后续阶段实现。

## 快速开始

需要 Go 1.26 或兼容的更新版本。

```bash
make build
umask 077
printf 'APP_SECRET_KEY=%s\n' "$(./bin/puretun generate-key)" > .env  # 仅初次部署且 .env 不存在时
./bin/puretun init                                                # 生成可选的 config.yaml
./bin/puretun serve
```

服务启动后，在另一个终端创建隧道账号，记下仅展示一次的随机密码。

```bash
./bin/puretun account add alice --duration 4h --expiry 720h
ssh -T -p 42222 -R http:0:localhost:3000 alice@tunnel.example.com
```

`tunnel.example.com` 是示例域名。部署时将 `domain.root` 改为自己的域名，并设置根域和通配子域的 DNS。未注册或密码不正确的用户无法建立隧道。公网 HTTP 映射在当前阶段没有 Web 访问鉴权，勿发布私有服务。

## 配置与运维

- 可管理业务配置按 SQLite > 进程环境变量 > `.env` > `config.yaml` > 内置模板 > 代码默认值合成。监听、SQLite 路径和 `APP_SECRET_KEY` 等基础设施配置不能写入 SQLite 覆盖。
- 唯一默认模板位于 [内置配置](cmd/puretun/config.default.yaml)，环境变量清单见 [.env.example](.env.example)。配置目录和数据库应为服务账号独占。
- `puretun settings show` 展示有效值、来源、期望值和配置版本，不返回密钥或凭据。`puretun db backup <path>` 生成一致的在线快照。
- [操作手册](docs/OPERATIONS.md)包含命令、恢复、密钥轮换、容器和 systemd 部署步骤。

## 开发文档

- [工作规则](AGENTS.md)
- [产品需求](docs/PRD.md)
- [技术架构](docs/TAD.md)
- [编码计划](docs/CODING_PLAN.md)
- [远程资源评估](docs/ASSETS.md)
- [变更日志](docs/CHANGELOG.md)
