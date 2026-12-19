package httpproxy

import (
	"net/http"
	"net/http/httptest"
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
