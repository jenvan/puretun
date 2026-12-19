package sshd

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jenvan/puretun/internal/model"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	tcpproxy "github.com/jenvan/puretun/internal/proxy/tcp"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/util/subdomain"
	"golang.org/x/crypto/ssh"
)

const mappingBindPrefix = "mp-"

// connState 与单条 SSH 连接共生。
type connState struct {
	server   *Server
	sshConn  *ssh.ServerConn
	conn     *session.ConnSession
	username string

	// mappingShareID 非空表示该连接由映射级访问公钥认证，只能访问该映射。
	mappingShareID        string
	mappingKeyFingerprint string

	// stderr 回显：session channel 建立前缓存 pending，建立后立即 flush。
	stderrMu    sync.Mutex
	stderrW     atomic.Pointer[io.Writer]
	pendingMsgs []string

	mu       sync.Mutex
	bindings map[string]string

	// egress 出站代理：每条 SSH 连接一条聚合 TunnelBinding，用于统计 -D 流量。
	egressMu      sync.Mutex
	egressBinding *session.TunnelBinding
}

// getEgressBinding 懒创建并返回当前连接唯一的聚合 egress TunnelBinding，用于 -D 流量统计。
func (st *connState) getEgressBinding() *session.TunnelBinding {
	st.egressMu.Lock()
	defer st.egressMu.Unlock()
	if st.egressBinding != nil {
		return st.egressBinding
	}
	b := session.NewBinding(uuid.NewString())
	b.Type = session.TunnelEgress
	b.Protocol = "egress"
	if err := st.server.opts.Registry.AddBinding(st.conn.ID, b); err != nil {
		// 注册失败（如连接已关闭）时退化为匿名计数对象，不影响转发本身。
		return b
	}
	st.egressBinding = b
	return b
}

func bindKey(addr string, port int) string { return addr + ":" + strconv.Itoa(port) }

// writeStderr 写入回显信息；session channel 未就绪时暂存，就绪后 flush。
func (st *connState) writeStderr(msg string) {
	st.stderrMu.Lock()
	defer st.stderrMu.Unlock()
	if w := st.stderrW.Load(); w != nil {
		fmt.Fprint(*w, msg)
		return
	}
	st.pendingMsgs = append(st.pendingMsgs, msg)
}

// handleConn 完成 SSH 握手 → 注册 ConnSession → 派发 channels / global requests。
func (s *Server) handleConn(ctx context.Context, raw net.Conn) {
	if d, ok := raw.(*net.TCPConn); ok {
		_ = d.SetKeepAlive(true)
	}
	_ = raw.SetDeadline(time.Now().Add(HandshakeTimeout))
	sshConn, chans, reqs, err := ssh.NewServerConn(raw, s.cfg)
	if err != nil {
		s.opts.Logger.Info("握手失败", "remote", raw.RemoteAddr().String(), "err", err)
		_ = raw.Close()
		return
	}
	_ = raw.SetDeadline(time.Time{})

	username := sshConn.Permissions.Extensions["puretun-username"]
	method := sshConn.Permissions.Extensions["puretun-method"]
	shareID := sshConn.Permissions.Extensions["puretun-mapping-id"]
	keyFingerprint := sshConn.Permissions.Extensions["puretun-mapping-fingerprint"]
	if shareID != "" {
		// 认证后再次校验，防止认证与建连之间映射或公钥被撤销。
		if s.opts.MappingKeyAuth == nil {
			_ = sshConn.Close()
			return
		}
		m := s.opts.MappingKeyAuth(username, keyFingerprint)
		if m == nil || m.ID != shareID || m.Username != username {
			_ = sshConn.Close()
			return
		}
	}
	entry := s.opts.UserByUsername(username)
	if entry == nil || !entry.IsEnabled() || entry.IsExpired() {
		_ = sshConn.Close()
		return
	}
	duration := entry.Duration
	if duration == 0 {
		duration = s.opts.DefaultTTL()
	}

	id := uuid.NewString()
	conn := session.NewConnSession(id, username, sshConn.RemoteAddr().String(), duration, func() {
		s.opts.Logger.Info("会话到期", "conn", id, "username", username)
		s.opts.Registry.RemoveWithReason(id, "expired")
	})
	conn.SetConnCloser(func() error { return sshConn.Close() })

	if err := s.opts.Registry.Register(conn, s.opts.MaxConnections(*entry)); err != nil {
		s.opts.Logger.Info("连接配额不足", "conn", id, "username", username, "err", err)
		_ = sshConn.Close()
		return
	}
	s.opts.Logger.Info("SSH 连接建立", "conn", id, "username", username, "remote", sshConn.RemoteAddr(), "auth", method, "mapping", shareID)

	state := &connState{
		server: s, sshConn: sshConn, conn: conn, username: username,
		mappingShareID: shareID, mappingKeyFingerprint: keyFingerprint,
		bindings: map[string]string{},
	}
	go state.serveGlobalRequests(ctx, reqs)
	go state.serveChannels(ctx, chans)

	go func() {
		_ = sshConn.Wait()
		s.opts.Registry.Remove(id)
		s.opts.Logger.Info("SSH 连接断开", "conn", id, "username", username)
	}()
}

