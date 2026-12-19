package session

import (
	"context"
	"fmt"
	"math/rand"
	"net"
	"sort"
	"sync"
	"time"

	"github.com/jenvan/puretun/internal/model"
)

// Registry 管理在线连接、绑定与映射索引。索引一致性由 mu 守护，
// 关闭路径统一经过 Remove / RemoveBinding / TerminateMapping，且均幂等。
type Registry struct {
	mu          sync.RWMutex
	conns       map[string]*ConnSession
	byUser      map[string]map[string]*ConnSession
	bySubdomain map[string]*TunnelBinding
	byPort      map[int]*TunnelBinding
	byLogical   map[int]*TunnelBinding
	byMapping   map[string]*TunnelBinding
	byBinding   map[string]*TunnelBinding
	logicalMin  int
	logicalMax  int
	closeHook   func(conn *ConnSession, reason string, bindings int, bytesIn, bytesOut int64)
}

// SetCloseHook 注入连接关闭后的历史记录钩子；应在接受连接前调用。
func (r *Registry) SetCloseHook(h func(conn *ConnSession, reason string, bindings int, bytesIn, bytesOut int64)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeHook = h
}

// NewRegistry 构造空注册表；逻辑端口区间默认 [60000, 60999]，可由配置覆盖。
func NewRegistry() *Registry {
	return &Registry{
		conns:       make(map[string]*ConnSession),
		byUser:      make(map[string]map[string]*ConnSession),
		bySubdomain: make(map[string]*TunnelBinding),
		byPort:      make(map[int]*TunnelBinding),
		byLogical:   make(map[int]*TunnelBinding),
		byMapping:   make(map[string]*TunnelBinding),
		byBinding:   make(map[string]*TunnelBinding),
		logicalMin:  60000,
		logicalMax:  60999,
	}
}

// SetLogicalRange 设置 Web-only 逻辑端口区间；应在接受连接前调用。
func (r *Registry) SetLogicalRange(min, max int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logicalMin, r.logicalMax = min, max
}

// Register 原子登记连接；maxConnections>0 时按用户并发连接配额校验。
func (r *Registry) Register(conn *ConnSession, maxConnections int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	owned := r.byUser[conn.Username]
	if maxConnections > 0 && len(owned) >= maxConnections {
		return ErrConnQuota
	}
	if owned == nil {
		owned = make(map[string]*ConnSession)
		r.byUser[conn.Username] = owned
	}
	owned[conn.ID] = conn
	r.conns[conn.ID] = conn
	return nil
}

// AddBinding 在已存在的连接上挂一条绑定；资源或映射冲突时不修改任何索引。
func (r *Registry) AddBinding(connID string, b *TunnelBinding) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	conn, ok := r.conns[connID]
	if !ok {
		return ErrSessionNotFound
	}
	if err := r.checkBindingLocked(b); err != nil {
		return err
	}
	if (b.Type == TunnelWebOnly || b.Type == TunnelSSH) && b.LogicalPort == 0 {
		port, err := r.pickLogicalLocked()
		if err != nil {
			return err
		}
		b.LogicalPort = port
	}
	r.indexBindingLocked(b)
	b.ConnID = connID
	conn.AddBinding(b)
	return nil
}

func (r *Registry) checkBindingLocked(b *TunnelBinding) error {
	if b.MappingID != "" {
		if _, exists := r.byMapping[b.MappingID]; exists {
			return ErrMappingInUse
		}
	}
	switch b.Type {
	case TunnelHTTP:
		if _, exists := r.bySubdomain[b.Subdomain]; exists {
			return ErrSubdomainInUse
		}
	case TunnelTCP:
		if _, exists := r.byPort[b.Port]; exists {
			return ErrPortInUse
		}
	case TunnelWebOnly, TunnelSSH:
		if b.LogicalPort != 0 {
			if _, exists := r.byLogical[b.LogicalPort]; exists {
				return ErrPortInUse
			}
		}
	}
	return nil
}

