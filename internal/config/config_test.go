package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func minimalYAML() string {
	return `
domain:
  root: tunnel.example.com
`
}

func TestLoadAppliesDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(path, []byte(minimalYAML()), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	cfg, err := Load(path, Override{})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Listen.SSH != ":42222" || cfg.Listen.HTTP != ":80" || cfg.Listen.HTTPS != ":443" {
		t.Fatalf("listen 默认未生效: %+v", cfg.Listen)
	}
	if cfg.TCPPool.Range != [2]int{40000, 42222} {
		t.Fatalf("tcp_pool 默认未生效: %v", cfg.TCPPool.Range)
	}
	if cfg.Session.DefaultDuration != 2*time.Hour {
		t.Fatalf("default_duration 默认未生效: %v", cfg.Session.DefaultDuration)
	}
	if cfg.RateLimit.Window != time.Minute || cfg.RateLimit.MaxAttempts != 10 {
		t.Fatalf("ratelimit 默认未生效: %+v", cfg.RateLimit)
	}
	if !cfg.Egress.IsEnabled() {
		t.Fatalf("egress.enabled 默认应开启")
	}
	if cfg.Egress.DialTimeout != 10*time.Second {
		t.Fatalf("egress.dial_timeout 默认未生效: %v", cfg.Egress.DialTimeout)
	}
}

func TestOverridePrecedence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yaml")
	yaml := `
listen:
  ssh: ":22"
  http: ":80"
domain:
  root: tunnel.example.com
tcp_pool:
  range: [10000, 20000]
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	cfg, err := Load(path, Override{
		SSHListen:  ":2222",
		TCPPortMin: 30000,
		TCPPortMax: 40000,
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Listen.SSH != ":2222" {
		t.Fatalf("CLI 覆盖 SSH 失败: %s", cfg.Listen.SSH)
	}
	if cfg.Listen.HTTP != ":80" {
		t.Fatalf("HTTP 不应被覆盖: %s", cfg.Listen.HTTP)
	}
	if cfg.TCPPool.Range != [2]int{30000, 40000} {
		t.Fatalf("CLI 覆盖端口池失败: %v", cfg.TCPPool.Range)
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Config)
	}{
		{"missing root", func(c *Config) { c.Domain.Root = "" }},
		{"bad subdomain length", func(c *Config) { c.Domain.SubdomainLength = 1 }},
		{"bad tcp range", func(c *Config) { c.TCPPool.Range = [2]int{20000, 10000} }},
		{"bad exclude port", func(c *Config) { c.TCPPool.Exclude = []int{0, 80} }},
		{"negative duration", func(c *Config) { c.Session.DefaultDuration = -1 }},
		{"negative egress timeout", func(c *Config) { c.Egress.DialTimeout = -1 }},
		{"bad deny cidr", func(c *Config) { c.Egress.DenyCIDRs = []string{"not-a-cidr"} }},
		{"empty token hash", func(c *Config) { c.Accounts = []AccountEntry{{ValueHash: ""}} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{}
			cfg.ApplyDefaults()
			cfg.Domain.Root = "tunnel.example.com"
			tc.mut(cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("validate 应失败但通过")
			}
		})
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yaml")
	enabled := true
	cfg := &Config{
		Domain: Domain{Root: "tunnel.example.com"},
		Accounts: []AccountEntry{{
			ValueHash: "argon2id$abc",
			Enabled:   &enabled,
			Duration:  time.Hour,
			Note:      "demo",
		}},
	}
	cfg.ApplyDefaults()
	if err := Save(path, cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := Load(path, Override{})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded.Accounts) != 1 || loaded.Accounts[0].ValueHash != "argon2id$abc" {
		t.Fatalf("token 往返失败: %+v", loaded.Accounts)
	}
	if loaded.Accounts[0].Duration != time.Hour {
		t.Fatalf("duration 往返失败: %v", loaded.Accounts[0].Duration)
	}
	if !loaded.Accounts[0].IsEnabled() {
		t.Fatalf("enabled 往返失败")
	}
}

func TestIsHTTPPort(t *testing.T) {
	c := &Config{}
	c.ApplyDefaults()
	for _, p := range []int{80, 443} { // 默认 listen.http=:80, listen.https=:443
		if !c.IsHTTPPort(p) {
			t.Fatalf("port %d 应为 HTTP", p)
		}
	}
	for _, p := range []int{0, 22, 8080, 8443, 5432, 65535} {
		if c.IsHTTPPort(p) {
			t.Fatalf("port %d 不应为 HTTP", p)
		}
	}
}

func TestDenyPrefixes(t *testing.T) {
	c := &Config{}
	c.ApplyDefaults()
	c.Egress.DenyCIDRs = []string{"10.0.0.0/8", "192.168.1.0/24", "2001:db8::/32"}
	prefixes := c.DenyPrefixes()
	if len(prefixes) != 3 {
		t.Fatalf("应解析 3 个前缀，得 %d", len(prefixes))
	}
	cases := []struct {
		ip   string
		deny bool
	}{
		{"10.1.2.3", true},
		{"192.168.1.42", true},
		{"2001:db8::1", true},
		{"192.168.2.1", false},
		{"172.16.0.1", false},
	}
	for _, tc := range cases {
		a, _ := netip.ParseAddr(tc.ip)
		got := false
		for _, p := range prefixes {
			if p.Contains(a) {
				got = true
				break
			}
		}
		if got != tc.deny {
			t.Fatalf("%s deny=%v，期望 %v", tc.ip, got, tc.deny)
		}
	}
}
