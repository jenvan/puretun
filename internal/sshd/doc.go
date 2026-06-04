// Package sshd 实现 SSH 服务端：token 鉴权、tcpip-forward 处理、客户端回显。
//
// 关键约束：
//   - 拒绝 exec / shell / pty 请求，但接受 session channel 用于通过 stderr 输出分配信息（R-21）。
//   - 每个 token 同时只允许一个连接（R-02）。
//
// 详细流程见 docs/TAD.md。
package sshd