func (r *Registry) indexBindingLocked(b *TunnelBinding) {
	switch b.Type {
	case TunnelHTTP:
		r.bySubdomain[b.Subdomain] = b
	case TunnelTCP:
		r.byPort[b.Port] = b
	case TunnelWebOnly, TunnelSSH:
		if b.LogicalPort != 0 {
			r.byLogical[b.LogicalPort] = b
		}
	}
	if b.MappingID != "" {
		r.byMapping[b.MappingID] = b
	}
	r.byBinding[b.ID] = b
}

func (r *Registry) detachBindingLocked(b *TunnelBinding) {
	switch b.Type {
	case TunnelHTTP:
		if r.bySubdomain[b.Subdomain] == b {
			delete(r.bySubdomain, b.Subdomain)
		}
	case TunnelTCP:
		if r.byPort[b.Port] == b {
			delete(r.byPort, b.Port)
		}
	case TunnelWebOnly, TunnelSSH:
		if r.byLogical[b.LogicalPort] == b {
			delete(r.byLogical, b.LogicalPort)
		}
	}
	if b.MappingID != "" && r.byMapping[b.MappingID] == b {
		delete(r.byMapping, b.MappingID)
	}
	if r.byBinding[b.ID] == b {
		delete(r.byBinding, b.ID)
	}
}

func (r *Registry) pickLogicalLocked() (int, error) {
	span := r.logicalMax - r.logicalMin + 1
	if span <= 0 {
		return 0, ErrPortInUse
	}
	start := rand.Intn(span)
	for i := 0; i < span; i++ {
		port := r.logicalMin + (start+i)%span
		if _, used := r.byLogical[port]; used {
			continue
		}
		return port, nil
	}
	return 0, ErrPortInUse
}

// RemoveBinding 摘除并关闭指定绑定。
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
	r.detachBindingLocked(b)
	r.mu.Unlock()
	_ = b.Close()
	return nil
}

// Remove 关闭并移除整条连接，原因记为断线。
func (r *Registry) Remove(connID string) bool { return r.RemoveWithReason(connID, "disconnect") }

// RemoveWithReason 关闭并移除整条连接；返回是否真正执行了销毁。
func (r *Registry) RemoveWithReason(connID, reason string) bool {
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
	if owned := r.byUser[conn.Username]; owned != nil {
		delete(owned, conn.ID)
		if len(owned) == 0 {
			delete(r.byUser, conn.Username)
		}
	}
	bindings := conn.Bindings()
	for _, b := range bindings {
		r.detachBindingLocked(b)
	}
	hook := r.closeHook
	r.mu.Unlock()

	conn.stopTimer()
	var bytesIn, bytesOut int64
	for _, b := range bindings {
		bytesIn += b.BytesIn.Load()
		bytesOut += b.BytesOut.Load()
		_ = b.Close()
	}
	if closer := conn.loadConnCloser(); closer != nil {
		_ = closer()
	}
	if hook != nil {
		hook(conn, reason, len(bindings), bytesIn, bytesOut)
	}
	return true
}

// CloseUserConnections 是 service.Runtime 接口的一部分。
func (r *Registry) CloseUserConnections(username string) int { return r.CloseUser(username) }

// MappingOnline 报告映射当前是否有在线绑定。
func (r *Registry) MappingOnline(mappingID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.byMapping[mappingID]
	return ok
}

// CloseUser 关闭某个用户的全部在线连接，返回关闭数量。
func (r *Registry) CloseUser(username string) int {
	r.mu.RLock()
	ids := make([]string, 0, len(r.byUser[username]))
	for id := range r.byUser[username] {
		ids = append(ids, id)
	}
	r.mu.RUnlock()
	n := 0
	for _, id := range ids {
		if r.RemoveWithReason(id, "user_disabled") {
			n++
		}
	}
	return n
}

// SetMappingAnonymous 在映射切回私有时关闭其匿名业务连接。
func (r *Registry) SetMappingAnonymous(mappingID string, anonymous bool) bool {
	r.mu.RLock()
	b, ok := r.byMapping[mappingID]
	r.mu.RUnlock()
	if !ok {
		return false
	}
	if !anonymous {
		b.CloseAnonymous()
	}
	return true
}

