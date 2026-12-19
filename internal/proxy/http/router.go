package httpproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"sync"
	"time"
)

// ErrMappingDisabled 表示映射已被停用，网关应拒绝新访问。
var ErrMappingDisabled = errors.New("mapping disabled")

type accessKey struct{}
type routeSubdomainKey struct{}

// WithRouteSubdomain 在改写上游 Host 时保留网关路由使用的子域标签。
func WithRouteSubdomain(ctx context.Context, subdomain string) context.Context {
	return context.WithValue(ctx, routeSubdomainKey{}, subdomain)
}

// WithAnonymous 标记请求由匿名访问建立，供通道层区分业务连接类型。
func WithAnonymous(ctx context.Context, anonymous bool) context.Context {
	return context.WithValue(ctx, accessKey{}, anonymous)
}

// IsAnonymous 报告请求是否由匿名访问建立。
func IsAnonymous(ctx context.Context) bool {
	anonymous, _ := ctx.Value(accessKey{}).(bool)
	return anonymous
}

// DialFunc 建立一条到客户端本地服务的连接（通常是 SSH forwarded-tcpip 通道）。
type DialFunc func(ctx context.Context) (net.Conn, error)

// route 持有单个绑定的私有传输层。连接池不能跨绑定复用：否则请求可能被
// 发往另一个映射（尤其是 rewrite_host 后 URL.Host 相同）或已删除的旧绑定。
type route struct {
	owner      *httputil.ReverseProxy
	anonymous  *httputil.ReverseProxy
	transports []*http.Transport
}

func newRoute(dial DialFunc) *route {
	director := func(req *http.Request) {
		req.URL.Scheme = "http"
		req.URL.Host = req.Host
		if req.Header.Get("X-Forwarded-For") == "" {
			req.Header.Set("X-Forwarded-For", req.RemoteAddr)
		}
	}
	errorHandler := func(w http.ResponseWriter, _ *http.Request, err error) {
		if errors.Is(err, ErrMappingDisabled) {
			http.Error(w, "mapping disabled", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, fmt.Sprintf("tunnel error: %v", err), http.StatusBadGateway)
	}
	newProxy := func(disableKeepAlives bool) (*httputil.ReverseProxy, *http.Transport) {
		transport := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dial(ctx)
			},
			DisableKeepAlives:   disableKeepAlives,
			IdleConnTimeout:     30 * time.Second,
			MaxIdleConnsPerHost: 8,
		}
		proxy := &httputil.ReverseProxy{
			Director:     director,
			Transport:    transport,
			ErrorHandler: errorHandler,
			ModifyResponse: func(res *http.Response) error {
				// 101 升级响应不经过普通响应包装器的 WriteHeader，统一在这里过滤保留 cookie。
				FilterReservedSetCookies(res.Header)
				return nil
			},
		}
		return proxy, transport
	}
	owner, ownerTransport := newProxy(false)
	anonymous, anonTransport := newProxy(true)
	return &route{
		owner: owner, anonymous: anonymous,
		transports: []*http.Transport{ownerTransport, anonTransport},
	}
}

func (rt *route) proxy(ctx context.Context) *httputil.ReverseProxy {
	// 匿名请求不使用连接池，避免复用所有者建立的连接，也保证匿名连接继续
	// 被通道跟踪，映射切回私有后可立即关闭。
	if IsAnonymous(ctx) {
		return rt.anonymous
	}
	return rt.owner
}

func (rt *route) closeIdle() {
	for _, transport := range rt.transports {
		transport.CloseIdleConnections()
	}
}

// Router 维护 subdomain → 绑定私有传输与拨号函数的路由表。
type Router struct {
	mu     sync.RWMutex
	routes map[string]*route
}

// NewRouter 构造路由器。
func NewRouter() *Router {
	return &Router{routes: make(map[string]*route)}
}

// ServeHTTP 根据 Host（或 rewrite_host 前保存的子域上下文）选择绑定。
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	sub := subdomain(req.Host)
	if override, ok := req.Context().Value(routeSubdomainKey{}).(string); ok && override != "" {
		sub = override
	}
	r.mu.RLock()
	rt := r.routes[sub]
	r.mu.RUnlock()
	if rt == nil {
		http.Error(w, "tunnel not found", http.StatusNotFound)
		return
	}
	rt.proxy(req.Context()).ServeHTTP(w, req)
}

// Add 注册子域到拨号函数；已存在的子域会替换并关闭旧路由的空闲连接。
func (r *Router) Add(sub string, dial DialFunc) {
	rt := newRoute(dial)
	r.mu.Lock()
	old := r.routes[sub]
	r.routes[sub] = rt
	r.mu.Unlock()
	if old != nil {
		old.closeIdle()
	}
}

// Remove 移除子域并关闭该绑定传输的空闲连接；不存在时是 no-op。
func (r *Router) Remove(sub string) {
	r.mu.Lock()
	old := r.routes[sub]
	delete(r.routes, sub)
	r.mu.Unlock()
	if old != nil {
		old.closeIdle()
	}
}

// Has 检查子域是否已注册。
func (r *Router) Has(sub string) bool {
	r.mu.RLock()
	_, ok := r.routes[sub]
	r.mu.RUnlock()
	return ok
}
