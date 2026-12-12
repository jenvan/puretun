# PureTun 操作手册

本文对应 M9 已实现行为。Web、TOTP、SSH 公钥及持久映射尚未实现，后续安排见[编码计划](CODING_PLAN.md)。

## 1. 启动与升级

按 [README](../README.md) 构建并启动。`puretun init [path]` 默认生成工作目录下的 `config.yaml`，已有文件备份为 `config.yaml.bak.<timestamp>`。默认监听 SSH `:42222`、HTTP `:80`、HTTPS `:443` 和管理 socket `/tmp/puretun.sock`；显式设置 `listen.https: ''` 可关闭独立 HTTPS 监听。默认 DB 和 SSH host key 位于工作目录，建议部署在权限受控的持久目录。

`APP_SECRET_KEY` 必须为 32 个随机字节的标准 Base64，使用 `puretun generate-key` 生成，初次部署后保持不变。无密钥或密钥与已有数据库不匹配时拒绝启动。初始化空库后，通过本机 Unix socket 创建账号，空库不会进入开放模式。

M9 不读取旧 YAML 账号及旧管理 API 配置，也不接受旧监听、日志级别或端口池覆盖 flag。可用 `init` 生成启动文件，按需重配环境变量、通过 `account add` 重建账号及凭据。要保留 SSH 服务端身份，可令 `PURETUN_HOST_KEY` 指向现有私钥。

## 2. 配置与生效

完整层级及基础设施白名单见 [TAD §3](TAD.md#3-配置分层与生效)，默认值及环境变量分别见[模板](../cmd/puretun/config.default.yaml)和[示例](../.env.example)。`serve -c <path>` 仅替换工作目录 `config.yaml`，不改变 `.env` 或数据路径的相对基准。`.env` 每行 `KEY=VALUE`，支持整行注释、单引号和双引号，不执行 shell 展开。环境变量的非字符串值使用 YAML 值，如 `false`、`0`、`[40000, 42222]`。

管理命令均通过 Unix socket 鉴权；自定义监听路径时，在客户端传 `--socket /path/to/puretun.sock`。socket 模式为 `0600`，使用服务账号或受信任运维本机身份操作。

```bash
puretun settings show
printf '0\n' | puretun settings set session.default_duration 0
puretun settings unset session.default_duration 1
```

`set` 从标准输入读取一个 YAML 值；字符串空值写为 `''`，不留空输入。命令最后的数字是 `show` 返回的 `revision`。并发更新返回冲突，先查最新版本再提交。`unset` 删除 SQLite 覆盖并回到下层配置。凭据值不出现在配置视图和错误信息中。

- 没有待重启修改时，默认连接时长和新建账号的默认有效期可热生效，只影响新连接或新账号。
- 其他 M9 设置暂存为 `pending`，重启应用。`effective` 是在用值，`desired` 是下次应用值。以 `status=applied` 和 `applied_revision` 确认生效。
- 启动应用失败时标记 `failed` 并停止提供服务。停服后用 `puretun settings inspect` 查看数据库版本，使用 `settings set/unset --offline` 校正后再启动。离线命令可加 `-c <path>`，并应使用与服务相同的工作目录及环境。
- `puretun cert reload` 热加载当前已生效证书清单中的文件；修改清单后需先重启应用。读取或解析新证书失败时保留旧证书。

## 3. 备份、恢复与轮换

```bash
puretun db backup /受保护目录/puretun.snapshot.db
# 停止服务后，在原工作目录使用相同配置和密钥恢复：
puretun db restore /受保护目录/puretun.snapshot.db
```

备份命令由服务进程执行，目标目录必须已存在且允许服务账号写入，目标文件不能已存在。快照包含 WAL 已提交数据。数据库、对应 `APP_SECRET_KEY` 和 SSH host key 分开备份，不要复制正在运行的单个 SQLite 主文件。恢复会替换目标库；命令持有离线锁，先校验快照完整性、迁移记录和密钥，失败不替换目标数据。

轮换前备份数据库并保留旧密钥，停止服务。将新密钥作为一行标准输入交给 `puretun db rotate-key`，命令用当前启动配置中的旧密钥验证安装记录，并事务化重加密。成功后用新密钥启动；历史备份使用各自对应的旧密钥。不要把密钥放进命令行参数。

## 4. 账号、连接与统计

| 命令 | 行为 |
|---|---|
| `account list` | 列出账号，不输出密码或散列 |
| `account add <account> [--duration 4h] [--expiry 720h] [--subdomain alice] [--note ...]` | 新增或覆盖账密，生成随机密码并只输出一次 |
| `account revoke <account>` | 删除账号并关闭其在线连接 |
| `account set-duration <account> <duration>` | 设置新连接时长；M9 保留 `0` 使用全局时长的行为 |
| `account set-expiry <account> <duration>` | 设置从创建时间计的有效期，`0` 为不限；创建时未指定则继承默认值 |
| `account set-subdomain <account> <label>` | 设置账号固定子域，M10 转移到映射域模型 |
| `account set-port <account> [port...]` | 设置允许显式使用的 TCP 端口；省略端口清空列表 |
| `account set-password <account> [--password-stdin]` | 重置密码；默认随机生成并输出一次，标准输入方式不回显 |
| `session list/show/kick/extend/shrink` | 列出、查看、踢出、续期或缩短在线 SSH 连接 |
| `stats` | 统计在线连接与按账号聚合的流量 |
| `version` | 显示版本与构建时间 |

密码以 Argon2id 散列保存。重置密码影响新登录；可通过 `session kick` 关闭已有连接。自定义密码长度为 12–1024 字节。

## 5. OpenSSH 用法

```bash
ssh -T -p 42222 -R http:0:localhost:3000 alice@tunnel.example.com
ssh -T -p 42222 -R https:0:localhost:3000 alice@tunnel.example.com
ssh -T -p 42222 -R tcp:0:localhost:5432 alice@tunnel.example.com
```

`-T` 保留隧道分配回显；`-N` 只建隧道，不开启 session channel。服务端拒绝 PTY 和 `exec`。当前每个账号同时允许一条 SSH 连接，其下可建立多个 `-R` 转发。固定端口走账号允许列表。M9 的出站 `ssh -D` 默认关闭，仍只提供现有全局开关和 CIDR 控制，后续阶段引入按用户授权。

## 6. 部署

- Docker Compose 先在 `.env` 或进程环境配置 `APP_SECRET_KEY`，再执行 `docker compose up -d --build`。示例发布 SSH `42222` 和 HTTP `8080`；公网部署由独立入口提供 TLS，按需发布分配给 TCP 隧道的端口。数据卷保留数据库、SSH host key 和管理 socket。容器内管理可用 `docker compose exec puretun /puretun --socket /data/puretun.sock account list`。
- [systemd 单元](../deploy/puretun.service)在 `/var/lib/puretun` 运行，可从 `/etc/puretun/puretun.env` 注入基础配置。部署时保护密钥文件，只给服务账号相应数据目录和证书读取权限。
