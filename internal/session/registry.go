package session

import (
	"sync"
	"time"
)

// Registry 管理所有在线 ConnSession 与 TunnelBinding 的索引。
//
// 索引一致性由 mu（写锁）守护：注册 / 摘除走原子操作；查询走读锁。
// 关闭路径全部经过 Remove（摘除连接）或 RemoveBinding（摘除单个隧道），
// 真正销毁底层资源由 ConnSession.Close / TunnelBinding.Close 完成，且 Close 幂等。
type Registry struct {
	mu          sync.RWMutex
	conns       map[string]*ConnSession
	byToken     map[string]*ConnSession
	bySubdomain map[string]*TunnelBinding
	byPort      map[int]*TunnelBinding
}

// NewRegistry 构造空注册表。
func NewRegistry() *Registry {
	return &Registry{
		conns:       make(map[string]*ConnSession),
		byToken:     make(map[string]*ConnSession),
		bySubdomain: make(map[string]*TunnelBinding),
		byPort:      make(map[int]*TunnelBinding),
	}
}

// Register 把 conn 注册到索引；token 若已被占用返回 ErrTokenInUse。
// 调用后 conn.SetConnCloser 应当已经注入。
func (r *Registry) Register(conn *ConnSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byToken[conn.Token]; ok {
		return ErrTokenInUse
	}
	r.conns[conn.ID] = conn
	r.byToken[conn.Token] = conn
	return nil
}

// AddBinding 在已存在的 conn 上挂一条隧道。
// 资源冲突（子域 / 端口）时返回错误且不修改任何索引。
func (r *Registry) AddBinding(connID string, b *TunnelBinding) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	conn, ok := r.conns[connID]
	if !ok {
		return ErrSessionNotFound
	}
	switch b.Type {
	case TunnelHTTP:
		if _, exists := r.bySubdomain[b.Subdomain]; exists {
			return ErrSubdomainInUse
		}
		r.bySubdomain[b.Subdomain] = b
	case TunnelTCP:
		if _, exists := r.byPort[b.Port]; exists {
			return ErrPortInUse
		}
		r.byPort[b.Port] = b
	}
	b.ConnID = connID
	conn.AddBinding(b)
	return nil
}

// RemoveBinding 从单个连接上摘除并关闭一条隧道。
func (r *Registry) RemoveBinding(connID, bindingID string) error {
	r.mu.Lock()
	conn, ok := r.conns[connID]
	if !ok {
		r.mu.Unlock()
		return ErrSessionNotFound
	}
	b, ok := conn.removeBinding(bindingID)
	if !ok {
		r.mu.Unlock()
		return ErrBindingNotFound
	}
	r.detachBinding(b)
	r.mu.Unlock()
	_ = b.Close()
	return nil
}

// detachBinding 在持有写锁的前提下摘除 binding 索引。
func (r *Registry) detachBinding(b *TunnelBinding) {
	switch b.Type {
	case TunnelHTTP:
		delete(r.bySubdomain, b.Subdomain)
	case TunnelTCP:
		delete(r.byPort, b.Port)
	}
}

// Remove 关闭并移除整条连接，幂等。返回是否真正执行了销毁。
func (r *Registry) Remove(connID string) bool {
	r.mu.Lock()
	conn, ok := r.conns[connID]
	if !ok {
		r.mu.Unlock()
		return false
	}
	if !conn.closed.CompareAndSwap(false, true) {
		r.mu.Unlock()
		return false
	}
	delete(r.conns, conn.ID)
	delete(r.byToken, conn.Token)
	bindings := conn.Bindings()
	for _, b := range bindings {
		r.detachBinding(b)
	}
	r.mu.Unlock()

	conn.stopTimer()
	for _, b := range bindings {
		_ = b.Close()
	}
	if closer := conn.loadConnCloser(); closer != nil {
		_ = closer()
	}
	return true
}

// LookupByToken 根据 token 查找在线连接。
func (r *Registry) LookupByToken(token string) (*ConnSession, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.byToken[token]
	return c, ok
}

// LookupBySubdomain 用于 HTTP 反代路由。
func (r *Registry) LookupBySubdomain(subdomain string) (*TunnelBinding, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.bySubdomain[subdomain]
	return b, ok
}

// LookupByPort 用于 TCP 监听器查找其归属。
func (r *Registry) LookupByPort(port int) (*TunnelBinding, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.byPort[port]
	return b, ok
}

// SubdomainInUse 给 subdomain 生成器使用，避免重复分配。
func (r *Registry) SubdomainInUse(subdomain string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.bySubdomain[subdomain]
	return ok
}

// PortInUse 给 TCP 端口池使用。
func (r *Registry) PortInUse(port int) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.byPort[port]
	return ok
}

// Count 返回当前在线连接数。
func (r *Registry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.conns)
}

// Snapshot 返回所有 ConnSession 的浅拷贝列表（用于 admin list）。
func (r *Registry) Snapshot() []*ConnSession {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*ConnSession, 0, len(r.conns))
	for _, c := range r.conns {
		out = append(out, c)
	}
	return out
}

// Kick 通过 connID 立即关闭对应连接，等价于 Remove。返回是否找到并关闭。
func (r *Registry) Kick(connID string) bool {
	return r.Remove(connID)
}

// Extend 把指定连接的剩余时长延长 delta（>0）。返回新的 ExpiresAt 与是否找到。
func (r *Registry) Extend(connID string, delta time.Duration) (time.Time, bool) {
	return r.adjustDuration(connID, delta, true)
}

// Reduce 把指定连接的剩余时长缩短 delta（>0），缩短后的剩余时长不会小于 0。
func (r *Registry) Reduce(connID string, delta time.Duration) (time.Time, bool) {
	return r.adjustDuration(connID, -delta, true)
}

// SetDuration 直接设置剩余时长；duration<=0 表示永不过期。
func (r *Registry) SetDuration(connID string, duration time.Duration) (time.Time, bool) {
	r.mu.RLock()
	conn, ok := r.conns[connID]
	r.mu.RUnlock()
	if !ok {
		return time.Time{}, false
	}
	return conn.Reschedule(duration, func() { r.Remove(connID) }), true
}

func (r *Registry) adjustDuration(connID string, delta time.Duration, _ bool) (time.Time, bool) {
	r.mu.RLock()
	conn, ok := r.conns[connID]
	r.mu.RUnlock()
	if !ok {
		return time.Time{}, false
	}
	if conn.ExpiresAt.IsZero() {
		// 永不过期 + extend → 仍永不过期；+ reduce → 不变（语义不明确，保持原状）
		return conn.ExpiresAt, true
	}
	remaining := time.Until(conn.ExpiresAt) + delta
	if remaining <= 0 {
		// 缩短到非正：立即关闭连接
		r.Remove(connID)
		return time.Now(), true
	}
	return conn.Reschedule(remaining, func() { r.Remove(connID) }), true
}

// NewConnSession 构造一个未注册的 ConnSession；调用方负责后续 Register。
func NewConnSession(id, token, remoteAddr string, duration time.Duration, onExpire func()) *ConnSession {
	c := &ConnSession{
		ID:         id,
		Token:      token,
		RemoteAddr: remoteAddr,
		StartedAt:  time.Now(),
	}
	c.scheduleExpiry(duration, onExpire)
	return c
}
