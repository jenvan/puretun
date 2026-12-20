package config

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Config 是一次合成后的配置。用户等业务实体独立存储。
type Config struct {
	Listen                 Listen          `yaml:"listen"`
	DatabasePath           string          `yaml:"database_path"`
	HostKey                string          `yaml:"host_key"`
	AppSecretKey           string          `yaml:"app_secret_key" secret:"true"`
	LogLevel               string          `yaml:"log_level"`
	Domain                 Domain          `yaml:"domain"`
	TCPPool                TCPPool         `yaml:"tcp_pool" managed:"true"`
	TLS                    TLS             `yaml:"tls" managed:"true"`
	Session                SessionConfig   `yaml:"session" managed:"true"`
	RateLimit              RateLimit       `yaml:"ratelimit" managed:"true"`
	Egress                 EgressConfig    `yaml:"egress" managed:"true"`
	AccountDefaults        AccountDefaults `yaml:"account_defaults" managed:"true"`
	Web                    WebConfig       `yaml:"web" managed:"true"`
	Retention              Retention       `yaml:"retention" managed:"true"`
	Traffic                TrafficConfig   `yaml:"traffic" managed:"true"`
	Remote                 RemoteConfig    `yaml:"remote" managed:"true"`
	AssetsBaseURL          string          `yaml:"assets_base_url" managed:"true"`
	NotificationCredential string          `yaml:"notification_credential" managed:"true" secret:"true"`
}

type Listen struct {
	SSH         string `yaml:"ssh"`
	HTTP        string `yaml:"http"`
	HTTPS       string `yaml:"https"`
	AdminSocket string `yaml:"admin_socket"`
}

type Domain struct {
	Root            string `yaml:"root"`
	SubdomainLength int    `yaml:"subdomain_length" managed:"true"`
}

type TCPPool struct {
	Range        [2]int `yaml:"range"`
	WebOnlyRange [2]int `yaml:"web_only_range"` // Web-only 映射的内部逻辑端口区间，不创建公网监听
	Exclude      []int  `yaml:"exclude"`        // 自动分配时排除
}

type TLS struct {
	Certs []TLSCert `yaml:"certs"`
}

type TLSCert struct {
	Cert string `yaml:"cert"`
	Key  string `yaml:"key"`
}

type SessionConfig struct {
	DefaultDuration time.Duration `yaml:"default_duration"`
}

type RateLimit struct {
	Enabled     bool          `yaml:"enabled"`
	Window      time.Duration `yaml:"window"`
	MaxAttempts int           `yaml:"max_attempts"`
	BanDuration time.Duration `yaml:"ban_duration"`
}

// IsEnabled 返回频控是否开启；未设置 enabled 字段时默认为 true。
func (r RateLimit) IsEnabled() bool {
	return r.Enabled
}

// EgressConfig 控制 SSH 动态出站转发。
type EgressConfig struct {
	Enabled     bool          `yaml:"enabled"`
	DialTimeout time.Duration `yaml:"dial_timeout"`
	DenyCIDRs   []string      `yaml:"deny_cidrs"`
}

func (e EgressConfig) IsEnabled() bool { return e.Enabled }

// WebConfig 控制 Web 登录会话与一次性初始化令牌的有效期。
type WebConfig struct {
	// HomepageHosts 是允许展示官网首页的精确域名列表，逗号分隔；默认为 puretun.cn。
	HomepageHosts     string        `yaml:"homepage_hosts" managed:"true"`
	UnknownHostStatus int           `yaml:"unknown_host_status" managed:"true"`
	UnknownHostBody   string        `yaml:"unknown_host_body" managed:"true"`
	SessionTTL        time.Duration `yaml:"session_ttl"`
	TOTPSessionTTL    time.Duration `yaml:"totp_session_ttl"`
	ReauthTTL         time.Duration `yaml:"reauth_ttl"`
	SetupTokenTTL     time.Duration `yaml:"setup_token_ttl"`
	// GatewayTTL 是子域网关会话有效期；GatewayCodeTTL 是根域授权码一次性有效期。
	GatewayTTL     time.Duration `yaml:"gateway_ttl"`
	GatewayCodeTTL time.Duration `yaml:"gateway_code_ttl"`
}

