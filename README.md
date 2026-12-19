# PureTun（纯洞）

PureTun 是 Go 编写的内网穿透服务。客户端使用标准 OpenSSH，通过 `ssh -R` 建立 HTTP/HTTPS 或 TCP 隧道，不需要安装专用客户端。

**当前实现基线：M18。** SSH 接入（口令与具名公钥）、多用户多连接、持久映射与子域/端口预约、HTTP/TCP 反代、证书热加载、本机管理 CLI、管理后台（含备份上传恢复与移动端卡片）、PWA，以及在线 SSH/VNC/RDP 可用。TCP 映射支持仅 SSH 本地转发和映射级访问公钥。用户与业务配置使用 SQLite，空库拒绝登录。

未登录访问官网首页域名根路径时显示软件介绍首页；默认域名是 `puretun.cn`，可通过管理后台 `web.homepage_hosts` 或环境变量 `PURETUN_WEB_HOMEPAGE_HOSTS` 配置多个域名（逗号分隔）。其他域名未登录访问根路径仍直接显示登录入口；登录后根路径继续是控制台首页。配置的域名同时作为根域别名受理。

## 快速开始

需要 Go 1.26 或兼容的更新版本。

```bash
make web-build     # 构建前端并嵌入二进制（首次或前端改动后）
make build
umask 077
printf 'APP_SECRET_KEY=%s\n' "$(./bin/puretun generate-key)" > .env  # 仅初次部署且 .env 不存在时
./bin/puretun init                                                # 生成可选的 config.yaml
./bin/puretun serve
```

首次启动会在控制台输出一次性管理员初始化令牌，打开 `https://<根域>/setup` 创建管理员；也可运行 `./bin/puretun setup-token` 重新签发。

服务启动后，在另一个终端创建用户，记下仅展示一次的随机密码；推荐再登记一把具名公钥。

```bash
./bin/puretun user add alice --duration 4h --expiry 720h
./bin/puretun user key add alice --name laptop --key-file ~/.ssh/id_ed25519.pub

# 创建持久映射：HTTP 自动分配固定子域，命令中的端口固定写 0
./bin/puretun mapping add alice web --protocol http --target localhost:3000
# ID: mp-kvdqamut82  Subdomain: alice
ssh -T -i ~/.ssh/id_ed25519 -p 42222 alice@tunnel.example.com -R mp-kvdqamut82:0:localhost:3000
# Allocated port 80 for remote forward to localhost:3000
# HTTP tunnel: http://alice.tunnel.example.com

# 公网 TCP（auto 随机、fixed 预约；fixed 需先授权端口）
./bin/puretun user set-port alice 15432
./bin/puretun mapping add alice db --protocol tcp --target localhost:5432 --tcp-mode fixed --tcp-port 15432
ssh -T -i ~/.ssh/id_ed25519 -p 42222 -R <映射ID>:0:localhost:5432 alice@tunnel.example.com

# 推荐：仅 SSH 本地转发（不开放公网端口），访问端用 -L
./bin/puretun mapping add alice dbssh --protocol tcp --tcp-access ssh --target localhost:5432
ssh -T -i ~/.ssh/id_ed25519 -p 42222 -R <映射ID>:0:localhost:5432 alice@tunnel.example.com
ssh -N -i ~/.ssh/id_ed25519 -p 42222 -L 13306:<映射ID>:5432 alice@tunnel.example.com

# 临时快捷隧道（不建持久映射）
ssh -T -p 42222 -R http:0:localhost:3000 alice@tunnel.example.com
```

`tunnel.example.com` 是示例域名。部署时将 `domain.root` 改为自己的域名，并设置根域和通配子域的 DNS。未注册、被禁用或过期的用户无法建立隧道。HTTP 映射默认仅所有者可访问：浏览器访问子域会跳转根域登录/授权，通过后写入 host-only 网关会话；需要在映射页显式开启「允许匿名」才会放行未登录访问。TCP 映射可在“访问”中管理映射级 SSH 访问公钥，对方无需账号即可通过 `ssh -L` 访问单个映射；任何账号/密钥都不能访问其他用户映射。同一用户可在配额内保持多条 SSH 连接，单条连接可挂多个 `-R`；协议、固定公网端口、访问方式或声明目标变化后需重新执行命令，`mapping update` 或映射页会给出提示。

## Docker 生产部署

仓库根目录提供两套直接使用已构建镜像的 Compose：

