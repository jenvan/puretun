// Package admin 实现管理面：
//   - Server：在 Unix socket 上监听，挂 net/http handler（JSON API）。
//   - Client：CLI 侧通过 Unix socket 拨号、发 HTTP 请求、解析响应。
//   - Handler：Token / Session / Stats / Cert 操作，Server 与可选 HTTP API 共用同一组 handler。
package admin
