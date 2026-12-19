package cmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jenvan/puretun/internal/admin"
	"github.com/jenvan/puretun/internal/api"
	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/database"
	hostgateway "github.com/jenvan/puretun/internal/gateway"
	"github.com/jenvan/puretun/internal/model"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	tcpproxy "github.com/jenvan/puretun/internal/proxy/tcp"
	"github.com/jenvan/puretun/internal/remote"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/sshd"
	"github.com/jenvan/puretun/internal/util/ratelimit"
	"github.com/jenvan/puretun/internal/web"
	"github.com/spf13/cobra"
)

var (
	configPath string
	webDevURL  string
	webDir     string
)

var serveCmd = &cobra.Command{Use: "serve", Short: "启动 PureTun 服务端", Args: cobra.NoArgs, RunE: runServe}

func startup(path string) (config.Layer, error) {
	wd, err := os.Getwd()
	if err != nil {
		return config.Layer{}, err
	}
	base, err := config.Load(defaultConfig, wd, path, os.LookupEnv)
	if err != nil {
		return config.Layer{}, err
	}
	// 启动基础设施在尝试打开数据库之前校验。业务值由 service 合成后验证。
	if err = base.Config.ValidateInfrastructure(); err != nil {
		return config.Layer{}, err
	}
	if _, err = auth.NewSealer(base.Config.AppSecretKey); err != nil {
		return config.Layer{}, err
	}
	return base, nil
}

