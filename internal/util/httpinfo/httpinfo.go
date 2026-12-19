// Package httpinfo 统一处理仅有可信反代才可采信的真实来源与 HTTPS 信息。
package httpinfo

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// TrustedProxy 报告直连对端是否是可作为反代的本地/私网地址。
// 公网直连客户端伪造的 X-Forwarded-* 不会被采信。
func TrustedProxy(remoteAddr string) bool {
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

// Secure 报告当前请求来自本进程 TLS，或来自可信反代且声明外部协议为 HTTPS。
func Secure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !TrustedProxy(r.RemoteAddr) {
		return false
	}
	values := strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")
	proto := strings.TrimSpace(values[len(values)-1])
	return strings.EqualFold(proto, "https")
}

// ClientIP 返回用于频控和审计的客户端 IP。仅直连对端是可信代理时，
// 才取 X-Forwarded-For 最右侧（由反代追加的真实客户端）地址。
func ClientIP(r *http.Request) string {
	remote := hostOnly(r.RemoteAddr)
	if !TrustedProxy(r.RemoteAddr) {
		return remote
	}
	values := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(values) - 1; i >= 0; i-- {
		candidate := strings.TrimSpace(values[i])
		if candidate == "" {
			continue
		}
		if ip, err := netip.ParseAddr(strings.Trim(candidate, "[]")); err == nil {
			return ip.Unmap().String()
		}
	}
	return remote
}

func hostOnly(remoteAddr string) string {
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	return strings.Trim(host, "[]")
}
