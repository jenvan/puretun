package httpinfo

import (
	"net/http/httptest"
	"testing"
)

func TestUntrustedProxyHeadersIgnored(t *testing.T) {
	req := httptest.NewRequest("GET", "http://niuren.cn/", nil)
	req.RemoteAddr = "203.0.113.5:4321"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	if Secure(req) {
		t.Fatal("公网直连伪造的 X-Forwarded-Proto 不应被采信")
	}
	if got := ClientIP(req); got != "203.0.113.5" {
		t.Fatalf("公网直连伪造的 X-Forwarded-For 不应被采信: %q", got)
	}
}

func TestTrustedProxyUsesForwardedValues(t *testing.T) {
	req := httptest.NewRequest("GET", "http://niuren.cn/", nil)
	req.RemoteAddr = "127.0.0.1:4321"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "198.51.100.1, 203.0.113.8")
	if !Secure(req) {
		t.Fatal("可信反代的 HTTPS 声明应被采信")
	}
	if got := ClientIP(req); got != "203.0.113.8" {
		t.Fatalf("应取 X-Forwarded-For 最右侧客户端地址: %q", got)
	}
}

func TestTrustedProxyIncludesPrivateAddress(t *testing.T) {
	if !TrustedProxy("172.16.0.2:54321") || !TrustedProxy("[::1]:54321") || TrustedProxy("8.8.8.8:53") {
		t.Fatal("可信反代地址判断异常")
	}
}