// Retention 控制审计、连接历史与流量汇总的保留天数。
type Retention struct {
	AuditDays      int `yaml:"audit_days"`
	ConnectionDays int `yaml:"connection_days"`
	TrafficDays    int `yaml:"traffic_days"`
}

// RemoteConfig 控制浏览器远程会话的并发与空闲上限。
type RemoteConfig struct {
	MaxSessions int           `yaml:"max_sessions"`
	IdleTimeout time.Duration `yaml:"idle_timeout"`
}

// TrafficConfig 控制流量汇总周期。
type TrafficConfig struct {
	FlushInterval time.Duration `yaml:"flush_interval"`
}

type AccountDefaults struct {
	DefaultExpiry  time.Duration `yaml:"default_expiry"`  // 新建用户默认有效期；0=永不过期
	MaxConnections int           `yaml:"max_connections"` // 每用户并发 SSH 连接上限
	MaxMappings    int           `yaml:"max_mappings"`    // 每用户映射数量上限
	AllowTCP       bool          `yaml:"allow_tcp"`       // 新用户是否允许原生公网 TCP 暴露
}

// Defaults 返回底层代码默认值，不覆盖明确配置的零值。
func Defaults() Config {
	return Config{
		Listen:       Listen{SSH: ":42222", HTTP: ":80", HTTPS: ":443", AdminSocket: "/tmp/puretun.sock"},
		DatabasePath: "puretun.db", HostKey: "puretun_host_ed25519", LogLevel: "info",
		Domain:    Domain{Root: "tunnel.example.com", SubdomainLength: 7},
		TCPPool:   TCPPool{Range: [2]int{40000, 42222}, WebOnlyRange: [2]int{60000, 60999}},
		Session:   SessionConfig{DefaultDuration: 2 * time.Hour},
		RateLimit: RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: 5 * time.Minute},
		Egress: EgressConfig{
			DialTimeout: 10 * time.Second,
			DenyCIDRs: []string{
				"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
				"172.16.0.0/12", "192.168.0.0/16", "224.0.0.0/4", "240.0.0.0/4",
				"::/128", "::1/128", "fc00::/7", "fe80::/10", "ff00::/8",
			},
		},
		AccountDefaults: AccountDefaults{MaxConnections: 8, MaxMappings: 20, AllowTCP: true},
		Web: WebConfig{
			HomepageHosts:     "puretun.cn",
			UnknownHostStatus: 404,
			SessionTTL:        12 * time.Hour, TOTPSessionTTL: 30 * 24 * time.Hour, ReauthTTL: 5 * time.Minute, SetupTokenTTL: 30 * time.Minute,
			GatewayTTL: 30 * 24 * time.Hour, GatewayCodeTTL: time.Minute,
		},
		Retention: Retention{AuditDays: 90, ConnectionDays: 30, TrafficDays: 365},
		Traffic:   TrafficConfig{FlushInterval: time.Minute},
		Remote:    RemoteConfig{MaxSessions: 4, IdleTimeout: 30 * time.Minute},
	}
}

// ValidateInfrastructure 在打开数据库前校验不可由后台更改的配置。
func (c *Config) ValidateInfrastructure() error {
	for _, f := range []struct {
		key, value string
		optional   bool
	}{
		{"listen.ssh", c.Listen.SSH, false}, {"listen.http", c.Listen.HTTP, false}, {"listen.https", c.Listen.HTTPS, true},
	} {
		if f.value == "" && f.optional {
			continue
		}
		_, p, err := net.SplitHostPort(normalizeListen(f.value))
		n, perr := strconv.Atoi(p)
		if err != nil || perr != nil || n < 0 || n > 65535 {
			return fmt.Errorf("config: %s 不是合法监听地址", f.key)
		}
	}
	if strings.TrimSpace(c.DatabasePath) == "" || strings.TrimSpace(c.HostKey) == "" || strings.TrimSpace(c.Listen.AdminSocket) == "" {
		return errors.New("config: database_path、host_key、listen.admin_socket 不可为空")
	}
	root := strings.TrimSuffix(strings.ToLower(c.Domain.Root), ".")
	if len(root) > 253 || !strings.Contains(root, ".") {
		return errors.New("config: domain.root 必须是有效域名")
	}
	for _, label := range strings.Split(root, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return errors.New("config: domain.root 必须是有效域名")
		}
		for _, ch := range label {
			if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'z' || ch == '-') {
				return errors.New("config: domain.root 必须是有效域名")
			}
		}
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return errors.New("config: log_level 无效")
	}
	return nil
}

