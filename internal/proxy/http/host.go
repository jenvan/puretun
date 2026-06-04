package httpproxy

import (
	"net"
	"strings"
)

// subdomain 从 Host header 中提取最左的标签（二级域名部分），
// 去掉端口、转小写，便于与 Router 路由表比对。
func subdomain(host string) string {
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		h = host
	}
	h = strings.ToLower(h)
	if dot := strings.IndexByte(h, '.'); dot >= 0 {
		return h[:dot]
	}
	return h
}
