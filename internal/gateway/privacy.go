package gateway

import (
	"bufio"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jenvan/puretun/internal/model"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/util/httpinfo"
)

const callbackPath = "/__puretun/callback"

// PrivacyDeps 是私有 HTTP 网关的依赖。
type PrivacyDeps struct {
	Service     *service.Service
	Root        string
	Logger      *slog.Logger
	Next        http.Handler
	UnknownHost func() (int, string)
}

// Privacy 在映射子域上执行私有/匿名访问控制，再交给反向代理。
type Privacy struct {
	deps PrivacyDeps
}

// NewPrivacy 构造子域访问控制处理器。
func NewPrivacy(d PrivacyDeps) *Privacy {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	d.Root = strings.TrimSuffix(strings.ToLower(d.Root), ".")
	return &Privacy{deps: d}
}

// requestSecure 与本进程 TLS 或上游反代传入的协议头一致；网关 cookie 与
// 授权跳转必须按每个请求的实际协议决定，不能使用静态监听配置。
func requestSecure(r *http.Request) bool { return httpinfo.Secure(r) }

func (p *Privacy) gatewayCookieName(r *http.Request) string {
	if requestSecure(r) {
		return "__Host-puretun_gateway"
	}
	return "puretun_gateway"
}

func (p *Privacy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := normalizeHost(r.Host)
	label := strings.TrimSuffix(host, "."+p.deps.Root)
	if label == "" || strings.Contains(label, ".") {
		writeUnknownHost(w, r, p.deps.UnknownHost)
		return
	}
	mapping, err := p.deps.Service.MappingBySubdomain(r.Context(), label)
	if err != nil {
		writeUnknownHost(w, r, p.deps.UnknownHost)
		return
	}
	if !mapping.Enabled {
		http.Error(w, "映射已停用", http.StatusServiceUnavailable)
		return
	}
	if r.URL.Path == callbackPath {
		p.callback(w, r, mapping)
		return
	}
	if online, _, _ := p.deps.Service.MappingStats(mapping.ID); !online {
		http.Error(w, "映射离线，请等待客户端重新连接", http.StatusServiceUnavailable)
		return
	}

	owner := false
	if cookie, err := r.Cookie(p.gatewayCookieName(r)); err == nil && cookie.Value != "" {
		if granted, _, accessErr := p.deps.Service.GatewayAccess(r.Context(), cookie.Value); accessErr == nil && granted.ID == mapping.ID {
			owner = true
		} else {
			p.clearGatewayCookie(w, r)
		}
	}
	if !owner && !mapping.Anonymous {
		p.redirectAuthorize(w, r, mapping)
		return
	}
	p.serveUpstream(w, r, mapping, owner)
}

// rootHostWithPort 保留请求 Host 的端口（开发/非标准端口部署），避免跳转丢失端口。
func (p *Privacy) rootHostWithPort(r *http.Request, label string) string {
	host := r.Host
	prefix := label + "."
	if strings.HasPrefix(strings.ToLower(host), strings.ToLower(prefix)) {
		host = host[len(prefix):]
	}
	if host == "" {
		return p.deps.Root
	}
	return host
}

func (p *Privacy) redirectAuthorize(w http.ResponseWriter, r *http.Request, mapping model.Mapping) {
	scheme := "http"
	if requestSecure(r) {
		scheme = "https"
	}
	rootHost := p.rootHostWithPort(r, mapping.Subdomain)
	target := scheme + "://" + rootHost + "/authorize?mapping=" + url.QueryEscape(mapping.ID) + "&return=" + url.QueryEscape(r.URL.RequestURI())
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, target, http.StatusFound)
}

func (p *Privacy) callback(w http.ResponseWriter, r *http.Request, mapping model.Mapping) {
	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "缺少授权码", http.StatusBadRequest)
		return
	}
	granted, token, returnPath, err := p.deps.Service.ConsumeGatewayCode(r.Context(), code)
	if err != nil || granted.ID != mapping.ID {
		http.Error(w, "授权码无效或已过期", http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(returnPath, "/") || strings.HasPrefix(returnPath, "//") {
		returnPath = "/"
	}
	http.SetCookie(w, &http.Cookie{
		Name: p.gatewayCookieName(r), Value: token, Path: "/", HttpOnly: true, Secure: requestSecure(r),
		SameSite: http.SameSiteLaxMode, MaxAge: int(p.deps.Service.GatewayTTL().Seconds()),
	})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, returnPath, http.StatusFound)
}

func (p *Privacy) clearGatewayCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: p.gatewayCookieName(r), Value: "", Path: "/", HttpOnly: true, Secure: requestSecure(r), MaxAge: -1, SameSite: http.SameSiteLaxMode})
}

// serveUpstream 剥离网关凭据与内部头后交给反代；同时防止用户服务覆盖网关 cookie。
func (p *Privacy) serveUpstream(w http.ResponseWriter, r *http.Request, mapping model.Mapping, owner bool) {
	kept := make([]string, 0, 4)
	for _, cookie := range r.Cookies() {
		if httpproxy.IsReservedCookie(cookie.Name) {
			continue
		}
		kept = append(kept, cookie.Name+"="+cookie.Value)
	}
	if len(kept) == 0 {
		r.Header.Del("Cookie")
	} else {
		r.Header.Set("Cookie", strings.Join(kept, "; "))
	}
	for name := range r.Header {
		if strings.HasPrefix(strings.ToLower(name), "x-puretun-") || strings.EqualFold(name, "X-Forwarded-User") {
			r.Header.Del(name)
		}
	}
	ctx := httpproxy.WithAnonymous(r.Context(), !owner)
	if mapping.RewriteHost && mapping.TargetHost != "" {
		// 保留路由子域标签，但让目标应用看到其声明的目标地址作为 Host。
		ctx = httpproxy.WithRouteSubdomain(ctx, mapping.Subdomain)
		host := mapping.TargetHost
		if mapping.TargetPort > 0 {
			host = net.JoinHostPort(mapping.TargetHost, strconv.Itoa(mapping.TargetPort))
		}
		r.Host = host
		if origin := r.Header.Get("Origin"); origin != "" {
			r.Header.Set("Origin", "http://"+host)
		}
	}
	guarded := &responseGuard{ResponseWriter: w}
	p.deps.Next.ServeHTTP(guarded, r.WithContext(ctx))
}

// responseGuard 过滤用户服务试图设置的保留 cookie，同时保留 Flush/Hijack 能力供 WebSocket/SSE 使用。
type responseGuard struct{ http.ResponseWriter }

func (g *responseGuard) filter() {
	values := g.Header().Values("Set-Cookie")
	if len(values) == 0 {
		return
	}
	kept := values[:0]
	for _, v := range values {
		name, _, _ := strings.Cut(v, "=")
		if !httpproxy.IsReservedCookie(name) {
			kept = append(kept, v)
		}
	}
	g.Header().Del("Set-Cookie")
	for _, v := range kept {
		g.Header().Add("Set-Cookie", v)
	}
}

func (g *responseGuard) WriteHeader(code int) {
	g.filter()
	g.ResponseWriter.WriteHeader(code)
}

func (g *responseGuard) Write(data []byte) (int, error) {
	g.filter()
	return g.ResponseWriter.Write(data)
}

func (g *responseGuard) Flush() {
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *responseGuard) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := g.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("底层连接不支持 hijack")
	}
	return h.Hijack()
}

func (g *responseGuard) Unwrap() http.ResponseWriter { return g.ResponseWriter }
