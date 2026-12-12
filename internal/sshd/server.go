package sshd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/jenvan/puretun/internal/model"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	tcpproxy "github.com/jenvan/puretun/internal/proxy/tcp"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/util/ratelimit"
	"golang.org/x/crypto/ssh"
)

// HandshakeTimeout 控制 SSH 握手最长允许时间，防握手阶段连接耗尽。
const HandshakeTimeout = 10 * time.Second

// AccountAuth 认证阶段：校验 account + password（不允许空密码）。
type AccountAuth func(account, password string) *model.User

// AccountByName 认证后查配置：仅按 account 名查，不校验密码。
type AccountByName func(account string) *model.User

// Options 汇总 sshd 启动需要的依赖。
type Options struct {
	Listen          string
	HostKey         ssh.Signer
	HTTPPorts       []int
	RootDomain      string
	SubdomainLength int
	DefaultTTL      func() time.Duration
	Registry        *session.Registry
	Limiter         *ratelimit.Limiter
	AccountAuth     AccountAuth
	AccountByName   AccountByName
	TCPPool         *tcpproxy.Pool
	HTTPRouter      *httpproxy.Router
	Logger          *slog.Logger

	// Egress 出站代理（ssh -D / direct-tcpip）相关配置。
	EgressEnabled      bool
	EgressDialTimeout  time.Duration
	EgressDenyPrefixes []netip.Prefix
}

// Server 维护 sshd 监听器与运行时状态。
type Server struct {
	opts     Options
	listener net.Listener
	cfg      *ssh.ServerConfig

	mu     sync.Mutex
	closed bool
}

// NewServer 构造但不启动；调用 Start 进入接受循环。
func NewServer(opts Options) (*Server, error) {
	if opts.HostKey == nil {
		return nil, errors.New("sshd: HostKey 必填")
	}
	if opts.Registry == nil || opts.Limiter == nil || opts.AccountAuth == nil || opts.AccountByName == nil || opts.DefaultTTL == nil {
		return nil, errors.New("sshd: Registry / Limiter / AccountAuth / AccountByName / DefaultTTL 必填")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	srv := &Server{opts: opts}
	srv.cfg = &ssh.ServerConfig{
		// 强制走 password 阶段
		PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
			return nil, errors.New("sshd: 不支持公钥认证")
		},
		PasswordCallback: srv.passwordCallback,
		ServerVersion:    "SSH-2.0-PureTun",
	}
	srv.cfg.AddHostKey(opts.HostKey)
	return srv, nil
}

// Start 监听并阻塞接收新连接，直到 ctx 取消或 listener 关闭。
func (s *Server) Start(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.opts.Listen)
	if err != nil {
		return fmt.Errorf("sshd: 监听 %s 失败: %w", s.opts.Listen, err)
	}
	return s.Serve(ctx, ln)
}

// Serve 接收已经成功绑定的监听器，由启动事务统一预留端口。
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ln.Close()
	}
	s.listener = ln
	s.mu.Unlock()
	s.opts.Logger.Info("sshd 启动", "listen", ln.Addr().String())
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { _ = s.Close() })
	defer stop()

	for {
		nConn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return nil
			}
			return fmt.Errorf("sshd: accept 失败: %w", err)
		}
		go s.handleConn(ctx, nConn)
	}
}

// Close 关闭监听器，停止接受新连接；正在处理的连接由各自 goroutine 收尾。
func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.listener != nil {
		return s.listener.Close()
	}
	return nil
}

// passwordCallback 校验 account（username）和 token（password）。
func (s *Server) passwordCallback(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
	ip := remoteIP(meta.RemoteAddr())
	if !s.opts.Limiter.Allow(ip) {
		s.opts.Logger.Warn("鉴权频控拒绝", "ip", ip)
		return nil, errors.New("rate limited")
	}
	account := meta.User()
	if account == "" {
		return nil, errors.New("account 不能为空")
	}
	entry := s.opts.AccountAuth(account, string(password))
	if entry == nil || !entry.IsEnabled() {
		s.opts.Logger.Info("鉴权失败", "ip", ip, "account", account)
		return nil, errors.New("authentication failed")
	}
	if _, exists := s.opts.Registry.LookupByToken(account); exists {
		s.opts.Logger.Info("account 已在线", "ip", ip, "account", account)
		return nil, errors.New("account already connected")
	}
	return &ssh.Permissions{
		Extensions: map[string]string{
			"puretun-account":  account,
			"puretun-duration": entry.Duration.String(),
		},
	}, nil
}

func remoteIP(addr net.Addr) string {
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}
