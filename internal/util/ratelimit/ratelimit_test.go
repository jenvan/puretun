package ratelimit

import (
	"testing"
	"time"
)

func TestAllowDisabled(t *testing.T) {
	l := New(Config{Enabled: false})
	defer l.Close()
	for i := 0; i < 100; i++ {
		if !l.Allow("1.1.1.1") {
			t.Fatalf("disabled 时不应拒绝")
		}
	}
}

func TestAllowWithinWindow(t *testing.T) {
	now := time.Unix(0, 0)
	l := newWithClock(Config{
		Enabled:     true,
		Window:      time.Minute,
		MaxAttempts: 3,
		BanDuration: 5 * time.Minute,
	}, func() time.Time { return now })
	defer l.Close()

	for i := 0; i < 3; i++ {
		if !l.Allow("ip-a") {
			t.Fatalf("第 %d 次应放行", i+1)
		}
	}
	if l.Allow("ip-a") {
		t.Fatalf("超限第 4 次应被拒绝")
	}
}

func TestBanExpiry(t *testing.T) {
	now := time.Unix(0, 0)
	clock := func() time.Time { return now }
	l := newWithClock(Config{
		Enabled:     true,
		Window:      time.Minute,
		MaxAttempts: 1,
		BanDuration: time.Minute,
	}, clock)
	defer l.Close()

	if !l.Allow("ip-b") {
		t.Fatalf("首次应放行")
	}
	if l.Allow("ip-b") {
		t.Fatalf("第二次应触发封禁")
	}
	now = now.Add(2 * time.Minute) // 封禁过期
	if !l.Allow("ip-b") {
		t.Fatalf("封禁过期后应再次放行")
	}
}

func TestWindowSlidingForgets(t *testing.T) {
	now := time.Unix(0, 0)
	clock := func() time.Time { return now }
	l := newWithClock(Config{
		Enabled:     true,
		Window:      10 * time.Second,
		MaxAttempts: 2,
		BanDuration: time.Minute,
	}, clock)
	defer l.Close()

	for i := 0; i < 2; i++ {
		if !l.Allow("ip-c") {
			t.Fatalf("窗口内第 %d 次应放行", i+1)
		}
	}
	now = now.Add(11 * time.Second) // 窗口滑过
	if !l.Allow("ip-c") {
		t.Fatalf("旧记录已过期，应再次放行")
	}
}

func TestPerIPIsolation(t *testing.T) {
	now := time.Unix(0, 0)
	l := newWithClock(Config{
		Enabled: true, Window: time.Minute, MaxAttempts: 1, BanDuration: time.Minute,
	}, func() time.Time { return now })
	defer l.Close()

	if !l.Allow("ip-x") || l.Allow("ip-x") {
		t.Fatalf("ip-x 应被封禁")
	}
	if !l.Allow("ip-y") {
		t.Fatalf("ip-y 不应受 ip-x 影响")
	}
}
