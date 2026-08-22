package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Config 是 YAML 配置文件的根结构。所有字段均允许 YAML 缺省，
// 缺省时由 ApplyDefaults 填入默认值，CLI flag 会在最后一步覆盖关键监听字段。
type Config struct {
	Listen          Listen          `yaml:"listen"`
	HostKey         string          `yaml:"host_key"`
	Domain          Domain          `yaml:"domain"`
	TCPPool         TCPPool         `yaml:"tcp_pool"`
	TLS             TLS             `yaml:"tls"`
	Session         SessionConfig   `yaml:"session"`
	RateLimit       RateLimit       `yaml:"ratelimit"`
	Egress          EgressConfig    `yaml:"egress"`
	Admin           Admin           `yaml:"admin"`
	AccountDefaults AccountDefaults `yaml:"account_defaults"`
	Accounts        []AccountEntry  `yaml:"accounts"`
}

type Listen struct {
	SSH         string `yaml:"ssh"`
	HTTP        string `yaml:"http"`
	HTTPS       string `yaml:"https"`
	AdminSocket string `yaml:"admin_socket"`
}

type Domain struct {
	Root            string `yaml:"root"`
	SubdomainLength int    `yaml:"subdomain_length"`
}

type TCPPool struct {
	Range   [2]int `yaml:"range"`
	Exclude []int  `yaml:"exclude"` // 自动分配时排除；token FixedPort 仍可显式落入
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
	Enabled     *bool         `yaml:"enabled"` // nil = 默认开启
	Window      time.Duration `yaml:"window"`
	MaxAttempts int           `yaml:"max_attempts"`
	BanDuration time.Duration `yaml:"ban_duration"`
}

// IsEnabled 返回频控是否开启；未设置 enabled 字段时默认为 true。
func (r RateLimit) IsEnabled() bool {
	return r.Enabled == nil || *r.Enabled
}

// EgressConfig 控制 SSH 动态转发（ssh -D / SOCKS）出站代理能力。
// Enabled 为 nil 时视为 true（默认开启）。
type EgressConfig struct {
	Enabled     *bool         `yaml:"enabled"`
	DialTimeout time.Duration `yaml:"dial_timeout"` // 出站拨号超时；0 = 默认 10s
	DenyCIDRs   []string      `yaml:"deny_cidrs"`   // 拒绝访问的目标 CIDR；空 = 不限制
}

type Admin struct {
	HTTPEnabled    bool     `yaml:"http_enabled"`
	HTTPListen     string   `yaml:"http_listen"`
	AdminTokenHash string   `yaml:"admin_token_hash"`
	IPAllowlist    []string `yaml:"ip_allowlist"`
}

type AccountDefaults struct {
	DefaultExpiry time.Duration `yaml:"default_expiry"` // 新增账号默认有效期；0=永不过期
}

// AccountEntry 描述单个 token 的落盘形式：value_hash 用 sha256，明文不入磁盘。
type AccountEntry struct {
	Account        string        `yaml:"account"`    // SSH 登录用户名（唯一）
	ValueHash      string        `yaml:"value_hash"` // sha256(明文 token) hex
	Enabled        *bool         `yaml:"enabled"`
	Duration       time.Duration `yaml:"duration"`
	FixedSubdomain string        `yaml:"fixed_subdomain"`
	AllowedPorts   []int         `yaml:"allowed_ports"` // 允许客户端使用的端口列表；空 = 全池可用
	Expiry         time.Duration `yaml:"expiry"`        // 账号有效期；0=永不过期（连接时校验 CreatedAt + Expiry）
	Note           string        `yaml:"note"`
	CreatedAt      time.Time     `yaml:"created_at"`
}

// IsEnabled 返回 token 是否启用；未设置 enabled 字段时默认为 true。
func (t AccountEntry) IsEnabled() bool {
	return t.Enabled == nil || *t.Enabled
}

// IsEnabled 返回出站代理是否开启；未设置 enabled 字段时默认为 true。
func (e EgressConfig) IsEnabled() bool {
	return e.Enabled == nil || *e.Enabled
}

// IsExpired 根据 CreatedAt + Expiry 判断账号是否已过期；Expiry=0 表示永不过期。
func (t AccountEntry) IsExpired() bool {
	if t.Expiry == 0 {
		return false
	}
	return time.Since(t.CreatedAt) > t.Expiry
}

// Override 是 CLI flag 的覆盖位；非零值生效。
type Override struct {
	SSHListen   string
	HTTPListen  string
	HTTPSListen string
	TCPPortMin  int
	TCPPortMax  int
	RootDomain  string
}