// Validate 校验合成结果，只报告字段名，不显示配置内容。
func (c *Config) Validate() error {
	if err := c.ValidateInfrastructure(); err != nil {
		return err
	}
	if c.Domain.SubdomainLength < 6 || c.Domain.SubdomainLength > 8 {
		return errors.New("config: domain.subdomain_length 需在 [6,8] 区间")
	}
	if c.TCPPool.Range[0] <= 0 || c.TCPPool.Range[1] < c.TCPPool.Range[0] || c.TCPPool.Range[1] > 65535 {
		return errors.New("config: tcp_pool.range 非法")
	}
	if c.TCPPool.WebOnlyRange[0] <= 0 || c.TCPPool.WebOnlyRange[1] < c.TCPPool.WebOnlyRange[0] || c.TCPPool.WebOnlyRange[1] > 65535 {
		return errors.New("config: tcp_pool.web_only_range 非法")
	}
	if c.TCPPool.WebOnlyRange[0] <= c.TCPPool.Range[1] && c.TCPPool.Range[0] <= c.TCPPool.WebOnlyRange[1] {
		return errors.New("config: tcp_pool.web_only_range 不能与 tcp_pool.range 重叠")
	}
	for _, addr := range []string{c.Listen.SSH, c.Listen.HTTP, c.Listen.HTTPS} {
		if p := ListenPort(addr); p != 0 && p >= c.TCPPool.WebOnlyRange[0] && p <= c.TCPPool.WebOnlyRange[1] {
			return errors.New("config: tcp_pool.web_only_range 不能包含监听端口")
		}
	}
	if c.AccountDefaults.MaxConnections < 1 || c.AccountDefaults.MaxMappings < 1 {
		return errors.New("config: account_defaults 的连接与映射配额必须大于零")
	}
	if c.Web.SessionTTL <= 0 || c.Web.TOTPSessionTTL <= 0 || c.Web.ReauthTTL <= 0 || c.Web.SetupTokenTTL <= 0 ||
		c.Web.GatewayTTL <= 0 || c.Web.GatewayCodeTTL <= 0 {
		return errors.New("config: web 的会话、再认证、初始化令牌与网关有效期必须大于零")
	}
	if _, err := normalizeHomepageHosts(c.Web.HomepageHosts); err != nil {
		return err
	}
	if c.Web.UnknownHostStatus < 400 || c.Web.UnknownHostStatus > 599 {
		return errors.New("config: web.unknown_host_status 必须是 400–599")
	}
	if len(c.Web.UnknownHostBody) > 4096 {
		return errors.New("config: web.unknown_host_body 不能超过 4096 字节")
	}
	if c.Retention.AuditDays < 1 || c.Retention.ConnectionDays < 1 || c.Retention.TrafficDays < 1 || c.Traffic.FlushInterval <= 0 {
		return errors.New("config: retention 与 traffic.flush_interval 必须大于零")
	}
	if c.Remote.MaxSessions < 1 || c.Remote.IdleTimeout <= 0 {
		return errors.New("config: remote.max_sessions 与 remote.idle_timeout 必须大于零")
	}
	for _, p := range c.TCPPool.Exclude {
		if p <= 0 || p > 65535 {
			return errors.New("config: tcp_pool.exclude 包含非法端口")
		}
	}
	if c.Session.DefaultDuration < 0 || c.AccountDefaults.DefaultExpiry < 0 {
		return errors.New("config: 连接时长和用户有效期不可为负")
	}
	if c.RateLimit.Window <= 0 || c.RateLimit.MaxAttempts <= 0 || c.RateLimit.BanDuration <= 0 {
		return errors.New("config: 频控参数必须大于零")
	}
	if c.Egress.DialTimeout <= 0 {
		return errors.New("config: egress.dial_timeout 必须大于零")
	}
	for _, cidr := range c.Egress.DenyCIDRs {
		if _, err := netip.ParsePrefix(cidr); err != nil {
			return errors.New("config: egress.deny_cidrs 包含非法网段")
		}
	}
	for _, cert := range c.TLS.Certs {
		if strings.TrimSpace(cert.Cert) == "" || strings.TrimSpace(cert.Key) == "" {
			return errors.New("config: tls.certs 必须同时配置证书和私钥路径")
		}
	}
	if c.AssetsBaseURL != "" {
		u, err := url.Parse(c.AssetsBaseURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return errors.New("config: assets_base_url 必须为不含凭据、查询或片段的 HTTPS URL")
		}
	}
	return nil
}

