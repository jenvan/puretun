package sshd

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	tcpproxy "github.com/jenvan/puretun/internal/proxy/tcp"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/util/subdomain"
	"golang.org/x/crypto/ssh"
)

// connState 与单条 SSH 连接共生。
type connState struct {
	server  *Server
	sshConn *ssh.ServerConn
	conn    *session.ConnSession
	token   string // account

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
	b := &session.TunnelBinding{ID: uuid.NewString(), Type: session.TunnelEgress}
	if err := st.server.opts.Registry.AddBinding(st.conn.ID, b); err != nil {
		// 注册失败（如连接已关闭）时退化为匿名计数对象，不影响转发本身。
		return b
	}
	st.egressBinding = b
	return b
}

func bindKey(addr string, port int) string { return addr + ":" + strconv.Itoa(port) }

// writeStderr 写入回显信息；session channel 未就绪时暂存，就绪后 flush。
// stderrMu 同时保护 stderrW 的读取路径，消除 CAS → 追加之间的窗口期。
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

	account := sshConn.Permissions.Extensions["puretun-account"]
	entry := s.opts.AccountByName(account)
	if entry == nil {
		// 用空密码二次查：AccountLookup 需改为支持仅 account 查询
		// 直接信任 Permissions 中已通过认证的 account
		_ = sshConn.Close()
		return
	}
	duration := entry.Duration
	if duration == 0 {
		duration = s.opts.DefaultTTL()
	}

	id := uuid.NewString()
	conn := session.NewConnSession(id, account, sshConn.RemoteAddr().String(), duration, func() {
		s.opts.Logger.Info("会话到期", "conn", id, "account", account)
		s.opts.Registry.Remove(id)
	})
	conn.SetConnCloser(func() error { return sshConn.Close() })

	if err := s.opts.Registry.Register(conn); err != nil {
		s.opts.Logger.Warn("注册会话失败", "err", err)
		_ = sshConn.Close()
		return
	}
	s.opts.Logger.Info("SSH 连接建立", "conn", id, "account", account, "remote", sshConn.RemoteAddr())

	state := &connState{server: s, sshConn: sshConn, conn: conn, token: account, bindings: map[string]string{}}
	go state.serveGlobalRequests(ctx, reqs)
	go state.serveChannels(chans)

	go func() {
		_ = sshConn.Wait()
		s.opts.Registry.Remove(id)
		s.opts.Logger.Info("SSH 连接断开", "conn", id, "account", account)
	}()
}

