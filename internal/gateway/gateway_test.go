package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func tagHandler(tag string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, tag) })
}

func TestHostDispatch(t *testing.T) {
	g := New("tunnel.test", tagHandler("api"), tagHandler("web"), tagHandler("tunnel"))
	cases := []struct {
		host, path string
		want       string
		status     int
	}{
		{"tunnel.test", "/api/me", "api", 200},
		{"tunnel.test", "/health", "api", 200},
		{"tunnel.test", "/", "web", 200},
		{"tunnel.test", "/settings", "web", 200},
		{"tunnel.test:8443", "/admin", "web", 200},
		{"TUNNEL.TEST.", "/api/auth/csrf", "api", 200},
		{"alice.tunnel.test", "/", "tunnel", 200},
		{"a.b.tunnel.test", "/", "", 404},
		{"evil.test", "/", "", 404},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Host = tc.host
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("%s%s 期望 %d，实际 %d", tc.host, tc.path, tc.status, rec.Code)
		}
		if tc.want != "" && rec.Body.String() != tc.want {
			t.Fatalf("%s%s 期望 %q，实际 %q", tc.host, tc.path, tc.want, rec.Body.String())
		}
	}
}

var _ = http.MethodGet

func TestOriginAssociationOnAnySubdomain(t *testing.T) {
	g := New("tunnel.test", tagHandler("api"), tagHandler("web"), tagHandler("tunnel"))
	req := httptest.NewRequest("GET", "/.well-known/web-app-origin-association", nil)
	req.Host = "nas.tunnel.test"
	rec := httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("关联文件响应异常: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Body.String() != `{"http://tunnel.test/":{"scope":"/"},"http://tunnel.test":{"scope":"/"}}` {
		t.Fatalf("关联文件内容异常: %s", rec.Body.String())
	}
}

func TestConfiguredRootHosts(t *testing.T) {
	g := New("tunnel.test", tagHandler("api"), tagHandler("web"), tagHandler("tunnel"))
	g.SetRootHosts(func() []string { return []string{"www.tunnel.test", "EXAMPLE.ORG."} })
	for _, host := range []string{"www.tunnel.test", "example.org"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != "web" {
			t.Fatalf("配置的根域别名 %s 未进入根域 Web: %d %q", host, rec.Code, rec.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Host = "www.tunnel.test"
	rec := httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "api" {
		t.Fatalf("根域别名 API 路由异常: %d %q", rec.Code, rec.Body.String())
	}
}

func TestUnknownHostResponse(t *testing.T) {
	g := New("tunnel.test", tagHandler("api"), tagHandler("web"), tagHandler("tunnel"))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "unknown.test"
	rec := httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || rec.Body.String() != "404 page not found\n" {
		t.Fatalf("默认未知域名响应异常: %d %q", rec.Code, rec.Body.String())
	}
	g.SetUnknownHost(func() (int, string) { return http.StatusForbidden, "未配置域名" })
	rec = httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || rec.Body.String() != "未配置域名\n" || rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("自定义未知域名响应异常: %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "a.b.tunnel.test"
	rec = httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || rec.Body.String() != "未配置域名\n" {
		t.Fatalf("非法子域未使用自定义未知域名响应: %d %q", rec.Code, rec.Body.String())
	}
}
