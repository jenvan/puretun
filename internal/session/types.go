package session

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// TunnelType 区分隧道承载的资源形态。
type TunnelType int

const (
	TunnelHTTP TunnelType = iota
	TunnelTCP
	TunnelWebOnly // 仅 Web 入口：不创建公网监听，使用内部逻辑端口
	TunnelSSH     // 仅 SSH 本地转发：不创建公网监听，使用内部逻辑端口
	TunnelEgress
)

func (t TunnelType) String() string {
	switch t {
	case TunnelHTTP:
		return "http"
	case TunnelTCP:
		return "tcp"
	case TunnelWebOnly:
		return "web"
	case TunnelSSH:
		return "ssh"
	case TunnelEgress:
		return "egress"
	default:
		return "unknown"
	}
}

// TunnelBinding 表示一次 tcpip-forward 成功后绑定到的资源。
// MappingID 为空表示未保存的临时隧道；一个连接可以挂多个绑定，一个映射同时最多一个绑定。
type TunnelBinding struct {
	ID          string
	ConnID      string
	MappingID   string
	Type        TunnelType
	Protocol    string // http / tcp / ssh / vnc / rdp / egress
	Subdomain   string
	Port        int    // 公网 TCP 监听端口
	LogicalPort int    // Web-only 内部逻辑端口
	BindAddr    string // 客户端原始 BindAddr，用于 forwarded-tcpip 匹配
	ReplyPort   int    // 分配回复端口（也是 forwarded-tcpip.ConnectedPort）

	BytesIn  atomic.Int64
	BytesOut atomic.Int64

	enabled atomic.Bool
	closed  atomic.Bool

	mu       sync.Mutex
	sessions map[io.Closer]bool // true 表示该业务连接由匿名访问建立
	closer   func() error

	// renameSubdomain 由 HTTP 绑定注入，用于在线切换子域路由。
	renameSubdomain func(old, new string)
	dial            func(context.Context) (net.Conn, error)
}

// SetDial 注入打开反向通道的拨号逻辑，供 Web SSH/VNC 等远程会话使用。
func (b *TunnelBinding) SetDial(fn func(context.Context) (net.Conn, error)) { b.dial = fn }

// Dial 打开一条到映射目标的反向通道；未注入拨号逻辑时返回错误。
func (b *TunnelBinding) Dial(ctx context.Context) (net.Conn, error) {
	if !b.Enabled() {
		return nil, ErrMappingDisabled
	}
	if b.dial == nil {
		return nil, ErrMappingDisabled
	}
	return b.dial(ctx)
}

// SetSubdomainRenamer 注入子域在线切换回调（更新网关路由）。
func (b *TunnelBinding) SetSubdomainRenamer(fn func(old, new string)) { b.renameSubdomain = fn }

// NewBinding 构造一个默认启用、尚未关闭的绑定。
func NewBinding(id string) *TunnelBinding {
	b := &TunnelBinding{ID: id, sessions: make(map[io.Closer]bool)}
	b.enabled.Store(true)
	return b
}

// SetCloser 注册绑定自身的关闭逻辑（如关闭 listener、摘除路由）。允许为 nil。
func (b *TunnelBinding) SetCloser(fn func() error) { b.closer = fn }

// Enabled 报告映射是否放行新业务访问。
func (b *TunnelBinding) Enabled() bool { return b.enabled.Load() }

// SetEnabled 切换放行状态；停用时立即关闭已跟踪的业务连接。
func (b *TunnelBinding) SetEnabled(enabled bool) {
	b.enabled.Store(enabled)
	if !enabled {
		b.closeSessions(false)
	}
}

// Track 登记一条由所有者授权建立的业务连接；返回注销函数。
func (b *TunnelBinding) Track(c io.Closer) func() { return b.track(c, false) }

// TrackAnonymous 登记一条匿名访问建立的业务连接；映射转为私有时会被关闭。
func (b *TunnelBinding) TrackAnonymous(c io.Closer) func() { return b.track(c, true) }