// Apply 将 CLI 覆盖项写入 Config（在 ApplyDefaults 之后调用）。
// 监听地址兼容纯端口写法：`3222` 自动补全为 `:3222`。
func (o Override) Apply(c *Config) {
	if o.SSHListen != "" {
		c.Listen.SSH = normalizeListen(o.SSHListen)
	}
	if o.HTTPListen != "" {
		c.Listen.HTTP = normalizeListen(o.HTTPListen)
	}
	if o.HTTPSListen != "" {
		c.Listen.HTTPS = normalizeListen(o.HTTPSListen)
	}
	if o.TCPPortMin > 0 {
		c.TCPPool.Range[0] = o.TCPPortMin
	}
	if o.TCPPortMax > 0 {
		c.TCPPool.Range[1] = o.TCPPortMax
	}
	if o.RootDomain != "" {
		c.Domain.Root = o.RootDomain
	}
}

// ApplyDefaults 把零值字段填成内置默认值。
func (c *Config) ApplyDefaults() {
	if c.Listen.SSH == "" {
		c.Listen.SSH = ":42222"
	}
	if c.Listen.HTTP == "" {
		c.Listen.HTTP = ":80"
	}
	if c.Listen.HTTPS == "" {
		c.Listen.HTTPS = ":443"
	}
	if c.Listen.AdminSocket == "" {
		c.Listen.AdminSocket = "/tmp/puretun.sock"
	}
	if c.HostKey == "" {
		c.HostKey = "/tmp/puretun_host_ed25519"
	}
	if c.Domain.Root == "" {
		c.Domain.Root = "tunnel.com"
	}
	if c.Domain.SubdomainLength == 0 {
		c.Domain.SubdomainLength = 6
	}
	if c.TCPPool.Range == [2]int{0, 0} {
		c.TCPPool.Range = [2]int{40000, 42222}
	}
	if c.Session.DefaultDuration == 0 {
		c.Session.DefaultDuration = 2 * time.Hour
	}
	if c.RateLimit.Window == 0 {
		c.RateLimit.Window = time.Minute
	}
	if c.RateLimit.MaxAttempts == 0 {
		c.RateLimit.MaxAttempts = 10
	}
	if c.RateLimit.BanDuration == 0 {
		c.RateLimit.BanDuration = 5 * time.Minute
	}
	if c.RateLimit.Enabled == nil {
		t := true
		c.RateLimit.Enabled = &t
	}
	if c.Egress.DialTimeout == 0 {
		c.Egress.DialTimeout = 10 * time.Second
	}
	if c.Egress.Enabled == nil {
		t := true
		c.Egress.Enabled = &t
	}
}

// Validate 检查关键字段的合法性；CLI 覆盖之后调用。
func (c *Config) Validate() error {
	if c.Domain.Root == "" {
		return errors.New("config: domain.root 不能为空")
	}
	if c.Domain.SubdomainLength < 4 || c.Domain.SubdomainLength > 16 {
		return fmt.Errorf("config: domain.subdomain_length=%d 需在 [4,16] 区间", c.Domain.SubdomainLength)
	}
	if c.TCPPool.Range[0] <= 0 || c.TCPPool.Range[1] <= c.TCPPool.Range[0] {
		return fmt.Errorf("config: tcp_pool.range %v 非法", c.TCPPool.Range)
	}
	if c.TCPPool.Range[1] > 65535 {
		return fmt.Errorf("config: tcp_pool.range[1]=%d 超出端口上限", c.TCPPool.Range[1])
	}
	for _, p := range c.TCPPool.Exclude {
		if p <= 0 || p > 65535 {
			return fmt.Errorf("config: tcp_pool.exclude 非法端口 %d", p)
		}
	}
	if c.Session.DefaultDuration < 0 {
		return errors.New("config: session.default_duration 不能为负数")
	}
	if c.Egress.DialTimeout < 0 {
		return errors.New("config: egress.dial_timeout 不能为负数")
	}
	for _, cidr := range c.Egress.DenyCIDRs {
		if _, err := netip.ParsePrefix(cidr); err != nil {
			return fmt.Errorf("config: egress.deny_cidrs 非法 CIDR %q: %w", cidr, err)
		}
	}
	for i, t := range c.Accounts {
		if t.ValueHash == "" {
			return fmt.Errorf("config: tokens[%d].value_hash 不能为空", i)
		}
		for _, p := range t.AllowedPorts {
			if p <= 0 || p > 65535 {
				return fmt.Errorf("config: accounts[%d].allowed_ports 非法端口 %d", i, p)
			}
		}
	}
	return nil
}

// IsHTTPPort 判定 BindPort 是否走 HTTP 模式：命中 listen.http 或 listen.https 的端口。
func (c *Config) IsHTTPPort(port int) bool {
	for _, addr := range []string{c.Listen.HTTP, c.Listen.HTTPS} {
		if p := portFromAddr(addr); p != 0 && p == port {
			return true
		}
	}
	return false
}

// HTTPModePorts 返回 listen.http 与 listen.https 解析出的端口集合（去掉 0）。
func (c *Config) HTTPModePorts() []int {
	out := make([]int, 0, 2)
	for _, addr := range []string{c.Listen.HTTP, c.Listen.HTTPS} {
		if p := portFromAddr(addr); p != 0 {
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

func portFromAddr(addr string) int {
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
