package session

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// TunnelType 区分隧道是 HTTP（按 Host 路由）还是 TCP（按端口路由）。
type TunnelType int

const (
	TunnelHTTP TunnelType = iota
	TunnelTCP
	TunnelEgress
)

func (t TunnelType) String() string {
	switch t {
	case TunnelHTTP:
		return "http"
	case TunnelTCP:
		return "tcp"
	case TunnelEgress:
		return "egress"
	default:
		return "unknown"
	}
}

// Token 描述一个鉴权令牌的策略。
//
// ValueHash 是落盘形式（argon2id），运行时不持有明文。
// FixedSubdomain / FixedPort 为可选的预绑定资源；为零值时走动态分配。
type Token struct {
	ValueHash      string
	Enabled        bool
	Duration       time.Duration
	FixedSubdomain string
	FixedPort      int
	Note           string
	CreatedAt      time.Time
}

// TunnelBinding 表示「一次 tcpip-forward 请求成功后绑定到具体资源」的隧道。
// 一个 ConnSession 可以挂多个 binding（R-24）。
type TunnelBinding struct {
	ID        string
	ConnID    string
	Type      TunnelType
	Subdomain string
	Port      int
	BytesIn   atomic.Int64
	BytesOut  atomic.Int64
	closer    func() error
}

// SetCloser 注册 binding 自身的关闭逻辑（如 net.Listener.Close）。允许为 nil。
func (b *TunnelBinding) SetCloser(fn func() error) { b.closer = fn }

// Close 调用自身关闭逻辑；多次调用安全（由 ConnSession 串行触发）。
func (b *TunnelBinding) Close() error {
	if b.closer == nil {
		return nil
	}
	fn := b.closer
	b.closer = nil
	return fn()
}

// ConnSession 表示一条 SSH 连接（一次 token 鉴权）下挂载的所有隧道。
// 到期定时器、token 独占都作用于这一层。
type ConnSession struct {
	ID         string
	Token      string
	RemoteAddr string
	StartedAt  time.Time
	ExpiresAt  time.Time

	connCloser atomic.Pointer[func() error]

	mu       sync.Mutex
	bindings []*TunnelBinding
	timer    *time.Timer
	closed   atomic.Bool
}

// SetConnCloser 注入「关闭底层 SSH 连接」的回调。允许为 nil（仅测试场景）。
// 并发安全：通过 atomic.Pointer 替换。
func (c *ConnSession) SetConnCloser(fn func() error) {
	if fn == nil {
		c.connCloser.Store(nil)
		return
	}
	c.connCloser.Store(&fn)
}

// loadConnCloser 原子读出当前回调。
func (c *ConnSession) loadConnCloser() func() error {
	p := c.connCloser.Load()
	if p == nil {
		return nil
	}
	return *p
}

// Bindings 返回 binding 的浅拷贝；方便外部读取避免长时间持锁。
func (c *ConnSession) Bindings() []*TunnelBinding {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*TunnelBinding, len(c.bindings))
	copy(out, c.bindings)
	return out
}

// AddBinding 把已构造的 binding 挂到连接上。Registry 会同步更新索引。
func (c *ConnSession) AddBinding(b *TunnelBinding) {
	c.mu.Lock()
	c.bindings = append(c.bindings, b)
	c.mu.Unlock()
}

// removeBinding 从连接上摘除指定 binding；返回是否真正存在过。
func (c *ConnSession) removeBinding(id string) (*TunnelBinding, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, b := range c.bindings {
		if b.ID == id {
			c.bindings = append(c.bindings[:i], c.bindings[i+1:]...)
			return b, true
		}
	}
	return nil, false
}

// scheduleExpiry 启动到期定时器；duration <= 0 时表示永不过期。
func (c *ConnSession) scheduleExpiry(duration time.Duration, onExpire func()) {
	if duration <= 0 {
		c.ExpiresAt = time.Time{}
		return
	}
	c.ExpiresAt = c.StartedAt.Add(duration)
	c.timer = time.AfterFunc(duration, onExpire)
}

// Reschedule 调整剩余时长：delta>0 续期、<0 缩短、=0 取消到期（永不过期）。
// 返回新的 ExpiresAt。已经被关闭的连接调用是 no-op。
func (c *ConnSession) Reschedule(remaining time.Duration, onExpire func()) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed.Load() {
		return c.ExpiresAt
	}
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	if remaining <= 0 {
		c.ExpiresAt = time.Time{}
		return c.ExpiresAt
	}
	c.ExpiresAt = time.Now().Add(remaining)
	c.timer = time.AfterFunc(remaining, onExpire)
	return c.ExpiresAt
}

// stopTimer 停止到期定时器；多次调用安全。
func (c *ConnSession) stopTimer() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

// IsClosed 报告该连接是否已经进入关闭流程。
func (c *ConnSession) IsClosed() bool { return c.closed.Load() }

// errors
var (
	ErrTokenInUse      = errors.New("session: token 已有在线连接")
	ErrSubdomainInUse  = errors.New("session: 子域已被占用")
	ErrPortInUse       = errors.New("session: 端口已被占用")
	ErrSessionNotFound = errors.New("session: 连接不存在")
	ErrBindingNotFound = errors.New("session: 隧道不存在")
)
