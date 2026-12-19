// Package gateway 按 Host 在根域应用与映射子域之间分流。
package gateway

import (
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
)

// Handler 是统一入口：根域承载 Web/API，映射子域进入反代网关。
type Handler struct {
	root        string
	api         http.Handler
	web         http.Handler
	tunnel      http.Handler
	rootHosts   func() []string
	unknownHost func() (int, string)
}

// New 构造根域分发器；root 为规范化后的根域名（小写、无尾点）。
func New(root string, api, web, tunnel http.Handler) *Handler {
	return &Handler{root: strings.TrimSuffix(strings.ToLower(root), "."), api: api, web: web, tunnel: tunnel}
}

// SetRootHosts 追加可由根域 Web/API 处理的官网域名（如 www 别名）；
// 回调允许管理后设置热更新，不需要重启服务。
func (h *Handler) SetRootHosts(fn func() []string) { h.rootHosts = fn }

// SetUnknownHost 设置未配置域名的响应状态和正文解析器；回调用于后台热更新。
func (h *Handler) SetUnknownHost(fn func() (int, string)) { h.unknownHost = fn }

func (h *Handler) isRootHost(host string) bool {
	if host == h.root {
		return true
	}
	if h.rootHosts == nil {
		return false
	}
	for _, candidate := range h.rootHosts() {
		if normalizeHost(candidate) == host {
			return true
		}
	}
	return false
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
	// PWA scope_extensions 关联文件：所有映射子域统一由网关回答，
	// 不能转发给内网应用，也不能要求登录（Chromium 取它不带 cookie）。
	if r.URL.Path == "/.well-known/web-app-origin-association" {
		h.serveOriginAssociation(w, r)
		return
	}
	host := normalizeHost(r.Host)
	switch {
	case h.isRootHost(host):
		if backendPath(r.URL.Path) {
			h.api.ServeHTTP(w, r)
			return
		}
		h.web.ServeHTTP(w, r)
	case strings.HasSuffix(host, "."+h.root):
		label := strings.TrimSuffix(host, "."+h.root)
		if label == "" || strings.Contains(label, ".") || strings.Contains(label, "/") {
			writeUnknownHost(w, r, h.unknownHost)
			return
		}
		h.tunnel.ServeHTTP(w, r)
	default:
		writeUnknownHost(w, r, h.unknownHost)
	}
}

// writeUnknownHost 输出未配置域名的响应；未注入解析器时保持原 404 行为。
func writeUnknownHost(w http.ResponseWriter, r *http.Request, resolver func() (int, string)) {
	status, body := http.StatusNotFound, "404 page not found"
	if resolver != nil {
		if s, b := resolver(); s >= 400 && s <= 599 {
			status = s
			if b != "" {
				body = b
			} else if s == http.StatusNotFound {
				body = "404 page not found"
			} else if text := http.StatusText(s); text != "" {
				body = text
			} else {
				body = strconv.Itoa(s)
			}
		}
	}
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

// serveOriginAssociation 输出当前根域的 PWA 关联文件。
func (h *Handler) serveOriginAssociation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	scheme := "https"
	if r.TLS == nil && !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "http"
	}
	authority := h.root
	if _, port, err := net.SplitHostPort(r.Host); err == nil && port != "80" && port != "443" {
		authority += ":" + port
	}
	body := `{"` + scheme + `://` + authority + `/":{"scope":"/"},"` + scheme + `://` + authority + `":{"scope":"/"}}`
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(body))
}

// backendPath 报告路径属于服务端保留路由，禁止 SPA 回退接管。
func backendPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/") ||
		p == "/ws" || strings.HasPrefix(p, "/ws/") ||
		p == "/webhooks" || strings.HasPrefix(p, "/webhooks/") ||
		p == "/authorize" ||
		p == "/manifest.webmanifest" ||
		p == "/health"
}