func runServe(cmd *cobra.Command, _ []string) error {
	base, err := startup(configPath)
	if err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := applyPendingRestore(ctx, base); err != nil {
		return err
	}
	db, err := database.Open(ctx, base.Config.DatabasePath)
	if err != nil {
		return err
	}
	defer db.Close()
	svc, err := service.New(ctx, db.DB, base)
	if err != nil {
		return err
	}
	registry := session.NewRegistry()
	svc.SetRuntime(registry)
	var listeners []net.Listener
	var runners []func() error
	var limiter *ratelimit.Limiter
	defer func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
		if limiter != nil {
			limiter.Close()
		}
	}()
	err = svc.Start(ctx, func(cfg config.Config) error {
		logger := buildLogger(cfg.LogLevel)
		signer, err := sshd.LoadOrCreateHostKey(cfg.HostKey)
		if err != nil {
			return err
		}
		registry.SetLogicalRange(cfg.TCPPool.WebOnlyRange[0], cfg.TCPPool.WebOnlyRange[1])
		limiter = ratelimit.New(ratelimit.Config{Enabled: cfg.RateLimit.IsEnabled(), Window: cfg.RateLimit.Window, MaxAttempts: cfg.RateLimit.MaxAttempts, BanDuration: cfg.RateLimit.BanDuration})
		certConfigs := make([]httpproxy.CertConfig, len(cfg.TLS.Certs))
		for i, c := range cfg.TLS.Certs {
			certConfigs[i] = httpproxy.CertConfig{Cert: c.Cert, Key: c.Key}
		}
		certMgr, err := httpproxy.NewCertManager(certConfigs)
		if err != nil {
			return err
		}
		if uploaded, loadErr := svc.UploadedCertificates(ctx); loadErr != nil {
			return loadErr
		} else if len(uploaded) > 0 {
			if err := certMgr.ReloadAll(certConfigs, uploaded); err != nil {
				return err
			}
		}
		httpPorts := cfg.HTTPModePorts()
		router := httpproxy.NewRouter()
		ssh, err := sshd.NewServer(sshd.Options{
			Listen: cfg.Listen.SSH, HostKey: signer, RootDomain: cfg.Domain.Root, SubdomainLength: cfg.Domain.SubdomainLength,
			HTTPSEnabled: cfg.Listen.HTTPS != "",
			DefaultTTL:   svc.DefaultSessionDuration, Registry: registry, Limiter: limiter,
			PasswordAuth: func(name, password string) *model.User { return svc.Authenticate(ctx, name, password) },
			KeyAuth:      func(name, fingerprint string) *model.User { return svc.AuthenticateKey(ctx, name, fingerprint) },
			MappingKeyAuth: func(name, fingerprint string) *model.Mapping {
				return svc.AuthenticateMappingKey(ctx, name, fingerprint)
			},
			UserByUsername: func(name string) *model.User { return svc.ActiveUser(ctx, name) },
			MaxConnections: svc.MaxConnections,
			AllowTCP:       svc.AllowTCP,
			AllowEgress:    svc.AllowEgress,
			Mapping: func(id string) (*model.Mapping, error) {
				m, err := svc.Mapping(ctx, id, "")
				if err != nil {
					return nil, err
				}
				return &m, nil
			},
			TCPPool:    tcpproxy.New(cfg.TCPPool.Range[0], cfg.TCPPool.Range[1], append(append(append([]int(nil), httpPorts...), config.ListenPort(cfg.Listen.SSH)), cfg.TCPPool.Exclude...)),
			HTTPRouter: router, Logger: logger, EgressEnabled: cfg.Egress.IsEnabled(), EgressDialTimeout: cfg.Egress.DialTimeout, EgressDenyPrefixes: cfg.DenyPrefixes(),
		})
		if err != nil {
			return err
		}
		add := func(ln net.Listener, run func() error) {
			listeners = append(listeners, ln)
			runners = append(runners, run)
		}
		webSrc, err := web.New(web.Options{DevURL: webDevURL, Dir: webDir, WorkDir: wd, Logger: logger})
		if err != nil {
			return err
		}
		remoteMgr := remote.New(svc, logger)
		apiHandler := api.NewHandler(api.Deps{
			Service: svc, Web: webSrc, Logger: logger,
			Registry: registry, CertMgr: certMgr, CertConf: func() []httpproxy.CertConfig { return certConfigs },
			SSHLimiter: limiter, Version: Version, BuildTime: BuildTime, Remote: remoteMgr,
		})
		privacy := hostgateway.NewPrivacy(hostgateway.PrivacyDeps{
			Service: svc, Root: cfg.Domain.Root, Logger: logger, Next: router,
			UnknownHost: svc.UnknownHostResponse,
		})
		rootHandler := hostgateway.New(cfg.Domain.Root, apiHandler, withManifestToken(webSrc, svc), privacy)
		rootHandler.SetRootHosts(svc.HomepageHosts)
		rootHandler.SetUnknownHost(svc.UnknownHostResponse)
		ln, err := net.Listen("tcp", cfg.Listen.SSH)
		if err != nil {
			return fmt.Errorf("启动 SSH: %w", err)
		}
		add(ln, func() error { return ssh.Serve(ctx, ln) })
		unix := admin.NewServer(cfg.Listen.AdminSocket, admin.NewHandler(admin.Deps{Registry: registry, Service: svc, CertMgr: certMgr, CertConf: func() []httpproxy.CertConfig { return certConfigs }, SSHLimiter: limiter}))
		socket, err := unix.Listen()
		if err != nil {
			return err
		}
		add(socket, func() error { return unix.Serve(ctx, socket) })
		plain, err := net.Listen("tcp", cfg.Listen.HTTP)
		if err != nil {
			return fmt.Errorf("启动 HTTP: %w", err)
		}
		add(plain, func() error { return serveHTTP(ctx, plain, rootHandler) })
		if cfg.Listen.HTTPS != "" {
			secure, err := tlsListen(cfg.Listen.HTTPS, certMgr)
			if err != nil {
				return fmt.Errorf("启动 HTTPS: %w", err)
			}
			add(secure, func() error { return serveHTTP(ctx, secure, rootHandler) })
		}
		return nil
	})
	if err != nil {
		return err
	}
	registry.SetCloseHook(svc.RecordConnectionClosed)
	go svc.RunTraffic(ctx)
	go svc.RunMaintenance(ctx)
	if token, created, tokenErr := svc.EnsureSetupToken(ctx); tokenErr != nil {
		return tokenErr
	} else if created {
		fmt.Fprintf(os.Stderr, "[初始化] 首次管理员令牌（一次性，%s 内有效）：%s\n[初始化] 打开 http://%s/setup 完成创建；也可稍后运行 puretun setup-token 重新签发。\n",
			base.Config.Web.SetupTokenTTL, token, base.Config.Domain.Root)
	}
	for _, ln := range listeners {
		fmt.Printf("[serve] %s %s\n", ln.Addr().Network(), ln.Addr())
	}
	errCh := make(chan error, len(runners))
	var wg sync.WaitGroup
	for _, run := range runners {
		wg.Go(func() { errCh <- run() })
	}
	defer func() { cancel(); wg.Wait() }()
	select {
	case err = <-errCh:
		return err
	case <-ctx.Done():
		return nil
	}
}

func serveHTTP(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func init() {
	serveCmd.Flags().StringVarP(&configPath, "config", "c", "", "显式配置文件（默认工作目录 config.yaml，可缺省）")
	serveCmd.Flags().StringVar(&webDevURL, "web-dev", "", "开发代理 URL；不带值时为 http://127.0.0.1:5173")
	serveCmd.Flags().Lookup("web-dev").NoOptDefVal = "http://127.0.0.1:5173"
	serveCmd.Flags().StringVar(&webDir, "web-dir", "", "前端静态目录（需包含 index.html）")
}
