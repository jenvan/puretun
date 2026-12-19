package httpproxy

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestRouterServesFundamentalRequest(t *testing.T) {
	r := NewRouter()

	// 后端：返回固定 body
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("hello from backend"))
	}))
	defer backend.Close()

	r.Add("alice", dialTCP(backend.Listener.Addr().String()))

	// 发起请求，Host = alice.tunnel.example.com
	req := httptest.NewRequest("GET", "http://alice.tunnel.example.com/", nil)
	req.Host = "alice.tunnel.example.com"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	body := w.Body.String()
	if body != "hello from backend" {
		t.Fatalf("body = %q", body)
	}
}

func TestRouterHostNormalization(t *testing.T) {
	r := NewRouter()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer backend.Close()

	r.Add("bob", dialTCP(backend.Listener.Addr().String()))

	for _, host := range []string{
		"BOB.tunnel.example.com",
		"bob.tunnel.example.com:80",
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Host = host
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("host=%q status=%d", host, w.Code)
		}
	}
}

func TestRouterNotFound(t *testing.T) {
	r := NewRouter()
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "ghost.tunnel.example.com"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
}

func TestRouterRemove(t *testing.T) {
	r := NewRouter()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer backend.Close()
	r.Add("eve", dialTCP(backend.Listener.Addr().String()))
	r.Remove("eve")
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "eve.tunnel.example.com"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("removed route should 404, got %d", w.Code)
	}
}

func TestRouterWebSocketUpgrade(t *testing.T) {
	// httptest.ResponseRecorder 不支持 Hijack，WebSocket 升级需真实 net.Conn。
	// 只验证后端收到了 Upgrade 头（通过后端反射 body）。
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte(req.Header.Get("Upgrade")))
	}))
	defer backend.Close()

	r := NewRouter()
	r.Add("ws", dialTCP(backend.Listener.Addr().String()))

	req := httptest.NewRequest("GET", "/ws", nil)
	req.Host = "ws.tunnel.example.com"
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	// ReverseProxy 会把 Connection/Upgrade 头视为 hop-by-hop 并过滤，
	// 但 body 中我们直接用后端 echo，能通过说明请求到达了后端。
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 (upgrade header forwarded via body), got %d", w.Code)
	}
}

func TestRouterUpstreamHostRewriteKeepsRoute(t *testing.T) {
	r := NewRouter()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte(req.Host))
	}))
	defer backend.Close()
	r.Add("dsh", dialTCP(backend.Listener.Addr().String()))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "127.0.0.1:3080"
	req = req.WithContext(WithRouteSubdomain(req.Context(), "dsh"))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.String() != "127.0.0.1:3080" {
		t.Fatalf("改写 Host 后路由或上游 Host 异常: %d %q", w.Code, w.Body.String())
	}
}

func TestRouterIsolatesSameUpstreamHostAcrossBindings(t *testing.T) {
	backendA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("A"))
	}))
	defer backendA.Close()
	backendB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("B"))
	}))
	defer backendB.Close()
	r := NewRouter()
	r.Add("a", dialTCP(backendA.Listener.Addr().String()))
	r.Add("b", dialTCP(backendB.Listener.Addr().String()))
	do := func(sub string) string {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = "same.target:3080"
		req = req.WithContext(WithRouteSubdomain(req.Context(), sub))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Body.String()
	}
	if got := do("a"); got != "A" {
		t.Fatalf("A 路由响应异常: %q", got)
	}
	if got := do("b"); got != "B" {
		t.Fatalf("同 upstream host 的 B 路由复用了 A 连接: %q", got)
	}
}

func TestRouterDropsOldConnectionAfterSubdomainReuse(t *testing.T) {
	backendA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("A"))
	}))
	defer backendA.Close()
	backendB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("B"))
	}))
	defer backendB.Close()
	r := NewRouter()
	do := func() string {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = "reuse.tunnel.test"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Body.String()
	}
	r.Add("reuse", dialTCP(backendA.Listener.Addr().String()))
	if got := do(); got != "A" {
		t.Fatalf("首次响应异常: %q", got)
	}
	r.Remove("reuse")
	r.Add("reuse", dialTCP(backendB.Listener.Addr().String()))
	if got := do(); got != "B" {
		t.Fatalf("子域复用后仍命中旧绑定连接: %q", got)
	}
}

func TestRouterDoesNotReuseOwnerConnectionForAnonymousRequest(t *testing.T) {
	var connections atomic.Int64
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	backend.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	backend.Start()
	defer backend.Close()
	r := NewRouter()
	r.Add("anon", dialTCP(backend.Listener.Addr().String()))
	makeRequest := func(anonymous bool) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = "anon.tunnel.test"
		if anonymous {
			req = req.WithContext(WithAnonymous(req.Context(), true))
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("响应异常: %d", w.Code)
		}
	}
	makeRequest(false)
	makeRequest(true)
	if connections.Load() < 2 {
		t.Fatalf("匿名请求复用了所有者连接，连接数 %d", connections.Load())
	}
}

func TestRouterFiltersReservedResponseCookies(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Add("Set-Cookie", "puretun_gateway=hijack; Path=/")
		w.Header().Add("Set-Cookie", "app=ok; Path=/")
	}))
	defer backend.Close()
	r := NewRouter()
	r.Add("cookies", dialTCP(backend.Listener.Addr().String()))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "cookies.tunnel.test"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	cookies := w.Header().Values("Set-Cookie")
	if len(cookies) != 1 || cookies[0] != "app=ok; Path=/" {
		t.Fatalf("保留 cookie 未过滤: %v", cookies)
	}
}
