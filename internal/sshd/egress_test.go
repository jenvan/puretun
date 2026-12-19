package sshd

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"
)

type fakeConn struct{ net.Conn }

func TestDialEgressFiltersDeniedAndUsesFixedIP(t *testing.T) {
	deny := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	resolve := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.1.2.3"), netip.MustParseAddr("127.0.0.2")}, nil
	}
	var dialed []string
	dial := func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		return &fakeConn{}, nil
	}
	conn, err := dialEgressWith(context.Background(), "target.test", 5432, deny, 2, resolve, dial)
	if err != nil || conn == nil {
		t.Fatalf("拨号失败: %v", err)
	}
	if len(dialed) != 1 || dialed[0] != "127.0.0.2:5432" {
		t.Fatalf("应只拨号已检查的固定 IP，实际 %v", dialed)
	}
}

func TestDialEgressRejectsAllDenied(t *testing.T) {
	deny := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	resolve := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.9.9.9")}, nil
	}
	called := false
	dial := func(context.Context, string, string) (net.Conn, error) { called = true; return &fakeConn{}, nil }
	if _, err := dialEgressWith(context.Background(), "evil.test", 80, deny, 2, resolve, dial); !errors.Is(err, errEgressDenied) {
		t.Fatalf("应拒绝解析后命中的网段: %v", err)
	}
	if called {
		t.Fatalf("被拒绝的目标不应拨号")
	}
}

func TestDialEgressRetriesWithFreshResolution(t *testing.T) {
	var mu sync.Mutex
	attempt := 0
	resolve := func(context.Context, string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		attempt++
		if attempt == 1 {
			return []netip.Addr{netip.MustParseAddr("127.0.0.2")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("127.0.0.3")}, nil
	}
	var dialed []string
	dial := func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		if len(dialed) == 1 {
			return nil, errors.New("refused")
		}
		return &fakeConn{}, nil
	}
	conn, err := dialEgressWith(context.Background(), "retry.test", 22, nil, 2, resolve, dial)
	if err != nil || conn == nil {
		t.Fatalf("重试后应成功: %v", err)
	}
	if len(dialed) != 2 || dialed[0] != "127.0.0.2:22" || dialed[1] != "127.0.0.3:22" {
		t.Fatalf("重试未重新解析: %v", dialed)
	}
}

func TestDialEgressLiteralIPDenied(t *testing.T) {
	deny := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	dial := func(context.Context, string, string) (net.Conn, error) { return &fakeConn{}, nil }
	if _, err := dialEgressWith(context.Background(), "127.0.0.1", 80, deny, 2, nil, dial); !errors.Is(err, errEgressDenied) {
		t.Fatalf("字面 IP 命中 deny 应拒绝: %v", err)
	}
}

func TestDialEgressRejectsZonedIPv6(t *testing.T) {
	deny := []netip.Prefix{netip.MustParsePrefix("::1/128")}
	dialed := false
	dial := func(context.Context, string, string) (net.Conn, error) { dialed = true; return &fakeConn{}, nil }
	if _, err := dialEgressWith(context.Background(), "::1%lo0", 80, deny, 1, nil, dial); !errors.Is(err, errEgressDenied) {
		t.Fatalf("带 zone 的回环 IPv6 应被拒绝: %v", err)
	}
	if dialed {
		t.Fatal("带 zone 的拒绝目标不应拨号")
	}
}

func TestDialEgressInvalidPort(t *testing.T) {
	_, err := dialEgressWith(context.Background(), "example.test", 0, nil, 1, func(context.Context, string) ([]netip.Addr, error) { return nil, nil }, nil)
	if err == nil {
		t.Fatal("非法端口应报错")
	}
	_ = time.Second
}
