// Package sshd 实现 SSH 服务端：账号鉴权、tcpip-forward 处理、客户端回显。
//
// 关键约束：
//   - 拒绝 pty-req / exec 等交互式请求；session channel 上的 shell 请求回成功但不提供 I/O，
//     仅用于保持连接并通过 stderr 输出分配信息（R-21）。
//   - 每个账号同时只允许一个连接（R-02）。
//
// 详细流程见 docs/TAD.md。
package sshd
