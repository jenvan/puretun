// Package tcpproxy 管理 TCP 端口池：分配、监听、回收。
//
// 端口池区间由 tcp_pool.range 配置，必须避开 HTTP 集合 {80, 443, 8080, 8443}。
package tcpproxy
