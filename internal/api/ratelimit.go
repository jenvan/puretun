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
	mu        sync.Mutex
	window    time.Duration
	max       int
	ban       time.Duration
	hits      map[string][]time.Time
	banned    map[string]time.Time
	now       func() time.Time
	lastPrune time.Time
}

func newLimiter(window time.Duration, max int, ban time.Duration) *limiter {
	if max <= 0 {
		return &limiter{max: 0, now: time.Now}
	}
	return &limiter{window: window, max: max, ban: ban, hits: map[string][]time.Time{}, banned: map[string]time.Time{}, now: time.Now}
}

// allow 报告当前是否放行，并在放行时立即占用一次尝试额度。
// 先计数再验证，避免并发请求在失败记录写入前全部通过限流。
func (l *limiter) allow(key string) (bool, time.Duration) {
	if l.max == 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.pruneLocked(now)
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
	if len(list) >= l.max {
		l.banned[key] = now.Add(l.ban)
		return false, l.ban
	}
	list = append(list, now)
	l.hits[key] = list
	return true, 0
}

// pruneLocked 定期清理长期无活动的键，防止随机用户名/过期封禁无限占用内存。
func (l *limiter) pruneLocked(now time.Time) {
	if !l.lastPrune.IsZero() && now.Sub(l.lastPrune) < l.window {
		return
	}
	for key, until := range l.banned {
		if !now.Before(until) {
			delete(l.banned, key)
		}
	}
	for key, list := range l.hits {
		kept := list[:0]
		for _, t := range list {
			if now.Sub(t) < l.window {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(l.hits, key)
		} else {
			l.hits[key] = kept
		}
	}
	l.lastPrune = now
}

// reset 在一次成功后清空该键的尝试记录。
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
		out = append(out, webBan{ip: ipFromLimitKey(key), expiresAt: until})
	}
	return out
}

// unban 清除某来源 IP 在全部 Web 业务键上的封禁与计数。
func (l *limiter) unban(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key := range l.banned {
		if ipFromLimitKey(key) == ip {
			delete(l.banned, key)
		}
	}
	for key := range l.hits {
		if ipFromLimitKey(key) == ip {
			delete(l.hits, key)
		}
	}
}

// ipFromLimitKey 解析本文件生成的频控键，兼容 IPv6 地址中的冒号。
func ipFromLimitKey(key string) string {
	for _, prefix := range []string{"login:", "totp:", "reauth:", "setup:", "login-ip:"} {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		rest := strings.TrimPrefix(key, prefix)
		if prefix == "login:" || prefix == "totp:" || prefix == "reauth:" {
			if i := strings.LastIndex(rest, ":"); i >= 0 {
				return rest[:i]
			}
		}
		return rest
	}
	return key
}
