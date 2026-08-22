package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/jenvan/puretun/internal/admin"
	"github.com/jenvan/puretun/internal/config"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	tcpproxy "github.com/jenvan/puretun/internal/proxy/tcp"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/sshd"
	"github.com/jenvan/puretun/internal/util/ratelimit"
	"github.com/spf13/cobra"
)

var (
	configPath string
	flagOver   config.Override
	logLevel   string
	flagSocket string
)

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "启动 PureTun 服务端",
	RunE:  runServe,
}

func runServe(_ *cobra.Command, _ []string) error {
	configPath = resolveConfigPath(configPath)
	cfg, err := config.Load(configPath, flagOver)
	if err != nil {
		return err
	}
	logger := buildLogger(logLevel)

	signer, err := sshd.LoadOrCreateHostKey(cfg.HostKey)
	if err != nil {
		return err
	}

	registry := session.NewRegistry()
	limiter := ratelimit.New(ratelimit.Config{
		Enabled:     cfg.RateLimit.IsEnabled(),
		Window:      cfg.RateLimit.Window,
		MaxAttempts: cfg.RateLimit.MaxAttempts,
		BanDuration: cfg.RateLimit.BanDuration,
	})
	defer limiter.Close()

	var cfgMu sync.RWMutex

	// auth：认证阶段，必须校验密码（不允许空密码）
	auth := func(account, password string) *config.AccountEntry {
		if password == "" {
			return nil
		}
		cfgMu.RLock()
		defer cfgMu.RUnlock()
		if len(cfg.Accounts) == 0 {
			return &config.AccountEntry{Account: account}
		}
		for i := range cfg.Accounts {
			t := &cfg.Accounts[i]
			if t.Account == account && t.IsEnabled() && !t.IsExpired() && t.ValueHash == TokenHash(password) {
				return t
			}
		}
		return nil
	}

	// byName：认证后按名查配置（不再校验密码）
	byName := func(account string) *config.AccountEntry {
		cfgMu.RLock()
		defer cfgMu.RUnlock()
		if len(cfg.Accounts) == 0 {
			return &config.AccountEntry{Account: account}
		}
		for i := range cfg.Accounts {
			t := &cfg.Accounts[i]
			if t.Account == account && t.IsEnabled() && !t.IsExpired() {
				return t
			}
		}
		return nil
	}

	// 构造 CertManager（证书列表为空时仍创建，便于热加载）
	certConfigs := make([]httpproxy.CertConfig, len(cfg.TLS.Certs))
	for i, c := range cfg.TLS.Certs {
		certConfigs[i] = httpproxy.CertConfig{Cert: c.Cert, Key: c.Key}
	}
	certMgr, err := httpproxy.NewCertManager(certConfigs)
	if err != nil {
		return err
	}

	httpPorts := cfg.HTTPModePorts()
	router := httpproxy.NewRouter()
	server, err := sshd.NewServer(sshd.Options{
		Listen:          cfg.Listen.SSH,
		HostKey:         signer,
		HTTPPorts:       httpPorts,
		RootDomain:      cfg.Domain.Root,
		SubdomainLength: cfg.Domain.SubdomainLength,
		DefaultTTL:      cfg.Session.DefaultDuration,
		Registry:        registry,
		Limiter:         limiter,
		AccountAuth:     auth,
		AccountByName:   byName,
		TCPPool:         tcpproxy.New(cfg.TCPPool.Range[0], cfg.TCPPool.Range[1], mergeExclude(httpPorts, cfg.TCPPool.Exclude)),
		HTTPRouter:      router,
		Logger:          logger,

		EgressEnabled:      cfg.Egress.IsEnabled(),
		EgressDialTimeout:  cfg.Egress.DialTimeout,
		EgressDenyPrefixes: cfg.DenyPrefixes(),
	})
	if err != nil {
		return err
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	startHTTP(ctx, cfg.Listen.HTTP, router, logger)
	startHTTPS(ctx, cfg.Listen.HTTPS, certMgr, router, logger)
	if flagSocket != "" {
		cfg.Listen.AdminSocket = flagSocket
	}
	startAdmin(ctx, cfg, registry, certMgr, &cfgMu, logger)

	fmt.Printf("[serve] sshd=%s http=%s https=%s root=%s\n",
		cfg.Listen.SSH, cfg.Listen.HTTP, cfg.Listen.HTTPS, cfg.Domain.Root)
	return server.Start(ctx)
}

func startHTTP(ctx context.Context, addr string, h http.Handler, logger *slog.Logger) {
	if addr == "" {
		return
	}
	srv := &http.Server{Addr: addr, Handler: h}
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http", "err", err)
		}
	}()
	go func() { <-ctx.Done(); _ = srv.Shutdown(context.Background()) }()
	logger.Info("http 启动", "addr", addr)
}

