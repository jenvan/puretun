package api

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/config"
)

func TestLimiterConsumesAttemptBeforeValidation(t *testing.T) {
	l := newLimiter(time.Minute, 3, time.Minute)
	var allowed atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _ := l.allow("totp:127.0.0.1:alice"); ok {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := allowed.Load(); got != 3 {
		t.Fatalf("并发尝试只能放行 max 次，实际 %d", got)
	}
}

func TestLimiterIPv6BanKeyParsing(t *testing.T) {
	l := newLimiter(time.Minute, 2, time.Minute)
	for i := 0; i < 2; i++ {
		if ok, _ := l.allow("login:2001:db8::1:alice"); !ok {
			t.Fatal("前两次应放行")
		}
	}
	if ok, _ := l.allow("login:2001:db8::1:alice"); ok {
		t.Fatal("第三次应被限流")
	}
	bans := l.bans()
	if len(bans) != 1 || bans[0].ip != "2001:db8::1" {
		t.Fatalf("IPv6 封禁来源解析异常: %+v", bans)
	}
	l.unban("2001:db8::1")
	if len(l.bans()) != 0 {
		t.Fatalf("IPv6 解封失败: %+v", l.bans())
	}
}

func TestLoginRateLimitAppliesPerIPAcrossUsernames(t *testing.T) {
	srv, _, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 2, BanDuration: time.Minute})
	c := newClient(t, srv.URL)
	for i, name := range []string{"nobody-a", "nobody-b"} {
		if resp, _ := c.login(name, testPassword); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("随机用户名第 %d 次应 401，实际 %d", i+1, resp.StatusCode)
		}
	}
	if resp, _ := c.login("nobody-c", testPassword); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("同 IP 换用户名也应被限流，实际 %d", resp.StatusCode)
	}
}

func TestOriginRequiresExactSchemeAndPort(t *testing.T) {
	srv, _, _, _ := newTestAPI(t, config.RateLimit{Enabled: false, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	c := newClient(t, srv.URL)
	// 当前 request Host 是 httptest 的 127.0.0.1:<port>，同 scheme 同端口应通过 Origin 检查。
	if resp, _ := c.do(http.MethodPost, "/api/auth/login", map[string]string{"username": "nobody", "password": "wrong-password-123"}, map[string]string{"Origin": srv.URL}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("同源 Origin 不应被拒绝: %d", resp.StatusCode)
	}
	// 协议不同必须拒绝。
	httpsOrigin := "https://" + strings.TrimPrefix(srv.URL, "http://")
	if resp, _ := c.do(http.MethodPost, "/api/auth/login", map[string]string{"username": "nobody", "password": "wrong-password-123"}, map[string]string{"Origin": httpsOrigin}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("不同 scheme 的 Origin 应 403: %d", resp.StatusCode)
	}
	// 同主机不同端口必须拒绝（其他用户服务可能占用该端口）。
	u, _ := url.Parse(srv.URL)
	u.Host = net.JoinHostPort(u.Hostname(), "1")
	if resp, _ := c.do(http.MethodPost, "/api/auth/login", map[string]string{"username": "nobody", "password": "wrong-password-123"}, map[string]string{"Origin": u.String()}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("同主机不同端口的 Origin 应 403: %d", resp.StatusCode)
	}
}

func TestSameOriginProxyHTTPS(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://niuren.cn/", nil)
	req.Host = "niuren.cn"
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("X-Forwarded-Proto", "https")
	if !sameOrigin(req, "https://niuren.cn") || !sameOrigin(req, "https://niuren.cn:443") {
		t.Fatal("反代 HTTPS 同源 Origin 应通过")
	}
	if sameOrigin(req, "http://niuren.cn") || sameOrigin(req, "https://niuren.cn:8443") {
		t.Fatal("反代 HTTPS 不同 scheme/port 的 Origin 应拒绝")
	}
}
