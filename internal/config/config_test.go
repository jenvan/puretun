package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLayerPrecedence(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "config.yaml", "domain:\n  root: EXAMPLE.ORG.\n  subdomain_length: 8\nsession:\n  default_duration: 0s\nassets_base_url: 'https://one.test'\n")
	write(t, dir, ".env", "PURETUN_DOMAIN_SUBDOMAIN_LENGTH=7\nPURETUN_ASSETS_BASE_URL=https://two.test\nPURETUN_RATELIMIT_ENABLED=false\n")
	env := map[string]string{"PURETUN_ASSETS_BASE_URL": "", "PURETUN_DOMAIN_SUBDOMAIN_LENGTH": "6"}
	l, err := Load([]byte("log_level: debug\n"), dir, "", func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	c := l.Config
	if c.Domain.Root != "example.org" || c.Domain.SubdomainLength != 6 || c.Session.DefaultDuration != 0 || c.AssetsBaseURL != "" || c.RateLimit.Enabled || c.LogLevel != "debug" {
		t.Fatalf("配置优先级错误: %+v", c)
	}
	for k, want := range map[string]Source{"domain.root": File, "domain.subdomain_length": Env, "session.default_duration": File, "ratelimit.enabled": DotEnv, "log_level": DefaultFile, "listen.http": Code} {
		if l.Sources[k] != want {
			t.Fatalf("%s: %s", k, l.Sources[k])
		}
	}
	upper, err := l.WithOverrides(map[string][]byte{"domain.subdomain_length": []byte("8"), "session.default_duration": []byte("3h")})
	if err != nil {
		t.Fatal(err)
	}
	if upper.Config.Domain.SubdomainLength != 8 || upper.Config.Session.DefaultDuration != 3*time.Hour || upper.Sources["domain.subdomain_length"] != DB || l.Config.Domain.SubdomainLength != 6 {
		t.Fatal("覆盖污染低层")
	}
	if _, err = l.WithOverrides(map[string][]byte{"listen.http": []byte("':1234'")}); err == nil {
		t.Fatal("启动基础设施不可覆盖")
	}
}

func TestInvalidFiles(t *testing.T) {
	unset := func(string) (string, bool) { return "", false }
	dir := t.TempDir()
	if _, err := Load(nil, dir, "", unset); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(nil, dir, filepath.Join(dir, "missing.yaml"), unset); err == nil {
		t.Fatal("显式配置缺失应报错")
	}
	for _, raw := range []string{"accounts: []\n", "listen: []\n", "domain:\n  root: null\n", "listen:\n  ssh: ':1'\n  ssh: ':2'\n", "{}\n---\n{}\n", "tls:\n  certs: [{cert: a, mystery: b}]\n"} {
		p := write(t, dir, "bad.yaml", raw)
		if _, err := Load(nil, dir, p, unset); err == nil {
			t.Fatalf("接受非法配置: %s", raw)
		}
	}
	write(t, dir, ".env", "NOT_A_PAIR\n")
	if _, err := Load(nil, dir, "", unset); err == nil {
		t.Fatal("非法 .env 未被拒绝")
	}
}

func TestValidate(t *testing.T) {
	for name, mut := range map[string]func(*Config){
		"root": func(c *Config) { c.Domain.Root = "foo/!" }, "range": func(c *Config) { c.TCPPool.Range = [2]int{20, 10} }, "cidr": func(c *Config) { c.Egress.DenyCIDRs = []string{"bad"} },
		"listen": func(c *Config) { c.Listen.HTTP = "" }, "assets": func(c *Config) { c.AssetsBaseURL = "https://user@cdn.test" }, "rate": func(c *Config) { c.RateLimit.Window = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			c := Defaults()
			mut(&c)
			if err := c.Validate(); err == nil {
				t.Fatal("无效配置未被拒绝")
			}
		})
	}
}

func TestHomepageHostsConfig(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"PURETUN_WEB_HOMEPAGE_HOSTS": "Example.COM, www.example.com.,example.com, "}
	l, err := Load(nil, dir, "", func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	got := l.Config.HomepageHostsList()
	if len(got) != 2 || got[0] != "example.com" || got[1] != "www.example.com" || l.Sources["web.homepage_hosts"] != Env {
		t.Fatalf("首页域名解析错误: %v source=%s", got, l.Sources["web.homepage_hosts"])
	}
	if def := Defaults().HomepageHostsList(); len(def) != 1 || def[0] != "puretun.cn" {
		t.Fatalf("默认首页域名错误: %v", def)
	}
	for _, raw := range []string{"", "https://example.com", "*.example.com", "example.com:443", "bad host"} {
		c := Defaults()
		c.Web.HomepageHosts = raw
		if err := c.Validate(); err == nil {
			t.Fatalf("非法首页域名未被拒绝: %q", raw)
		}
	}
}