// serveChannels 接受 session / direct-tcpip channel；flush pending 回显消息。
func (st *connState) serveChannels(ctx context.Context, chans <-chan ssh.NewChannel) {
	for newCh := range chans {
		if st.mappingShareID != "" {
			if newCh.ChannelType() != "direct-tcpip" {
				_ = newCh.Reject(ssh.Prohibited, "mapping access key only allows SSH local forwarding")
				continue
			}
			st.handleDirectTCPIP(ctx, newCh)
			continue
		}
		switch newCh.ChannelType() {
		case "direct-tcpip":
			st.handleDirectTCPIP(ctx, newCh)
			continue
		case "session":
			// 继续下方 session 处理
		default:
			_ = newCh.Reject(ssh.UnknownChannelType, "only session and direct-tcpip channels are accepted")
			continue
		}
		ch, reqs, err := newCh.Accept()
		if err != nil {
			continue
		}
		stderr := ch.Stderr()
		var w io.Writer = stderr
		st.stderrMu.Lock()
		if st.stderrW.CompareAndSwap(nil, &w) {
			msgs := st.pendingMsgs
			st.pendingMsgs = nil
			st.stderrMu.Unlock()
			for _, m := range msgs {
				fmt.Fprint(stderr, m)
			}
		} else {
			st.stderrMu.Unlock()
		}
		go st.serveSessionRequests(ch, reqs)
		// 监听 stdin：Ctrl+C (0x03) / Ctrl+D (0x04) 触发整条连接关闭。
		go func(ch ssh.Channel) {
			buf := make([]byte, 64)
			for {
				n, err := ch.Read(buf)
				if err != nil {
					return
				}
				for _, b := range buf[:n] {
					if b == 0x03 || b == 0x04 {
						_ = st.sshConn.Close()
						return
					}
				}
			}
		}(ch)
	}
}

// serveSessionRequests 处理 session channel 上的请求。
// PureTun 不提供交互式会话：pty-req / exec 等一律拒绝，只有 shell 请求回成功——
// 让 `ssh -R`（不带 -N）客户端保持连接，并在 stderr 上接收隧道回显（R-21）。
func (st *connState) serveSessionRequests(ch ssh.Channel, reqs <-chan *ssh.Request) {
	for req := range reqs {
		if !req.WantReply {
			continue
		}
		_ = req.Reply(req.Type == "shell", nil)
	}
	_ = ch.Close()
}

