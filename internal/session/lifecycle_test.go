package session

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestExtendIncreasesDuration(t *testing.T) {
	r := NewRegistry()
	c := NewConnSession("c1", "tok", "addr", 100*time.Millisecond, func() {
		t.Errorf("到期回调不应触发（被 extend 推后）")
	})
	c.SetConnCloser(func() error { return nil })
	_ = r.Register(c, 0)
	defer r.Remove("c1")

	original := c.ExpiresAt
	expires, ok := r.Extend("c1", time.Hour)
	if !ok || !expires.After(original.Add(time.Minute)) {
		t.Fatalf("Extend 未生效: ok=%v new=%v old=%v", ok, expires, original)
	}
	time.Sleep(150 * time.Millisecond)
}

func TestReduceShortensDuration(t *testing.T) {
	r := NewRegistry()
	c := NewConnSession("c1", "tok", "addr", time.Hour, func() {
		r.Remove("c1")
	})
	c.SetConnCloser(func() error { return nil })
	_ = r.Register(c, 0)

	if _, ok := r.Reduce("c1", time.Hour-50*time.Millisecond); !ok {
		t.Fatalf("Reduce 失败")
	}
	// 缩短到 ~50ms 后会通过 Reschedule 的 onExpire 调用 r.Remove
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if r.Count() == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("缩短后 2s 内未触发自动 Remove")
}

func TestSetDurationZeroNeverExpires(t *testing.T) {
	r := NewRegistry()
	c := NewConnSession("c1", "tok", "addr", 50*time.Millisecond, func() {
		t.Errorf("SetDuration(0) 后不应触发到期")
	})
	c.SetConnCloser(func() error { return nil })
	_ = r.Register(c, 0)
	defer r.Remove("c1")

	expires, ok := r.SetDuration("c1", 0)
	if !ok || !expires.IsZero() {
		t.Fatalf("SetDuration(0) 期待 ExpiresAt 为零值，实际 %v", expires)
	}
	time.Sleep(150 * time.Millisecond)
}

func TestKickClosesImmediately(t *testing.T) {
	r := NewRegistry()
	closed := atomic.Bool{}
	c := NewConnSession("c1", "tok", "addr", time.Hour, nil)
	c.SetConnCloser(func() error { closed.Store(true); return nil })
	_ = r.Register(c, 0)

	if !r.Kick("c1") {
		t.Fatalf("Kick 应返回 true")
	}
	if !closed.Load() {
		t.Fatalf("Kick 应触发 connCloser")
	}
	if r.Count() != 0 {
		t.Fatalf("Kick 后 registry 未清理")
	}
	if r.Kick("c1") {
		t.Fatalf("重复 Kick 应返回 false")
	}
}

func TestExtendUnknownConn(t *testing.T) {
	r := NewRegistry()
	if _, ok := r.Extend("ghost", time.Minute); ok {
		t.Fatalf("不存在的 connID 应返回 false")
	}
}

func TestReduceClampsToZero(t *testing.T) {
	r := NewRegistry()
	c := NewConnSession("c1", "tok", "addr", 100*time.Millisecond, func() {
		r.Remove("c1") // 应不被调用
	})
	c.SetConnCloser(func() error { return nil })
	_ = r.Register(c, 0)

	// 减去 5 分钟：应立即关闭连接（走 Remove 路径而非到期路径）
	if _, ok := r.Reduce("c1", 5*time.Minute); !ok {
		t.Fatalf("Reduce 失败")
	}
	if r.Count() != 0 {
		t.Fatalf("Reduce 到 0 后应立即移除")
	}
}
