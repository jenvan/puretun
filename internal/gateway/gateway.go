// Package gateway 按 Host 在根域应用与映射子域之间分流。
package gateway

import (
	"net"
	"net/http"
	"strings"
)

// Handler 是统一入口：根域承载 Web/API，映射子域进入反代网关。
type Handler struct {
	root   string
	api    http.Handler
	web    http.Handler
	tunnel http.Handler
}

// New 构造根域分发器；root 为规范化后的根域名（小写、无尾点）。
func New(root string, api, web, tunnel http.Handler) *Handler {
	return &Handler{root: strings.TrimSuffix(strings.ToLower(root), "."), api: api, web: web, tunnel: tunnel}
}

func normalizeHost(hostport string) string {
	h := hostport
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		h = host
	}
	return strings.TrimSuffix(strings.ToLower(h), ".")
}

// ServeHTTP 只接受根域、单层映射子域，其他 Host 一律 404。
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := normalizeHost(r.Host)
	switch {
	case host == h.root:
		if backendPath(r.URL.Path) {
			h.api.ServeHTTP(w, r)
			return
		}
		h.web.ServeHTTP(w, r)
	case strings.HasSuffix(host, "."+h.root):
		label := strings.TrimSuffix(host, "."+h.root)
		if label == "" || strings.Contains(label, ".") || strings.Contains(label, "/") {
			http.NotFound(w, r)
			return
		}
		h.tunnel.ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}

// backendPath 报告路径属于服务端保留路由，禁止 SPA 回退接管。
func backendPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/") ||
		p == "/ws" || strings.HasPrefix(p, "/ws/") ||
		p == "/webhooks" || strings.HasPrefix(p, "/webhooks/") ||
		p == "/authorize" ||
		p == "/health"
}
