# 隧道压测工具

用于 M15 验收：建立大量 SSH 反向隧道并采样服务端 goroutine、堆、RSS 与 CPU。

```bash
# 服务端需提高用户配额、文件描述符，并按需关闭鉴权频控
bin/puretun user add loadtest --max-connections 2000 --max-mappings 2000
bin/puretun user key add loadtest --name load --key-file ~/.ssh/id_ed25519.pub

go build -o bin/loadtest ./tools/loadtest
ulimit -n 20000
./bin/loadtest -addr 127.0.0.1:42222 -user loadtest -key ~/.ssh/id_ed25519 \
  -count 1000 -ramp 100 -hold 15s \
  -stats-socket /tmp/puretun.sock -server-pid "$(pgrep -f 'puretun serve')" \
  -out load-report.json
```

每个隧道是一条独立 SSH 连接 + 一条临时 HTTP 转发（`-R http:0:...`），绑定保持空闲，不发送业务请求。工具通过 admin Unix socket 的 `/api/stats` 读取会话/绑定/goroutine/heap，通过 `ps` 读取 RSS/CPU；结束时关闭全部连接并在 3 秒后检查回收。报告含建连 p50/p95/max、峰值采样与清理后状态；失败或未回收到基线时退出码非零。

压测条件（1000 隧道）需要：回环网络、服务端用户配额足够、`ulimit -n` 足够（建议 20000）、鉴权频控关闭或放行同一 IP（`PURETUN_RATELIMIT_ENABLED=false`）。不要把该工具暴露为公网接口。