// HomepageHostsList 返回规范化后的官网首页域名列表。
func (c Config) HomepageHostsList() []string {
	hosts, _ := normalizeHomepageHosts(c.Web.HomepageHosts)
	return hosts
}

func normalizeHomepageHosts(raw string) ([]string, error) {
	out := make([]string, 0, 4)
	seen := make(map[string]struct{})
	for _, part := range strings.Split(raw, ",") {
		host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(part)), ".")
		if host == "" {
			continue
		}
		if !validHomepageHost(host) {
			return nil, errors.New("config: web.homepage_hosts 包含非法域名")
		}
		if _, exists := seen[host]; exists {
			continue
		}
		seen[host] = struct{}{}
		out = append(out, host)
	}
	if len(out) == 0 {
		return nil, errors.New("config: web.homepage_hosts 至少配置一个域名")
	}
	return out, nil
}

func validHomepageHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	return true
}

// UnknownHostResponse 返回未配置域名/未匹配子域名的状态和文本内容。
// 空内容保持兼容回退：404 使用 404 page not found，其他状态使用标准状态文本。
func (c Config) UnknownHostResponse() (int, string) {
	status := c.Web.UnknownHostStatus
	if status < 400 || status > 599 {
		status = 404
	}
	body := c.Web.UnknownHostBody
	if body == "" {
		switch {
		case status == 404:
			body = "404 page not found"
		default:
			body = http.StatusText(status)
		}
	}
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return status, body
}

// HTTPModePorts 返回 listen.http 与 listen.https 解析出的端口集合（去掉 0）。
func (c *Config) HTTPModePorts() []int {
	out := make([]int, 0, 2)
	for _, addr := range []string{c.Listen.HTTP, c.Listen.HTTPS} {
		if p := ListenPort(addr); p != 0 {
			out = append(out, p)
		}
	}
	return out
}

// DenyPrefixes 解析 egress.deny_cidrs 为 netip.Prefix 集合，供出站拨号前拦截。
// 空列表返回空集（不限制）。校验已在 Validate 完成，此处忽略解析错误。
func (c *Config) DenyPrefixes() []netip.Prefix {
	out := make([]netip.Prefix, 0, len(c.Egress.DenyCIDRs))
	for _, cidr := range c.Egress.DenyCIDRs {
		if p, err := netip.ParsePrefix(cidr); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// ListenPort 返回已规范化监听地址的端口。
func ListenPort(addr string) int {
	if addr == "" {
		return 0
	}
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	p, err := strconv.Atoi(portStr)
	if err != nil {
		return 0
	}
	return p
}

// normalizeListen 把纯数字端口 "3222" 补全为 ":3222"，已含冒号或 host:port 格式原样返回。
func normalizeListen(addr string) string {
	if addr == "" || strings.ContainsAny(addr, ":[") {
		return addr
	}
	if _, err := strconv.Atoi(addr); err == nil {
		return ":" + addr
	}
	return addr
}
