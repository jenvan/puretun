package httpproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"sync"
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

// Router 维护 subdomain → DialFunc 路由表，并通过单个 httputil.ReverseProxy 处理所有请求。
type Router struct {
	mu      sync.RWMutex
	routes  map[string]DialFunc
	handler http.Handler
}

// NewRouter 构造路由器；内部 ReverseProxy 的 Transport 根据当前请求的 Host 动态路由。
func NewRouter() *Router {
	r := &Router{routes: make(map[string]DialFunc)}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			dial := ctx.Value(dialKey{}).(DialFunc)
			return dial(ctx)
		},
	}
	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = "http"
			req.URL.Host = req.Host
			if req.Header.Get("X-Forwarded-For") == "" {
				req.Header.Set("X-Forwarded-For", req.RemoteAddr)
			}
		},
		Transport: transport,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, ErrMappingDisabled) {
				http.Error(w, "mapping disabled", http.StatusServiceUnavailable)
				return
			}
			http.Error(w, fmt.Sprintf("tunnel error: %v", err), http.StatusBadGateway)
		},
	}
	r.handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		sub := subdomain(req.Host)
		if override, ok := req.Context().Value(routeSubdomainKey{}).(string); ok && override != "" {
			sub = override
		}
		r.mu.RLock()
		dial, ok := r.routes[sub]
		r.mu.RUnlock()
		if !ok {
			http.Error(w, "tunnel not found", http.StatusNotFound)
			return
		}
		ctx := context.WithValue(req.Context(), dialKey{}, dial)
		proxy.ServeHTTP(w, req.WithContext(ctx))
	})
	return r
}

type dialKey struct{}

// Add 注册子域到 dial 函数；已存在的子域被覆盖。
func (r *Router) Add(sub string, dial DialFunc) {
	r.mu.Lock()
	r.routes[sub] = dial
	r.mu.Unlock()
}

// Remove 移除子域；不存在时是 no-op。
func (r *Router) Remove(sub string) {
	r.mu.Lock()
	delete(r.routes, sub)
	r.mu.Unlock()
}

// Has 检查子域是否已注册。
func (r *Router) Has(sub string) bool {
	r.mu.RLock()
	_, ok := r.routes[sub]
	r.mu.RUnlock()
	return ok
}

// ServeHTTP 使 Router 实现 http.Handler，供 http.Server 直接使用。
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.handler.ServeHTTP(w, req)
}