// BindingsSnapshot 返回全部在线绑定的流量快照，供周期汇总使用。
func (r *Registry) BindingsSnapshot() []TrafficBinding {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]TrafficBinding, 0, len(r.byBinding))
	for _, b := range r.byBinding {
		username := ""
		if conn, ok := r.conns[b.ConnID]; ok {
			username = conn.Username
		}
		out = append(out, TrafficBinding{
			BindingID: b.ID, Username: username, MappingID: b.MappingID,
			BytesIn: b.BytesIn.Load(), BytesOut: b.BytesOut.Load(),
		})
	}
	return out
}

// OpenMappingChannel 为远程会话打开映射绑定的反向通道。
func (r *Registry) OpenMappingChannel(mappingID string) (net.Conn, error) {
	r.mu.RLock()
	b, ok := r.byMapping[mappingID]
	r.mu.RUnlock()
	if !ok {
		return nil, ErrMappingDisabled
	}
	return b.Dial(context.Background())
}

// MappingBinding 返回映射当前在线绑定快照。
func (r *Registry) MappingBinding(mappingID string) (BindingView, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.byMapping[mappingID]
	if !ok {
		return BindingView{}, false
	}
	out := BindingView{
		ID: b.ID, ConnID: b.ConnID, MappingID: b.MappingID, Type: b.Type.String(), Protocol: b.Protocol,
		Subdomain: b.Subdomain, Port: b.Port, LogicalPort: b.LogicalPort,
		BytesIn: b.BytesIn.Load(), BytesOut: b.BytesOut.Load(), Enabled: b.Enabled(),
	}
	if conn, ok := r.conns[b.ConnID]; ok {
		out.Username = conn.Username
	}
	return out, true
}

// BindingStats 返回映射当前在线状态与累计流量。
func (r *Registry) BindingStats(mappingID string) (online bool, bytesIn, bytesOut int64) {
	r.mu.RLock()
	b, ok := r.byMapping[mappingID]
	r.mu.RUnlock()
	if !ok {
		return false, 0, 0
	}
	return true, b.BytesIn.Load(), b.BytesOut.Load()
}

// SetMappingEnabled 切换映射绑定的放行状态；停用时终止其已承载的业务会话。
func (r *Registry) SetMappingEnabled(mappingID string, enabled bool) bool {
	r.mu.RLock()
	b, ok := r.byMapping[mappingID]
	r.mu.RUnlock()
	if !ok {
		return false
	}
	b.SetEnabled(enabled)
	return true
}

// TerminateMapping 关闭映射的运行时绑定（保留 SSH 连接与映射记录）。
func (r *Registry) TerminateMapping(mappingID string) bool {
	r.mu.Lock()
	b, ok := r.byMapping[mappingID]
	if !ok {
		r.mu.Unlock()
		return false
	}
	conn := r.conns[b.ConnID]
	if conn != nil {
		_, _ = conn.removeBinding(b.ID)
	}
	r.detachBindingLocked(b)
	r.mu.Unlock()
	_ = b.Close()
	return true
}

// UpdateMappingSubdomain 在线更新 HTTP 绑定的子域路由；新子域已被占用时返回 false。
func (r *Registry) UpdateMappingSubdomain(mappingID, sub string) bool {
	r.mu.Lock()
	b, ok := r.byMapping[mappingID]
	if !ok || b.Subdomain == sub {
		r.mu.Unlock()
		return ok
	}
	if _, exists := r.bySubdomain[sub]; exists {
		r.mu.Unlock()
		return false
	}
	old := b.Subdomain
	delete(r.bySubdomain, old)
	b.Subdomain = sub
	r.bySubdomain[sub] = b
	rename := b.renameSubdomain
	r.mu.Unlock()
	if rename != nil {
		rename(old, sub)
	}
	return true
}

// AdoptMapping 把临时绑定转为映射绑定；资源归属保持一致。
func (r *Registry) AdoptMapping(bindingID string, m model.Mapping) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.byBinding[bindingID]
	if !ok {
		return ErrBindingNotFound
	}
	if b.MappingID != "" {
		return ErrMappingInUse
	}
	if _, exists := r.byMapping[m.ID]; exists {
		return ErrMappingInUse
	}
	if b.Type == TunnelHTTP && m.Protocol != model.ProtocolHTTP {
		return fmt.Errorf("session: 绑定类型与映射协议不一致")
	}
	if b.Type == TunnelTCP && (m.Protocol == model.ProtocolHTTP || m.WebOnly()) {
		return fmt.Errorf("session: 绑定类型与映射协议不一致")
	}
	if b.Type == TunnelHTTP && b.Subdomain != m.Subdomain {
		return fmt.Errorf("session: 绑定子域与映射子域不一致")
	}
	b.MappingID = m.ID
	b.Protocol = m.Protocol
	b.SetEnabled(m.Enabled)
	r.byMapping[m.ID] = b
	return nil
}

