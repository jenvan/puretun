package api

import (
	"strings"
	"sync"
	"time"
)

type webBan struct {
	ip        string
	expiresAt time.Time
}

// limiter 是按业务键的滑动窗口频控；登录、TOTP 与初始化分别计数。
type limiter struct {
	mu     sync.Mutex
	window time.Duration
	max    int
	ban    time.Duration
	hits   map[string][]time.Time
	banned map[string]time.Time
	now    func() time.Time
}

func newLimiter(window time.Duration, max int, ban time.Duration) *limiter {
	if max <= 0 {
		return &limiter{max: 0, now: time.Now}
	}
	return &limiter{window: window, max: max, ban: ban, hits: map[string][]time.Time{}, banned: map[string]time.Time{}, now: time.Now}
}

// allow 报告当前是否放行；放行前先清理过期窗口与封禁。
func (l *limiter) allow(key string) (bool, time.Duration) {
	if l.max == 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if until, ok := l.banned[key]; ok {
		if now.Before(until) {
			return false, until.Sub(now)
		}
		delete(l.banned, key)
	}
	list := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if now.Sub(t) < l.window {
			list = append(list, t)
		}
	}
	l.hits[key] = list
	if len(list) >= l.max {
		l.banned[key] = now.Add(l.ban)
		return false, l.ban
	}
	return true, 0
}

// fail 记录一次失败尝试。
func (l *limiter) fail(key string) {
	if l.max == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hits[key] = append(l.hits[key], l.now())
}

// reset 在一次成功后清空该键的失败记录。
func (l *limiter) reset(key string) {
	if l.max == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
	delete(l.banned, key)
}

// bans 返回 Web 侧当前封禁，按来源 IP 归并。
func (l *limiter) bans() []webBan {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	out := make([]webBan, 0, len(l.banned))
	for key, until := range l.banned {
		if !now.Before(until) {
			continue
		}
		ip := key
		if parts := strings.SplitN(key, ":", 3); len(parts) >= 2 {
			ip = parts[1]
		}
		out = append(out, webBan{ip: ip, expiresAt: until})
	}
	return out
}

// unban 清除某来源 IP 在全部 Web 业务键上的封禁与计数。
func (l *limiter) unban(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key := range l.banned {
		if parts := strings.SplitN(key, ":", 3); len(parts) >= 2 && parts[1] == ip {
			delete(l.banned, key)
		}
	}
	for key := range l.hits {
		if parts := strings.SplitN(key, ":", 3); len(parts) >= 2 && parts[1] == ip {
			delete(l.hits, key)
		}
	}
}
