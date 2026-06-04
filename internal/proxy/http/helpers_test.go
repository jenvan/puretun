package httpproxy

import (
	"context"
	"net"
)

// dialTCP 构造一个直接 TCP 拨号的 DialFunc，用于测试环境下绕过 SSH 通道。
func dialTCP(addr string) DialFunc {
	return func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}
}
