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

// Options 汇总 sshd 启动需要的依赖。
type Options struct {
	Listen          string
	HostKey         ssh.Signer
	RootDomain      string
	SubdomainLength int
	HTTPSEnabled    bool
	DefaultTTL      func() time.Duration
	Registry        *session.Registry
	Limiter         *ratelimit.Limiter

	// PasswordAuth 校验用户名口令；KeyAuth 按 SHA256 指纹校验账号公钥认证。
	PasswordAuth func(username, password string) *model.User
	KeyAuth      func(username, fingerprint string) *model.User
	// MappingKeyAuth 校验映射级访问公钥；返回的映射决定该会话可访问的唯一映射。
	MappingKeyAuth func(username, fingerprint string) *model.Mapping
	// UserByUsername 在已认证后按用户名取用户（不校验密码）。
	UserByUsername func(username string) *model.User
	// MaxConnections 返回用户有效的并发连接配额。
	MaxConnections func(user model.User) int
	// AllowTCP 返回用户是否允许原生公网 TCP 暴露。
	AllowTCP func(user model.User) bool
	// AllowEgress 返回用户是否允许 ssh -D 出站代理（需与全局开关同时开启）。
	AllowEgress func(user model.User) bool
	// Mapping 按 ID 取持久映射；不存在时返回错误。
	Mapping func(id string) (*model.Mapping, error)

	TCPPool    *tcpproxy.Pool
	HTTPRouter *httpproxy.Router
	Logger     *slog.Logger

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
	if opts.Registry == nil || opts.Limiter == nil || opts.PasswordAuth == nil || opts.KeyAuth == nil ||
		opts.UserByUsername == nil || opts.MaxConnections == nil || opts.AllowTCP == nil || opts.AllowEgress == nil ||
		opts.Mapping == nil || opts.DefaultTTL == nil {
		return nil, errors.New("sshd: Registry / Limiter / 认证与用户查询 / Mapping / DefaultTTL 必填")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	srv := &Server{opts: opts}
	srv.cfg = &ssh.ServerConfig{
		PublicKeyCallback: srv.publicKeyCallback,
		PasswordCallback:  srv.passwordCallback,
		ServerVersion:     "SSH-2.0-PureTun",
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

// authorize 执行频控与用户名格式检查，返回来源 IP。
func (s *Server) authorize(meta ssh.ConnMetadata) (string, error) {
	ip := remoteIP(meta.RemoteAddr())
	if !s.opts.Limiter.Allow(ip) {
		s.opts.Logger.Warn("鉴权频控拒绝", "ip", ip)
		return ip, errors.New("rate limited")
	}
	if meta.User() == "" {
		return ip, errors.New("用户名不能为空")
	}
	return ip, nil
}

func (s *Server) permissions(username, method, mappingID, mappingFingerprint string) *ssh.Permissions {
	extensions := map[string]string{
		"puretun-username": username,
		"puretun-method":   method,
	}
	if mappingID != "" {
		extensions["puretun-mapping-id"] = mappingID
		extensions["puretun-mapping-fingerprint"] = mappingFingerprint
	}
	return &ssh.Permissions{Extensions: extensions}
}

// passwordCallback 校验用户名与口令认证。
func (s *Server) passwordCallback(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
	ip, err := s.authorize(meta)
	if err != nil {
		return nil, err
	}
	username := meta.User()
	entry := s.opts.PasswordAuth(username, string(password))
	if entry == nil || !entry.IsEnabled() {
		s.opts.Logger.Info("口令认证失败", "ip", ip, "username", username)
		return nil, errors.New("authentication failed")
	}
	return s.permissions(username, "password", "", ""), nil
}

// publicKeyCallback 校验用户具名公钥；指纹未登记时通知客户端换用其他凭据。
func (s *Server) publicKeyCallback(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	ip, err := s.authorize(meta)
	if err != nil {
		return nil, err
	}
	username := meta.User()
	fingerprint := ssh.FingerprintSHA256(key)
	entry := s.opts.KeyAuth(username, fingerprint)
	if entry != nil && entry.IsEnabled() {
		s.opts.Logger.Info("公钥认证通过", "ip", ip, "username", username, "fingerprint", fingerprint)
		return s.permissions(username, "publickey", "", ""), nil
	}
	if s.opts.MappingKeyAuth != nil {
		if m := s.opts.MappingKeyAuth(username, fingerprint); m != nil && m.Username == username {
			s.opts.Logger.Info("映射访问公钥认证通过", "ip", ip, "username", username, "mapping", m.ID)
			return s.permissions(username, "mapping-key", m.ID, fingerprint), nil
		}
	}
	s.opts.Logger.Info("公钥认证失败", "ip", ip, "username", username, "fingerprint", fingerprint)
	return nil, errors.New("authentication failed")
}

func remoteIP(addr net.Addr) string {
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}