// handleDirectTCPIP 处理 direct-tcpip：优先按映射 ID 路由到映射目标，其余走 ssh -D 出站代理。
func (st *connState) handleDirectTCPIP(ctx context.Context, newCh ssh.NewChannel) {
	var p tcpproxy.ForwardedTCPIPPayload
	if err := ssh.Unmarshal(newCh.ExtraData(), &p); err != nil {
		_ = newCh.Reject(ssh.ConnectionFailed, "bad direct-tcpip payload")
		return
	}
	host := p.ConnectedAddr
	if host == "" {
		host = "localhost"
	}
	if id, ok := mappingIDFromBindAddr(host); ok {
		st.handleMappingDirectTCPIP(ctx, newCh, id)
		return
	}
	if st.mappingShareID != "" {
		_ = newCh.Reject(ssh.Prohibited, "mapping access key only allows its own mapping")
		return
	}
	if !st.server.opts.EgressEnabled {
		_ = newCh.Reject(ssh.Prohibited, "egress disabled")
		return
	}
	entry := st.server.opts.UserByUsername(st.username)
	if entry == nil || !st.server.opts.AllowEgress(*entry) {
		_ = newCh.Reject(ssh.Prohibited, "egress not allowed for this user")
		return
	}
	port := int(p.ConnectedPort)
	target := net.JoinHostPort(host, strconv.Itoa(port))
	if denied := st.egressDenied(host); denied {
		_ = newCh.Reject(ssh.Prohibited, "target denied by egress.deny_cidrs")
		return
	}
	timeout := st.server.opts.EgressDialTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	upstream, err := dialEgress(ctx, host, port, timeout, st.server.opts.EgressDenyPrefixes, 2)
	if err != nil {
		st.server.opts.Logger.Info("direct-tcpip 拨号失败", "conn", st.conn.ID, "target", target, "err", err)
		_ = newCh.Reject(ssh.ConnectionFailed, "egress dial failed")
		return
	}
	ch, reqs, err := newCh.Accept()
	if err != nil {
		_ = upstream.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	tun := &channelConn{ch: ch, local: upstream.LocalAddr(), remote: upstream.RemoteAddr()}
	binding := st.getEgressBinding()
	untrack := binding.Track(upstream)
	st.server.opts.Logger.Info("direct-tcpip 建立", "conn", st.conn.ID, "target", target)
	tcpproxy.Forward(upstream, tun,
		func(n int64) { binding.BytesIn.Add(n) },
		func(n int64) { binding.BytesOut.Add(n) },
	)
	untrack()
}

// handleMappingDirectTCPIP 将 ssh -L 的映射目标（mp-<id>）路由到该映射当前反向绑定。
// 仅映射所有者，或持有该映射访问密钥的受限 SSH 会话可访问。
func (st *connState) handleMappingDirectTCPIP(ctx context.Context, newCh ssh.NewChannel, mappingID string) {
	if st.mappingShareID != "" {
		if st.mappingShareID != mappingID || st.mappingKeyFingerprint == "" || st.server.opts.MappingKeyAuth == nil {
			_ = newCh.Reject(ssh.Prohibited, "mapping access key does not grant this mapping")
			return
		}
		current := st.server.opts.MappingKeyAuth(st.username, st.mappingKeyFingerprint)
		if current == nil || current.ID != mappingID || current.Username != st.username {
			_ = newCh.Reject(ssh.Prohibited, "mapping access key revoked or mapping changed")
			return
		}
	}
	m, err := st.server.opts.Mapping(mappingID)
	if err != nil || m == nil {
		_ = newCh.Reject(ssh.Prohibited, "mapping not found")
		return
	}
	if m.Username != st.username {
		_ = newCh.Reject(ssh.Prohibited, "mapping does not belong to this user")
		return
	}
	if m.Protocol != model.ProtocolTCP {
		_ = newCh.Reject(ssh.Prohibited, "SSH local forwarding is only available for TCP mappings")
		return
	}
	if !m.Enabled || !st.allowTCP() {
		_ = newCh.Reject(ssh.Prohibited, "mapping disabled")
		return
	}
	binding, ok := st.server.opts.Registry.LookupByMapping(mappingID)
	if !ok || !binding.Enabled() {
		_ = newCh.Reject(ssh.ConnectionFailed, "mapping offline")
		return
	}
	upstream, err := binding.Dial(ctx)
	if err != nil {
		_ = newCh.Reject(ssh.ConnectionFailed, "mapping target unavailable")
		return
	}
	ch, reqs, err := newCh.Accept()
	if err != nil {
		_ = upstream.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	tun := &channelConn{ch: ch, local: upstream.LocalAddr(), remote: upstream.RemoteAddr()}
	st.server.opts.Logger.Info("direct-tcpip 映射访问", "conn", st.conn.ID, "username", st.username, "mapping", mappingID)
	tcpproxy.Forward(upstream, tun,
		func(n int64) { binding.BytesIn.Add(n) },
		func(n int64) { binding.BytesOut.Add(n) },
	)
}

// egressDenied 判断目标 host 是否命中 deny_cidrs。
func (st *connState) egressDenied(host string) bool {
	prefixes := st.server.opts.EgressDenyPrefixes
	if len(prefixes) == 0 {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		addrs, err := net.LookupIP(host)
		if err != nil {
			return false
		}
		for _, a := range addrs {
			if ipIsDenied(a, prefixes) {
				return true
			}
		}
		return false
	}
	return ipIsDenied(ip, prefixes)
}

func ipIsDenied(ip net.IP, prefixes []netip.Prefix) bool {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	a = a.Unmap()
	for _, p := range prefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// serveGlobalRequests 处理 tcpip-forward / cancel-tcpip-forward。
func (st *connState) serveGlobalRequests(ctx context.Context, reqs <-chan *ssh.Request) {
	for req := range reqs {
		if st.mappingShareID != "" {
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
			continue
		}
		switch req.Type {
		case "tcpip-forward":
			st.handleForward(ctx, req)
		case "cancel-tcpip-forward":
			st.handleCancelForward(req)
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

type tcpipForwardPayload struct {
	BindAddr string
	BindPort uint32
}

// mappingIDFromBindAddr 解析命名映射语法：BindAddr 以 mp- 开头时即为映射 ID。
func mappingIDFromBindAddr(addr string) (string, bool) {
	if !strings.HasPrefix(addr, mappingBindPrefix) {
		return "", false
	}
	id := strings.TrimSpace(addr)
	if len(id) <= len(mappingBindPrefix) {
		return "", false
	}
	return id, true
}

func (st *connState) handleForward(ctx context.Context, req *ssh.Request) {
	var p tcpipForwardPayload
	if err := ssh.Unmarshal(req.Payload, &p); err != nil {
		_ = req.Reply(false, nil)
		return
	}
	clientPort := int(p.BindPort)
	st.server.opts.Logger.Info("收到 tcpip-forward", "conn", st.conn.ID, "bind_addr", p.BindAddr, "bind_port", p.BindPort)

	if id, ok := mappingIDFromBindAddr(p.BindAddr); ok {
		st.bindMapping(ctx, req, id, clientPort)
		return
	}
	switch p.BindAddr {
	case "http", "https":
		st.allocateHTTP(req, p.BindAddr, clientPort, nil)
	default:
		st.allocateTCP(req, p.BindAddr, clientPort, nil)
	}
}

// bindMapping 处理命名映射绑定的转发请求。
func (st *connState) bindMapping(ctx context.Context, req *ssh.Request, mappingID string, clientPort int) {
	m, err := st.server.opts.Mapping(mappingID)
	if err != nil || m == nil {
		st.replyForwardError(req, "unknown mapping")
		return
	}
	if m.Username != st.username {
		st.replyForwardError(req, "mapping does not belong to this user")
		return
	}
	if clientPort != 0 {
		st.replyForwardError(req, "use BindPort 0; the server allocates ports for named mappings")
		return
	}
	switch m.Protocol {
	case model.ProtocolHTTP:
		st.allocateHTTP(req, mappingID, clientPort, m)
	case model.ProtocolTCP:
		if !st.allowTCP() {
			st.replyForwardError(req, "TCP mappings are not allowed for this user")
			return
		}
		if m.TCPAccess == model.TCPAccessSSH {
			st.allocateSSHOnly(req, mappingID, m)
			return
		}
		st.allocateTCP(req, mappingID, clientPort, m)
	default:
		st.allocateWebOnly(req, mappingID, m)
	}
}

func (st *connState) allowTCP() bool {
	entry := st.server.opts.UserByUsername(st.username)
	return entry != nil && st.server.opts.AllowTCP(*entry)
}

// allocateHTTP 创建 HTTP 绑定。m 为 nil 时是临时快捷隧道。
func (st *connState) allocateHTTP(req *ssh.Request, bindAddr string, clientPort int, m *model.Mapping) {
	router := st.server.opts.HTTPRouter
	if router == nil {
		st.replyForwardError(req, "HTTP proxy not configured")
		return
	}
	if clientPort != 0 {
		st.replyForwardError(req, "use -R http:0:... or -R mp-<id>:0:...; HTTP bind ports are allocated by the server")
		return
	}
	enabled := true
	sub := ""
	protocol := model.ProtocolHTTP
	if m != nil {
		sub, enabled, protocol = m.Subdomain, m.Enabled, m.Protocol
	} else {
		if bindAddr == "https" && !st.server.opts.HTTPSEnabled {
			st.replyForwardError(req, "HTTPS listener is not configured")
			return
		}
		generated, err := subdomain.Generate(
			st.server.opts.SubdomainLength,
			st.server.opts.SubdomainLength,
			func(s string) bool { return router.Has(s) },
		)
		if err != nil {
			st.replyForwardError(req, err.Error())
			return
		}
		sub = generated
	}
	if m != nil {
		if _, online := st.server.opts.Registry.LookupByMapping(m.ID); online {
			st.replyForwardError(req, "mapping already has an online binding")
			return
		}
	}
	if router.Has(sub) {
		st.replyForwardError(req, "subdomain already in use")
		return
	}

	actualPort := 80
	scheme := "http"
	if m != nil {
		if st.server.opts.HTTPSEnabled {
			actualPort, scheme = 443, "https"
		}
	} else if bindAddr == "https" {
		actualPort, scheme = 443, "https"
	}

	binding := session.NewBinding(uuid.NewString())
	binding.Type = session.TunnelHTTP
	binding.Protocol = protocol
	binding.Subdomain = sub
	if m != nil {
		binding.MappingID = m.ID
	}
	binding.SetEnabled(enabled)

	currentSub := sub
	binding.BindAddr, binding.ReplyPort = bindAddr, actualPort
	binding.SetDial(func(ctx context.Context) (net.Conn, error) {
		if !binding.Enabled() {
			return nil, ErrBindingDisabled
		}
		conn, err := st.openForwarded(bindAddr, actualPort)
		if err != nil {
			return nil, err
		}
		return newTrackedConn(conn, binding, false), nil
	})
	dial := func(ctx context.Context) (net.Conn, error) {
		if !binding.Enabled() {
			return nil, httpproxy.ErrMappingDisabled
		}
		conn, err := st.openForwarded(bindAddr, actualPort)
		if err != nil {
			return nil, err
		}
		return newTrackedConn(conn, binding, httpproxy.IsAnonymous(ctx)), nil
	}
	router.Add(currentSub, dial)
	binding.SetSubdomainRenamer(func(old, new string) {
		router.Remove(old)
		router.Add(new, dial)
		if currentSub == old {
			currentSub = new
		}
	})
	binding.SetCloser(func() error {
		router.Remove(currentSub)
		return nil
	})

	if err := st.server.opts.Registry.AddBinding(st.conn.ID, binding); err != nil {
		_ = binding.Close()
		st.replyForwardError(req, bindingErrorText(err))
		return
	}
	st.rememberBinding(bindAddr, clientPort, actualPort, binding.ID)

	if req.WantReply {
		reply := make([]byte, 4)
		binary.BigEndian.PutUint32(reply, uint32(actualPort))
		_ = req.Reply(true, reply)
	}
	url := fmt.Sprintf("%s://%s.%s", scheme, sub, st.server.opts.RootDomain)
	st.server.opts.Logger.Info("tcpip-forward(http) 分配", "conn", st.conn.ID, "mapping", binding.MappingID, "subdomain", sub, "url", url)
	st.writeStderr(fmt.Sprintf("HTTP tunnel: %s\r\n", url))
}

// allocateTCP 创建公网 TCP 绑定。m 为 nil 时是临时快捷隧道。
func (st *connState) allocateTCP(req *ssh.Request, bindAddr string, clientPort int, m *model.Mapping) {
	entry := st.server.opts.UserByUsername(st.username)
	allowedPorts := []int(nil)
	if entry != nil {
		allowedPorts = entry.AllowedPorts
	}
	fixedPort := 0
	if m != nil {
		if m.TCPMode == model.TCPModeFixed {
			if m.TCPPort == nil {
				st.replyForwardError(req, "mapping has no reserved port")
				return
			}
			fixedPort = *m.TCPPort
		}
	} else {
		if !st.allowTCP() {
			st.replyForwardError(req, "native TCP exposure is not allowed for this user")
			return
		}
		if clientPort != 0 {
			if !contains(allowedPorts, clientPort) {
				st.replyForwardError(req, fmt.Sprintf("port %d not in allowed list; use -R tcp:0:...", clientPort))
				return
			}
			fixedPort = clientPort
		}
	}

	binding := session.NewBinding(uuid.NewString())
	binding.Type = session.TunnelTCP
	binding.Protocol = model.ProtocolTCP
	enabled := true
	if m != nil {
		binding.MappingID = m.ID
		binding.Protocol = m.Protocol
		enabled = m.Enabled
	}
	binding.SetEnabled(enabled)

	ready := make(chan int, 1)
	port, err := st.server.opts.TCPPool.Allocate(context.Background(), "0.0.0.0", fixedPort, func(ext net.Conn) {
		if !binding.Enabled() {
			_ = ext.Close()
			return
		}
		p := <-ready
		ready <- p
		st.bridgeExternal(ext, binding, bindAddr, p)
	})
	if err != nil {
		st.replyForwardError(req, err.Error())
		return
	}
	binding.Port = port
	binding.BindAddr, binding.ReplyPort = bindAddr, port
	binding.SetDial(func(context.Context) (net.Conn, error) {
		if !binding.Enabled() {
			return nil, ErrBindingDisabled
		}
		conn, err := st.openForwarded(bindAddr, port)
		if err != nil {
			return nil, err
		}
		return newTrackedConn(conn, binding, false), nil
	})
	ready <- port
	binding.SetCloser(func() error {
		st.server.opts.TCPPool.Release(port)
		return nil
	})

	if err := st.server.opts.Registry.AddBinding(st.conn.ID, binding); err != nil {
		_ = binding.Close()
		st.replyForwardError(req, bindingErrorText(err))
		return
	}
	st.rememberBinding(bindAddr, clientPort, port, binding.ID)

	if req.WantReply {
		reply := make([]byte, 4)
		binary.BigEndian.PutUint32(reply, uint32(port))
		_ = req.Reply(true, reply)
	}
	st.server.opts.Logger.Info("tcpip-forward(tcp) 分配", "conn", st.conn.ID, "mapping", binding.MappingID, "port", port)
	st.writeStderr(fmt.Sprintf("TCP tunnel: %s:%d\r\n", st.server.opts.RootDomain, port))
}

// allocateSSHOnly 为仅 SSH 本地转发的 TCP 映射分配内部逻辑端口，不创建公网监听。
func (st *connState) allocateSSHOnly(req *ssh.Request, bindAddr string, m *model.Mapping) {
	binding := session.NewBinding(uuid.NewString())
	binding.Type = session.TunnelSSH
	binding.Protocol = model.ProtocolTCP
	binding.MappingID = m.ID
	binding.BindAddr, binding.ReplyPort = bindAddr, 0
	binding.SetEnabled(m.Enabled)
	if err := st.server.opts.Registry.AddBinding(st.conn.ID, binding); err != nil {
		st.replyForwardError(req, bindingErrorText(err))
		return
	}
	logical := binding.LogicalPort
	binding.BindAddr, binding.ReplyPort = bindAddr, logical
	binding.SetDial(func(context.Context) (net.Conn, error) {
		if !binding.Enabled() {
			return nil, ErrBindingDisabled
		}
		conn, err := st.openForwarded(bindAddr, logical)
		if err != nil {
			return nil, err
		}
		return newTrackedConn(conn, binding, false), nil
	})
	st.rememberBinding(bindAddr, 0, logical, binding.ID)
	if req.WantReply {
		reply := make([]byte, 4)
		binary.BigEndian.PutUint32(reply, uint32(logical))
		_ = req.Reply(true, reply)
	}
	st.server.opts.Logger.Info("tcpip-forward(ssh) 分配", "conn", st.conn.ID, "mapping", binding.MappingID, "logical_port", logical)
	st.writeStderr(fmt.Sprintf("SSH mapping %s ready; use ssh -L with %s:<target port>\r\n", m.ID, m.ID))
}

// allocateWebOnly 为 SSH/VNC/RDP 映射分配内部逻辑端口，不创建公网监听。
func (st *connState) allocateWebOnly(req *ssh.Request, bindAddr string, m *model.Mapping) {
	binding := session.NewBinding(uuid.NewString())
	binding.Type = session.TunnelWebOnly
	binding.Protocol = m.Protocol
	binding.MappingID = m.ID
	binding.BindAddr, binding.ReplyPort = bindAddr, 0
	binding.SetEnabled(m.Enabled)
	if err := st.server.opts.Registry.AddBinding(st.conn.ID, binding); err != nil {
		st.replyForwardError(req, bindingErrorText(err))
		return
	}
	logical := binding.LogicalPort
	binding.BindAddr, binding.ReplyPort = bindAddr, logical
	binding.SetDial(func(context.Context) (net.Conn, error) {
		if !binding.Enabled() {
			return nil, ErrBindingDisabled
		}
		conn, err := st.openForwarded(bindAddr, logical)
		if err != nil {
			return nil, err
		}
		return newTrackedConn(conn, binding, false), nil
	})
	st.rememberBinding(bindAddr, 0, binding.LogicalPort, binding.ID)
	if req.WantReply {
		reply := make([]byte, 4)
		binary.BigEndian.PutUint32(reply, uint32(binding.LogicalPort))
		_ = req.Reply(true, reply)
	}
	st.server.opts.Logger.Info("tcpip-forward(web) 分配", "conn", st.conn.ID, "mapping", binding.MappingID, "protocol", m.Protocol, "logical_port", binding.LogicalPort)
	st.writeStderr(fmt.Sprintf("Web-only mapping %s ready (%s) at logical port %d\r\n", m.ID, m.Protocol, binding.LogicalPort))
}

// openForwarded 在客户端连接上打开 forwarded-tcpip 通道；payload 使用原始 BindAddr 与回复端口。
func (st *connState) openForwarded(bindAddr string, replyPort int) (net.Conn, error) {
	host, portStr, _ := net.SplitHostPort(st.sshConn.RemoteAddr().String())
	if portStr == "" {
		host = st.sshConn.RemoteAddr().String()
	}
	payload := tcpproxy.ForwardedTCPIPPayload{
		ConnectedAddr: bindAddr,
		ConnectedPort: uint32(replyPort),
		OriginAddr:    host,
	}.Marshal()
	ch, reqs, err := st.sshConn.OpenChannel("forwarded-tcpip", payload)
	if err != nil {
		return nil, err
	}
	go ssh.DiscardRequests(reqs)
	return &channelConn{ch: ch, local: st.sshConn.LocalAddr(), remote: st.sshConn.RemoteAddr()}, nil
}

var ErrBindingDisabled = errors.New("mapping disabled")

func (st *connState) rememberBinding(bindAddr string, requested, actual int, bindingID string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.bindings[bindKey(bindAddr, requested)] = bindingID
	if actual != requested {
		st.bindings[bindKey(bindAddr, actual)] = bindingID
	}
}

func bindingErrorText(err error) string {
	switch err {
	case session.ErrMappingInUse:
		return "mapping already has an online binding"
	case session.ErrSubdomainInUse:
		return "subdomain already in use"
	case session.ErrPortInUse:
		return "port already in use"
	case session.ErrSessionNotFound:
		return "session closed"
	}
	return err.Error()
}

func (st *connState) replyForwardError(req *ssh.Request, msg string) {
	st.server.opts.Logger.Info("tcpip-forward 拒绝", "conn", st.conn.ID, "reason", msg)
	st.writeStderr(fmt.Sprintf("tunnel rejected: %s\r\n", msg))
	if req.WantReply {
		_ = req.Reply(false, nil)
	}
}

func (st *connState) bridgeExternal(ext net.Conn, binding *session.TunnelBinding, bindAddr string, port int) {
	host, portStr, _ := net.SplitHostPort(ext.RemoteAddr().String())
	originPort, _ := strconv.Atoi(portStr)
	connectedAddr := bindAddr
	if connectedAddr == "" {
		connectedAddr = "0.0.0.0"
	}
	payload := tcpproxy.ForwardedTCPIPPayload{
		ConnectedAddr: connectedAddr,
		ConnectedPort: uint32(port),
		OriginAddr:    host,
		OriginPort:    uint32(originPort),
	}.Marshal()
	ch, reqs, err := st.sshConn.OpenChannel("forwarded-tcpip", payload)
	if err != nil {
		_ = ext.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	tunConn := &channelConn{ch: ch, local: ext.LocalAddr(), remote: ext.RemoteAddr()}
	tracked := newTrackedConn(ext, binding, false)
	tcpproxy.Forward(tracked, tunConn,
		func(n int64) { binding.BytesIn.Add(n) },
		func(n int64) { binding.BytesOut.Add(n) },
	)
}

func (st *connState) handleCancelForward(req *ssh.Request) {
	var p tcpipForwardPayload
	_ = ssh.Unmarshal(req.Payload, &p)
	key := bindKey(p.BindAddr, int(p.BindPort))
	st.mu.Lock()
	bindingID, ok := st.bindings[key]
	if ok {
		delete(st.bindings, key)
	}
	st.mu.Unlock()
	if ok {
		_ = st.server.opts.Registry.RemoveBinding(st.conn.ID, bindingID)
	}
	if req.WantReply {
		_ = req.Reply(ok, nil)
	}
}

func contains(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// trackedConn 在关闭时注销绑定的业务连接跟踪。
type trackedConn struct {
	net.Conn
	binding *session.TunnelBinding
	untrack func()
	once    sync.Once
}

func newTrackedConn(c net.Conn, b *session.TunnelBinding, anonymous bool) *trackedConn {
	t := &trackedConn{Conn: c, binding: b}
	if anonymous {
		t.untrack = b.TrackAnonymous(t)
	} else {
		t.untrack = b.Track(t)
	}
	return t
}

func (t *trackedConn) Close() error {
	err := t.Conn.Close()
	t.once.Do(t.untrack)
	return err
}

type channelConn struct {
	ch     ssh.Channel
	local  net.Addr
	remote net.Addr
}

func (c *channelConn) Read(b []byte) (int, error)       { return c.ch.Read(b) }
func (c *channelConn) Write(b []byte) (int, error)      { return c.ch.Write(b) }
func (c *channelConn) Close() error                     { return c.ch.Close() }
func (c *channelConn) CloseWrite() error                { return c.ch.CloseWrite() }
func (c *channelConn) LocalAddr() net.Addr              { return c.local }
func (c *channelConn) RemoteAddr() net.Addr             { return c.remote }
func (c *channelConn) SetDeadline(time.Time) error      { return nil }
func (c *channelConn) SetReadDeadline(time.Time) error  { return nil }
func (c *channelConn) SetWriteDeadline(time.Time) error { return nil }