- [compose.prod.yaml](compose.prod.yaml)：bridge 网络，适合上游已有 Caddy 终止 HTTPS 的部署；
- [compose.host.yaml](compose.host.yaml)：host 网络，由 PureTun 自己监听 80/443、管理证书并开放完整 TCP 端口池。

上游 Caddy 模式：

```bash
cp .env.example .env   # 至少填写 APP_SECRET_KEY、PURETUN_DOMAIN_ROOT
# 镜像仓库为公开仓库，无需 docker login；若改为私有仓库再登录
docker compose -f compose.prod.yaml up -d
docker compose -f compose.prod.yaml logs puretun   # 查看首次初始化令牌
```

`compose.prod.yaml` 只在本机 `127.0.0.1:40080` 发布 Web 端口，另发布 SSH `42222`；PureTun 不监听 443，也不需要上传证书。Caddy 负责 TLS，把根域和需要的子域代理到 `127.0.0.1:40080`，并保留 `Host`、传递 `X-Forwarded-Proto: https`；PureTun 只采信来自回环/私网反代的转发头，Caddy 应与 PureTun 同机或位于私网。Caddyfile 示例：

```caddyfile
puretun.cn, www.puretun.cn {
    reverse_proxy 127.0.0.1:40080
}

*.puretun.cn {
    tls {
        dns <你的 DNS 提供商> {env.DNS_API_TOKEN}
    }
    reverse_proxy 127.0.0.1:40080
}
```

`*.puretun.cn` 站点用于 HTTP 映射子域；通配证书通常需要 DNS challenge。若 Caddy 也是容器，请使用同一 Docker 网络或 `host.docker.internal:40080`，不要使用容器内的 `127.0.0.1`。非 host 模式不发布公网 TCP 池：优先使用 SSH 本地转发（`tcp_access=ssh`），需要公网 TCP 直连时改用 `compose.host.yaml` 或显式发布端口。若要让未配置域名也由 PureTun 返回可配置状态/正文，需要在 Caddy 增加 catch-all 站点将其代理到 `40080`；否则 Caddy 会自行返回 404。

host 模式：

```bash
docker compose -f compose.host.yaml up -d
```

host 模式直接监听 `80/443/42222` 及 TCP 端口池，PureTun 自己终止 HTTPS；首次可通过 HTTP 登录管理后台上传证书，上传后 443 热加载生效。宿主已有 PureTun/systemd 服务需先停止以避免端口冲突；该模式仅适用于 Linux 服务器。

二进制发布由 GitHub Actions 在推送 tag 时触发：`git tag v1.2.3 && git push origin v1.2.3`。矩阵包含 `linux/amd64`、`darwin/arm64`、`windows/amd64`，不构建 386；普通 `main` 推送不构建二进制。

## 配置与运维

- 可管理业务配置按 SQLite > 进程环境变量 > `.env` > `config.yaml` > 内置模板 > 代码默认值合成。监听、SQLite 路径和 `APP_SECRET_KEY` 等基础设施配置不能写入 SQLite 覆盖。M10 新增 `tcp_pool.web_only_range`（Web-only 逻辑端口）与 `account_defaults.max_connections` / `max_mappings` / `allow_tcp` 配额默认值。
- 唯一默认模板位于 [内置配置](cmd/puretun/config.default.yaml)，环境变量清单见 [.env.example](.env.example)。配置目录和数据库应为服务账号独占。
- `puretun settings show` 展示有效值、来源、期望值和配置版本，不返回密钥或凭据。`puretun db backup <path>` 生成一致的在线快照。未配置域名的 HTTP 状态与纯文本正文可在“设置”中通过 `web.unknown_host_status` / `web.unknown_host_body` 配置，默认 404。
- [操作手册](docs/OPERATIONS.md)包含命令、恢复、密钥轮换、容器和 systemd 部署步骤。

## 开发文档

- [工作规则](AGENTS.md)
- [产品需求](docs/PRD.md)
- [技术架构](docs/TAD.md)
- [编码计划](docs/CODING_PLAN.md)
- [远程资源评估](docs/ASSETS.md)
- [变更日志](docs/CHANGELOG.md)

## 开发前端

```bash
make web-install   # pnpm install --frozen-lockfile
make web-dev       # Vite 开发服务器（127.0.0.1:5173）
./bin/puretun serve --web-dev   # Go 同源入口，HMR 与 API 并存
```
