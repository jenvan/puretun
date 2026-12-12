// Package ratelimit 实现按来源 IP 的滑动窗口频控 + 封禁表。
//
// 设计：
//   - 滑动窗口：以 ring 切片记录近期尝试时间戳；查询时丢弃过期项。
//   - 封禁表：超限后写入 bans[ip] = expireAt；后续在窗口内被直接拒绝。
//   - GC：单独 goroutine 定期清理已无活动的 IP 与已过期的封禁；进程退出时通过 Close 释放。
package ratelimit

import (
	"sync"
	"time"
)

// Config 描述频控配置；默认启用，可在 sshd 接入时按 YAML 覆盖。
type Config struct {
	Enabled     bool
	Window      time.Duration
	MaxAttempts int
	BanDuration time.Duration
}

// Limiter 为线程安全的频控器；零值不可用，必须经 New 构造。
type Limiter struct {
	cfg     Config
	mu      sync.Mutex
	windows map[string][]time.Time
	bans    map[string]time.Time
	now     func() time.Time
	stop    chan struct{}
	once    sync.Once
}

// New 构造一个 Limiter，并启动后台 GC。
func New(cfg Config) *Limiter {
	return newWithClock(cfg, time.Now)
}

func newWithClock(cfg Config, now func() time.Time) *Limiter {
	l := &Limiter{
		cfg:     cfg,
		windows: make(map[string][]time.Time),
		bans:    make(map[string]time.Time),
		now:     now,
		stop:    make(chan struct{}),
	}
	if cfg.Enabled {
		go l.gcLoop()
	}
	return l
}

// Allow 记录一次来自 ip 的尝试。返回 true 表示放行，false 表示已被封禁或超限。
func (l *Limiter) Allow(ip string) bool {
	if !l.cfg.Enabled {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if expireAt, banned := l.bans[ip]; banned {
		if now.Before(expireAt) {
			return false
		}
		delete(l.bans, ip)
	}

	cutoff := now.Add(-l.cfg.Window)
	w := l.windows[ip]
	w = trim(w, cutoff)
	w = append(w, now)
	l.windows[ip] = w

	if len(w) > l.cfg.MaxAttempts {
		l.bans[ip] = now.Add(l.cfg.BanDuration)
		return false
	}
	return true
}

// Close 停止后台 GC；多次调用安全。
func (l *Limiter) Close() {
	l.once.Do(func() { close(l.stop) })
}

func (l *Limiter) gcLoop() {
	interval := l.cfg.Window
	if l.cfg.BanDuration > interval {
		interval = l.cfg.BanDuration
	}
	if interval <= 0 {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
			l.gcOnce()
		}
	}
}

func (l *Limiter) gcOnce() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.cfg.Window)
	for ip, w := range l.windows {
		w = trim(w, cutoff)
		if len(w) == 0 {
			delete(l.windows, ip)
			continue
		}
		l.windows[ip] = w
	}
	for ip, expireAt := range l.bans {
		if !now.Before(expireAt) {
			delete(l.bans, ip)
		}
	}
}

func trim(w []time.Time, cutoff time.Time) []time.Time {
	idx := 0
	for idx < len(w) && !w[idx].After(cutoff) {
		idx++
	}
	return w[idx:]
}

// Ban 是当前封禁项的快照。
type Ban struct {
	IP        string    `json:"ip"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Bans 返回尚未过期的封禁列表，供管理员查看。
func (l *Limiter) Bans() []Ban {
	if !l.cfg.Enabled {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	out := make([]Ban, 0, len(l.bans))
	for ip, until := range l.bans {
		if now.Before(until) {
			out = append(out, Ban{IP: ip, ExpiresAt: until})
		}
	}
	return out
}

// Unban 解除指定来源的封禁并清空其窗口；返回是否确实存在封禁。
func (l *Limiter) Unban(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, existed := l.bans[ip]
	delete(l.bans, ip)
	delete(l.windows, ip)
	return existed
}