// LabelBindings 在一组连接中按 ID 查找绑定快照。
func (r *Registry) BindingView(id string) (BindingView, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.byBinding[id]
	if !ok {
		return BindingView{}, false
	}
	var username string
	if conn, ok := r.conns[b.ConnID]; ok {
		username = conn.Username
	}
	return BindingView{
		ID: b.ID, ConnID: b.ConnID, Username: username, MappingID: b.MappingID,
		Type: b.Type.String(), Protocol: b.Protocol, Subdomain: b.Subdomain, Port: b.Port,
		LogicalPort: b.LogicalPort, BytesIn: b.BytesIn.Load(), BytesOut: b.BytesOut.Load(),
		Enabled: b.Enabled(),
	}, true
}

// LookupBySubdomain 用于 HTTP 反代路由。
func (r *Registry) LookupBySubdomain(subdomain string) (*TunnelBinding, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.bySubdomain[subdomain]
	return b, ok
}

// LookupByPort 用于公网 TCP 监听器查找归属。
func (r *Registry) LookupByPort(port int) (*TunnelBinding, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.byPort[port]
	return b, ok
}

// LookupByLogicalPort 供 Web 远程会话按逻辑端口定位绑定。
func (r *Registry) LookupByLogicalPort(port int) (*TunnelBinding, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.byLogical[port]
	return b, ok
}

// LookupByMapping 返回映射当前在线绑定。
func (r *Registry) LookupByMapping(mappingID string) (*TunnelBinding, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.byMapping[mappingID]
	return b, ok
}

// SubdomainInUse 给子域生成器使用。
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

// ConnectionCount 返回指定用户的在线连接数。
func (r *Registry) ConnectionCount(username string) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byUser[username])
}

// ConnectionsByUser 返回某个用户的在线连接。
func (r *Registry) ConnectionsByUser(username string) []*ConnSession {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*ConnSession, 0, len(r.byUser[username]))
	for _, c := range r.byUser[username] {
		out = append(out, c)
	}
	return out
}

// Snapshot 返回所有连接，按开始时间升序。
func (r *Registry) Snapshot() []*ConnSession {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*ConnSession, 0, len(r.conns))
	for _, c := range r.conns {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out
}

// Kick 通过 connID 立即关闭对应连接。
func (r *Registry) Kick(connID string) bool { return r.RemoveWithReason(connID, "kicked") }

// Extend 把指定连接的剩余时长延长 delta。
func (r *Registry) Extend(connID string, delta time.Duration) (time.Time, bool) {
	return r.adjustDuration(connID, delta)
}

// Reduce 把指定连接的剩余时长缩短 delta。
func (r *Registry) Reduce(connID string, delta time.Duration) (time.Time, bool) {
	return r.adjustDuration(connID, -delta)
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

func (r *Registry) adjustDuration(connID string, delta time.Duration) (time.Time, bool) {
	r.mu.RLock()
	conn, ok := r.conns[connID]
	r.mu.RUnlock()
	if !ok {
		return time.Time{}, false
	}
	if conn.ExpiresAt.IsZero() {
		return conn.ExpiresAt, true
	}
	remaining := time.Until(conn.ExpiresAt) + delta
	if remaining <= 0 {
		r.RemoveWithReason(connID, "shrunk")
		return time.Now(), true
	}
	return conn.Reschedule(remaining, func() { r.Remove(connID) }), true
}

// NewConnSession 构造一个未注册的 ConnSession；调用方负责后续 Register。
func NewConnSession(id, username, remoteAddr string, duration time.Duration, onExpire func()) *ConnSession {
	c := &ConnSession{
		ID:         id,
		Username:   username,
		RemoteAddr: remoteAddr,
		StartedAt:  time.Now(),
	}
	c.scheduleExpiry(duration, onExpire)
	return c
}