func startHTTPS(ctx context.Context, addr string, certMgr *httpproxy.CertManager, h http.Handler, logger *slog.Logger) {
	if addr == "" {
		return
	}
	ln, err := tlsListen(addr, certMgr)
	if err != nil {
		logger.Warn("https 监听失败", "addr", addr, "err", err)
		return
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	go func() { <-ctx.Done(); _ = srv.Shutdown(context.Background()) }()
	logger.Info("https 启动", "addr", addr)
}

func startAdmin(ctx context.Context, cfg *config.Config, reg *session.Registry,
	certMgr *httpproxy.CertManager, cfgMu *sync.RWMutex, logger *slog.Logger) {
	deps := admin.Deps{
		Registry:   reg,
		ConfigPath: configPath,
		GetConfig: func() *config.Config {
			cfgMu.RLock()
			defer cfgMu.RUnlock()
			cp := *cfg
			return &cp
		},
		SaveConfig: func(c *config.Config) error {
			if err := config.Save(configPath, c); err != nil {
				return err
			}
			cfgMu.Lock()
			*cfg = *c
			cfgMu.Unlock()
			return nil
		},
		CertMgr: certMgr,
		CertConf: func() []httpproxy.CertConfig {
			cfgMu.RLock()
			defer cfgMu.RUnlock()
			out := make([]httpproxy.CertConfig, len(cfg.TLS.Certs))
			for i, c := range cfg.TLS.Certs {
				out[i] = httpproxy.CertConfig{Cert: c.Cert, Key: c.Key}
			}
			return out
		},
	}
	srv := admin.NewServer(cfg.Listen.AdminSocket, admin.NewHandler(deps))
	go func() {
		if err := srv.Start(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("admin socket", "err", err)
		}
	}()
	logger.Info("admin socket 启动", "path", cfg.Listen.AdminSocket)
}

func init() {
	serveCmd.Flags().StringVarP(&configPath, "config", "c", "", "配置文件路径（默认：二进制目录/puretun.yaml，回退 /tmp/puretun.yaml）")
	serveCmd.Flags().StringVar(&flagOver.SSHListen, "ssh-listen", "", "SSH 监听（覆盖 listen.ssh）")
	serveCmd.Flags().StringVar(&flagOver.HTTPListen, "http-listen", "", "HTTP 监听（覆盖 listen.http）")
	serveCmd.Flags().StringVar(&flagOver.HTTPSListen, "https-listen", "", "HTTPS 监听（覆盖 listen.https）")
	serveCmd.Flags().IntVar(&flagOver.TCPPortMin, "tcp-port-min", 0, "TCP 端口池下限")
	serveCmd.Flags().IntVar(&flagOver.TCPPortMax, "tcp-port-max", 0, "TCP 端口池上限")
	serveCmd.Flags().StringVar(&flagOver.RootDomain, "root-domain", "", "根域名（覆盖 domain.root）")
	serveCmd.Flags().StringVar(&logLevel, "log-level", "info", "日志级别 (debug|info|warn|error)")
	serveCmd.Flags().StringVar(&flagSocket, "admin-socket", "", "admin Unix socket 路径（覆盖 listen.admin_socket）")
}

// mergeExclude 合并 listen.http / listen.https 端口与 tcp_pool.exclude，去重。
// TCP 自动分配会跳过该集合；token FixedPort 仍可显式落入。
func mergeExclude(httpPorts, extra []int) []int {
	seen := map[int]struct{}{}
	out := make([]int, 0, len(httpPorts)+len(extra))
	add := func(p int) {
		if p <= 0 {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	for _, p := range httpPorts {
		add(p)
	}
	for _, p := range extra {
		add(p)
	}
	return out
}

// resolveConfigPath 解析配置文件路径：
//   - 显式指定（flag 非空）→ 原样返回；
//   - 未指定 → 二进制所在目录的 puretun.yaml（存在则用）；否则 /tmp/puretun.yaml。
func resolveConfigPath(path string) string {
	if path != "" {
		return path
	}
	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), "puretun.yaml")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return "/tmp/puretun.yaml"
}