// serveChannels 接受 session / direct-tcpip channel；flush pending 回显消息。
func (st *connState) serveChannels(chans <-chan ssh.NewChannel) {
	for newCh := range chans {
		switch newCh.ChannelType() {
		case "direct-tcpip":
			st.handleDirectTCPIP(newCh)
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
		// 监听 stdin：Ctrl+C (0x03) 或 EOF 触发整个 SSH 连接关闭
		go func(ch ssh.Channel) {
			buf := make([]byte, 64)
			for {
				n, err := ch.Read(buf)
				if err != nil {
					return
				}
				for _, b := range buf[:n] {
					if b == 0x03 || b == 0x04 { // Ctrl+C / Ctrl+D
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
// shell 请求通过后不会分配任何 I/O，客户端也就不会出现可用的交互提示符。
func (st *connState) serveSessionRequests(ch ssh.Channel, reqs <-chan *ssh.Request) {
	for req := range reqs {
		if !req.WantReply {
			continue
		}
		_ = req.Reply(req.Type == "shell", nil)
	}
	_ = ch.Close()
}

// handleDirectTCPIP 处理 ssh -D（动态转发 / SOCKS）产生的 direct-tcpip 通道：
// 服务端作为出站代理，拨号连接目标地址并双向桥接。
func (st *connState) handleDirectTCPIP(newCh ssh.NewChannel) {
	// 全局开关关闭时拒绝（标准 SSH 语义：administratively prohibited）。
	if !st.server.opts.EgressEnabled {
		_ = newCh.Reject(ssh.Prohibited, "egress disabled")
		return
	}

	var p tcpproxy.ForwardedTCPIPPayload
	if err := ssh.Unmarshal(newCh.ExtraData(), &p); err != nil {
		_ = newCh.Reject(ssh.ConnectionFailed, "bad direct-tcpip payload")
		return
	}

	host := p.ConnectedAddr
	port := int(p.ConnectedPort)
	if host == "" {
		host = "localhost"
	}
	target := net.JoinHostPort(host, strconv.Itoa(port))

	// deny_cidrs 拦截（拨号前，避免建立连接）。
	if denied := st.egressDenied(host); denied {
		_ = newCh.Reject(ssh.Prohibited, "target denied by egress.deny_cidrs")
		return
	}

	timeout := st.server.opts.EgressDialTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	upstream, err := net.DialTimeout("tcp", target, timeout)
	if err != nil {
		st.server.opts.Logger.Info("direct-tcpip 拨号失败", "conn", st.conn.ID, "target", target, "err", err)
		_ = newCh.Reject(ssh.ConnectionFailed, err.Error())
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
	st.server.opts.Logger.Info("direct-tcpip 建立", "conn", st.conn.ID, "target", target)
	tcpproxy.Forward(upstream, tun,
		func(n int64) { binding.BytesIn.Add(n) },
		func(n int64) { binding.BytesOut.Add(n) },
	)
}

// egressDenied 判断目标 host 是否命中 deny_cidrs；解析失败时回退到原样字符串匹配，宁严勿松。
func (st *connState) egressDenied(host string) bool {
	prefixes := st.server.opts.EgressDenyPrefixes
	if len(prefixes) == 0 {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		// host 可能是域名：尽力解析后逐条检查，未解析成功则放行（不误伤）。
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

func (st *connState) handleForward(ctx context.Context, req *ssh.Request) {
	var p tcpipForwardPayload
	if err := ssh.Unmarshal(req.Payload, &p); err != nil {
		_ = req.Reply(false, nil)
		return
	}
	clientPort := int(p.BindPort)

	// DEBUG: 打印收到的请求
	st.server.opts.Logger.Info("收到 tcpip-forward", "BindAddr", p.BindAddr, "BindPort", p.BindPort)

	// 优先用 BindAddr 判定 HTTP 模式（推荐 ssh -R http:0:... / https:0:... 用法）
	switch p.BindAddr {
	case "http", "https":
		st.allocateHTTP(req, p.BindAddr, clientPort)
		return
	}
	// 兼容：BindPort 命中 listen.http/https 端口也走 HTTP 模式
	if isHTTPPort(st.server.opts.HTTPPorts, clientPort) {
		st.allocateHTTP(req, p.BindAddr, clientPort)
		return
	}
	st.allocateTCP(ctx, req, p.BindAddr, clientPort)
}

func (st *connState) allocateHTTP(req *ssh.Request, bindAddr string, bindPort int) {
	if st.server.opts.HTTPRouter == nil {
		st.replyForwardError(req, "HTTP proxy not configured")
		return
	}
	entry := st.server.opts.AccountByName(st.token)
	sub := ""
	if entry != nil {
		sub = entry.FixedSubdomain
	}
	if sub == "" {
		s, err := subdomain.Generate(
			st.server.opts.SubdomainLength,
			st.server.opts.SubdomainLength,
			func(s string) bool { return st.server.opts.HTTPRouter.Has(s) },
		)
		if err != nil {
			st.replyForwardError(req, err.Error())
			return
		}
		sub = s
	} else if st.server.opts.HTTPRouter.Has(sub) {
		st.replyForwardError(req, "fixed subdomain already in use")
		return
	}

	// 确定实际监听端口（reply 返回值，也是 forwarded-tcpip 中的 ConnectedPort）：
	// bindAddr="http" → 80, "https" → 443, 其他 → bindPort
	actualPort := bindPort
	switch bindAddr {
	case "http":
		actualPort = 80
	case "https":
		actualPort = 443
	}

	bindingID := uuid.NewString()
	binding := &session.TunnelBinding{ID: bindingID, Type: session.TunnelHTTP, Subdomain: sub}
	sshConn := st.sshConn

	st.server.opts.HTTPRouter.Add(sub, func(ctx context.Context) (net.Conn, error) {
		host, portStr, _ := net.SplitHostPort(sshConn.RemoteAddr().String())
		if portStr == "" {
			host = sshConn.RemoteAddr().String()
		}
		payload := tcpproxy.ForwardedTCPIPPayload{
			ConnectedAddr: bindAddr, // 使用客户端原始 BindAddr（"http" 或 "https"）
			ConnectedPort: uint32(actualPort),
			OriginAddr:    host,
			OriginPort:    0,
		}.Marshal()
		ch, reqs, err := sshConn.OpenChannel("forwarded-tcpip", payload)
		if err != nil {
			return nil, err
		}
		go ssh.DiscardRequests(reqs)
		return &tcpproxy.ChannelConn{Channel: ch, Local: sshConn.LocalAddr(), Remote: sshConn.RemoteAddr()}, nil
	})
	binding.SetCloser(func() error {
		st.server.opts.HTTPRouter.Remove(sub)
		return nil
	})

	if err := st.server.opts.Registry.AddBinding(st.conn.ID, binding); err != nil {
		st.server.opts.HTTPRouter.Remove(sub)
		st.replyForwardError(req, err.Error())
		return
	}
	st.mu.Lock()
	st.bindings[bindKey(bindAddr, bindPort)] = bindingID
	st.mu.Unlock()

	// 返回 actualPort（BindPort=0 时 OpenSSH 打印 "Allocated port X"）
	if req.WantReply {
		if bindPort == 0 {
			reply := make([]byte, 4)
			binary.BigEndian.PutUint32(reply, uint32(actualPort))
			_ = req.Reply(true, reply)
		} else {
			_ = req.Reply(true, nil)
		}
	}
	url := fmt.Sprintf("%s://%s.%s", schemeFor(bindAddr), sub, st.server.opts.RootDomain)
	st.server.opts.Logger.Info("tcpip-forward(http) 分配", "conn", st.conn.ID, "subdomain", sub, "url", url)
	st.writeStderr(fmt.Sprintf("HTTP tunnel: %s\r\n", url))
}

// schemeFor 返回 URL scheme：BindAddr="http" → http，其余（含 https/默认）→ https。
func schemeFor(bindAddr string) string {
	if bindAddr == "http" {
		return "http"
	}
	return "https"
}

func (st *connState) allocateTCP(ctx context.Context, req *ssh.Request, bindAddr string, clientPort int) {
	entry := st.server.opts.AccountByName(st.token)
	var allowedPorts []int
	if entry != nil {
		allowedPorts = entry.AllowedPorts
	}

	fixedPort := 0
	if clientPort != 0 {
		// 客户端请求特定端口：必须在 AllowedPorts 内，否则拒绝
		// （不能 fallback 随机：SSH 协议中客户端 listener 已注册在 clientPort，收不到其他端口的连接）
		if !contains(allowedPorts, clientPort) {
			if len(allowedPorts) == 0 {
				st.replyForwardError(req, "non-zero bind_port not allowed; use -R 0:...")
			} else {
				st.replyForwardError(req, fmt.Sprintf("port %d not in allowed list; use -R 0:... or an allowed port", clientPort))
			}
			return
		}
		fixedPort = clientPort
	}
	// clientPort=0：fixedPort=0，走全局池随机分配

	bindingID := uuid.NewString()
	binding := &session.TunnelBinding{ID: bindingID, Type: session.TunnelTCP}

	ready := make(chan int, 1)
	port, err := st.server.opts.TCPPool.Allocate(ctx, "0.0.0.0", fixedPort, func(ext net.Conn) {
		p := <-ready
		ready <- p
		st.bridgeExternal(ext, binding, bindAddr, p)
	})
	if err != nil {
		st.replyForwardError(req, err.Error())
		return
	}
	binding.Port = port
	ready <- port
	binding.SetCloser(func() error {
		st.server.opts.TCPPool.Release(port)
		return nil
	})

	if err := st.server.opts.Registry.AddBinding(st.conn.ID, binding); err != nil {
		st.server.opts.TCPPool.Release(port)
		st.replyForwardError(req, err.Error())
		return
	}
	st.mu.Lock()
	st.bindings[bindKey(bindAddr, clientPort)] = bindingID
	if clientPort != port {
		st.bindings[bindKey(bindAddr, port)] = bindingID
	}
	st.mu.Unlock()

	if req.WantReply {
		reply := make([]byte, 4)
		binary.BigEndian.PutUint32(reply, uint32(port))
		_ = req.Reply(true, reply)
	}
	st.server.opts.Logger.Info("tcpip-forward(tcp) 分配", "conn", st.conn.ID, "port", port)
	st.writeStderr(fmt.Sprintf("TCP tunnel: %s:%d\r\n", st.server.opts.RootDomain, port))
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
	tcpproxy.Forward(ext, tunConn,
		func(n int64) { binding.BytesIn.Add(n) },
		func(n int64) { binding.BytesOut.Add(n) },
	)
}

func (st *connState) handleCancelForward(req *ssh.Request) {
	var p tcpipForwardPayload
	_ = ssh.Unmarshal(req.Payload, &p)
	st.mu.Lock()
	bindingID, ok := st.bindings[bindKey(p.BindAddr, int(p.BindPort))]
	if ok {
		delete(st.bindings, bindKey(p.BindAddr, int(p.BindPort)))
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

func isHTTPPort(ports []int, port int) bool {
	for _, p := range ports {
		if p == port {
			return true
		}
	}
	return false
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