func (b *TunnelBinding) track(c io.Closer, anonymous bool) func() {
	b.mu.Lock()
	b.sessions[c] = anonymous
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		delete(b.sessions, c)
		b.mu.Unlock()
	}
}

// CloseAnonymous 关闭所有匿名业务连接（映射从公开切回私有时调用）。
func (b *TunnelBinding) CloseAnonymous() { b.closeSessions(true) }

func (b *TunnelBinding) closeSessions(onlyAnonymous bool) {
	b.mu.Lock()
	conns := make([]io.Closer, 0, len(b.sessions))
	for c, anonymous := range b.sessions {
		if onlyAnonymous && !anonymous {
			continue
		}
		conns = append(conns, c)
	}
	b.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

// Close 幂等关闭绑定：先关业务连接，再执行自身清理。
func (b *TunnelBinding) Close() error {
	if !b.closed.CompareAndSwap(false, true) {
		return nil
	}
	b.closeSessions(false)
	if b.closer == nil {
		return nil
	}
	fn := b.closer
	b.closer = nil
	return fn()
}

// ConnSession 表示一条 SSH 连接；同一用户可同时持有多条连接。
type ConnSession struct {
	ID         string
	Username   string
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
func (c *ConnSession) SetConnCloser(fn func() error) {
	if fn == nil {
		c.connCloser.Store(nil)
		return
	}
	c.connCloser.Store(&fn)
}

func (c *ConnSession) loadConnCloser() func() error {
	p := c.connCloser.Load()
	if p == nil {
		return nil
	}
	return *p
}

// Bindings 返回 binding 的浅拷贝。
func (c *ConnSession) Bindings() []*TunnelBinding {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*TunnelBinding, len(c.bindings))
	copy(out, c.bindings)
	return out
}

// AddBinding 把已构造的 binding 挂到连接上。
func (c *ConnSession) AddBinding(b *TunnelBinding) {
	c.mu.Lock()
	c.bindings = append(c.bindings, b)
	c.mu.Unlock()
}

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

func (c *ConnSession) scheduleExpiry(duration time.Duration, onExpire func()) {
	if duration <= 0 {
		c.ExpiresAt = time.Time{}
		return
	}
	c.ExpiresAt = c.StartedAt.Add(duration)
	c.timer = time.AfterFunc(duration, onExpire)
}

// Reschedule 调整剩余时长；已经被关闭的连接调用是 no-op。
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

func (c *ConnSession) stopTimer() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

// IsClosed 报告该连接是否已经进入关闭流程。
func (c *ConnSession) IsClosed() bool { return c.closed.Load() }

// BindingView 是绑定的只读快照，供业务层在线保存临时映射等使用。
type BindingView struct {
	ID          string `json:"id"`
	ConnID      string `json:"conn_id"`
	Username    string `json:"username"`
	MappingID   string `json:"mapping_id,omitempty"`
	Type        string `json:"type"`
	Protocol    string `json:"protocol"`
	Subdomain   string `json:"subdomain,omitempty"`
	Port        int    `json:"port,omitempty"`
	LogicalPort int    `json:"logical_port,omitempty"`
	BytesIn     int64  `json:"bytes_in"`
	BytesOut    int64  `json:"bytes_out"`
	Enabled     bool   `json:"enabled"`
}

var (
	ErrConnQuota       = errors.New("session: 用户连接数已达配额")
	ErrMappingInUse    = errors.New("session: 映射已有在线绑定")
	ErrSubdomainInUse  = errors.New("session: 子域已被占用")
	ErrPortInUse       = errors.New("session: 端口已被占用")
	ErrSessionNotFound = errors.New("session: 连接不存在")
	ErrBindingNotFound = errors.New("session: 隧道不存在")
	ErrMappingDisabled = errors.New("session: 映射已停用")
)

// TrafficBinding 是流量汇总所需的绑定快照。
type TrafficBinding struct {
	BindingID string
	Username  string
	MappingID string
	BytesIn   int64
	BytesOut  int64
}
