package session

import (
	"sync/atomic"
	"testing"
	"time"
)

func newConn(id, token string) *ConnSession {
	return NewConnSession(id, token, "1.2.3.4:5000", 0, nil)
}

func TestRegistryEnforcesTokenUniqueness(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(newConn("c1", "tok-a")); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if err := r.Register(newConn("c2", "tok-a")); err != ErrTokenInUse {
		t.Fatalf("预期 ErrTokenInUse，实际 %v", err)
	}
}

func TestAddBindingDetectsConflicts(t *testing.T) {
	r := NewRegistry()
	c := newConn("c1", "tok")
	if err := r.Register(c); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := r.AddBinding("c1", &TunnelBinding{ID: "b1", Type: TunnelHTTP, Subdomain: "abc"}); err != nil {
		t.Fatalf("first http binding: %v", err)
	}
	if err := r.AddBinding("c1", &TunnelBinding{ID: "b2", Type: TunnelHTTP, Subdomain: "abc"}); err != ErrSubdomainInUse {
		t.Fatalf("预期 ErrSubdomainInUse，实际 %v", err)
	}
	if err := r.AddBinding("c1", &TunnelBinding{ID: "b3", Type: TunnelTCP, Port: 15000}); err != nil {
		t.Fatalf("first tcp binding: %v", err)
	}
	if err := r.AddBinding("c1", &TunnelBinding{ID: "b4", Type: TunnelTCP, Port: 15000}); err != ErrPortInUse {
		t.Fatalf("预期 ErrPortInUse，实际 %v", err)
	}
}

func TestAddBindingMissingConn(t *testing.T) {
	r := NewRegistry()
	if err := r.AddBinding("ghost", &TunnelBinding{ID: "b1", Type: TunnelHTTP, Subdomain: "x"}); err != ErrSessionNotFound {
		t.Fatalf("预期 ErrSessionNotFound，实际 %v", err)
	}
}

func TestRegistryLookups(t *testing.T) {
	r := NewRegistry()
	c := newConn("c1", "tok")
	_ = r.Register(c)
	_ = r.AddBinding("c1", &TunnelBinding{ID: "b1", Type: TunnelHTTP, Subdomain: "alice"})
	_ = r.AddBinding("c1", &TunnelBinding{ID: "b2", Type: TunnelTCP, Port: 15432})

	if _, ok := r.LookupByToken("tok"); !ok {
		t.Fatalf("byToken 查询失败")
	}
	if _, ok := r.LookupBySubdomain("alice"); !ok {
		t.Fatalf("bySubdomain 查询失败")
	}
	if _, ok := r.LookupByPort(15432); !ok {
		t.Fatalf("byPort 查询失败")
	}
	if !r.SubdomainInUse("alice") {
		t.Fatalf("SubdomainInUse=false 异常")
	}
	if !r.PortInUse(15432) {
		t.Fatalf("PortInUse=false 异常")
	}
}

func TestRemoveBindingClearsIndex(t *testing.T) {
	r := NewRegistry()
	c := newConn("c1", "tok")
	_ = r.Register(c)
	_ = r.AddBinding("c1", &TunnelBinding{ID: "b1", Type: TunnelHTTP, Subdomain: "alice"})

	if err := r.RemoveBinding("c1", "b1"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if r.SubdomainInUse("alice") {
		t.Fatalf("子域索引未清理")
	}
	if len(c.Bindings()) != 0 {
		t.Fatalf("conn.bindings 未清理")
	}
}

func TestRemoveIsIdempotent(t *testing.T) {
	r := NewRegistry()
	c := newConn("c1", "tok")
	_ = r.Register(c)
	_ = r.AddBinding("c1", &TunnelBinding{ID: "b1", Type: TunnelHTTP, Subdomain: "alice"})

	closed := atomic.Int32{}
	c.SetConnCloser(func() error {
		closed.Add(1)
		return nil
	})

	if !r.Remove("c1") {
		t.Fatalf("首次 Remove 应返回 true")
	}
	if r.Remove("c1") {
		t.Fatalf("重复 Remove 应返回 false")
	}
	if closed.Load() != 1 {
		t.Fatalf("connCloser 应只被调用一次，实际 %d", closed.Load())
	}
	if r.SubdomainInUse("alice") || r.Count() != 0 {
		t.Fatalf("索引未清理")
	}
}

func TestExpiryFiresClose(t *testing.T) {
	r := NewRegistry()
	fired := make(chan struct{})
	c := NewConnSession("c1", "tok", "addr", 20*time.Millisecond, func() {
		r.Remove("c1")
		close(fired)
	})
	_ = r.Register(c)
	c.SetConnCloser(func() error { return nil })

	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatalf("到期回调未触发")
	}
	if r.Count() != 0 {
		t.Fatalf("到期后未清理")
	}
}

func TestZeroDurationNeverExpires(t *testing.T) {
	c := NewConnSession("c1", "tok", "addr", 0, func() {
		t.Fatalf("duration=0 不应触发到期")
	})
	if !c.ExpiresAt.IsZero() {
		t.Fatalf("ExpiresAt 应为零值")
	}
	time.Sleep(20 * time.Millisecond)
}
