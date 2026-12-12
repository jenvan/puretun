package api

import (
	"sync"
	"time"
)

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
