package httpproxy

import (
	"net/http"
	"strings"
)

// IsReservedCookie 报告 cookie 是否属于 PureTun 的内部凭据命名空间。
// 这些 cookie 不能被用户服务读取或设置。
func IsReservedCookie(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return strings.HasPrefix(lower, "puretun_") || strings.HasPrefix(lower, "__host-puretun_")
}

// FilterReservedSetCookies 移除用户上游试图设置的 PureTun 保留 cookie。
func FilterReservedSetCookies(header http.Header) {
	values := header.Values("Set-Cookie")
	if len(values) == 0 {
		return
	}
	kept := values[:0]
	for _, value := range values {
		name, _, _ := strings.Cut(value, "=")
		if !IsReservedCookie(name) {
			kept = append(kept, value)
		}
	}
	header.Del("Set-Cookie")
	for _, value := range kept {
		header.Add("Set-Cookie", value)
	}
}
