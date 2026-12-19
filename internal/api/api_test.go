package api

import (
	"bytes"
	"encoding/base32"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/database"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/session"
)

const testPassword = "test-long-password-123"

func newTestAPI(t *testing.T, rl config.RateLimit) (*httptest.Server, *service.Service, *database.Database, *session.Registry) {
	return newTestAPIWith(t, rl, nil)
}

func newTestAPIWith(t *testing.T, rl config.RateLimit, mutate func(*Deps)) (*httptest.Server, *service.Service, *database.Database, *session.Registry) {
	t.Helper()
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := database.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base := config.Layer{Config: config.Defaults()}
	base.Config.AppSecretKey = auth.GenerateKey()
	base.Config.Listen.HTTP = "127.0.0.1:0"
	base.Config.RateLimit = rl
	base.Config.DatabasePath = dbPath
	svc, err := service.New(ctx, db.DB, base)
	if err != nil {
		t.Fatal(err)
	}
	reg := session.NewRegistry()
	svc.SetRuntime(reg)
	reg.SetCloseHook(svc.RecordConnectionClosed)
	if err = svc.Start(ctx, func(config.Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	web := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "web-shell") })
	deps := Deps{Service: svc, Web: web, RateLimit: rl, Registry: reg, Version: "test", BuildTime: "now"}
	if mutate != nil {
		mutate(&deps)
	}
	api := NewHandler(deps)
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	return srv, svc, db, reg
}

func createUser(t *testing.T, svc *service.Service, name string) {
	t.Helper()
	if err := svc.CreateUser(t.Context(), model.User{Username: name}, testPassword, false); err != nil {
		t.Fatalf("create user: %v", err)
	}
}

type testClient struct {
	t       *testing.T
	base    string
	http    *http.Client
	csrf    string
	headers map[string]string
}

func newClient(t *testing.T, base string) *testClient {
	return newClientWithHeaders(t, base, nil)
}

func newClientWithHeaders(t *testing.T, base string, headers map[string]string) *testClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &testClient{t: t, base: base, http: &http.Client{Jar: jar}, headers: headers}
	resp, body := c.do(http.MethodGet, "/api/auth/csrf", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("csrf: %d %s", resp.StatusCode, body)
	}
	var out struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.CSRFToken == "" {
		t.Fatalf("csrf body: %s", body)
	}
	c.csrf = out.CSRFToken
	return c
}

func (c *testClient) do(method, path string, body any, headers map[string]string) (*http.Response, []byte) {
	c.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	return resp, raw
}

func (c *testClient) login(username, password string) (*http.Response, []byte) {
	return c.do(http.MethodPost, "/api/auth/login", map[string]string{"username": username, "password": password}, nil)
}

func setupAdmin(t *testing.T, svc *service.Service) (string, string) {
	t.Helper()
	token, _, err := svc.IssueSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return token, "admin"
}

func TestSetupFlow(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	c := newClient(t, srv.URL)
	token, _ := setupAdmin(t, svc)

	var status struct {
		NeedsSetup bool `json:"needs_setup"`
	}
	resp, body := c.do(http.MethodGet, "/api/setup/status", nil, nil)
	if resp.StatusCode != http.StatusOK || !json.Valid(body) ||
		json.Unmarshal(body, &status) != nil || !status.NeedsSetup {
		t.Fatalf("初始化状态异常: %d %s", resp.StatusCode, body)
	}
	resp, body = c.do(http.MethodPost, "/api/setup", map[string]any{"token": token, "username": "root", "password": testPassword}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("初始化失败: %d %s", resp.StatusCode, body)
	}
	if resp, body = c.do(http.MethodGet, "/api/me", nil, nil); resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"role":"admin"`)) {
		t.Fatalf("初始化后会话异常: %d %s", resp.StatusCode, body)
	} else if bytes.Contains(body, []byte("0001-01-01")) {
		t.Fatalf("无有效期时不应输出零值时间: %s", body)
	}
	// 令牌一次性：第二次初始化被拒绝。
	other := newClient(t, srv.URL)
	if resp, body = other.do(http.MethodPost, "/api/setup", map[string]any{"token": token, "username": "root2", "password": testPassword}, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("重复初始化应冲突: %d %s", resp.StatusCode, body)
	}
}

func TestSetupTokenExpiryAndConcurrency(t *testing.T) {
	srv, svc, db, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	token, _ := setupAdmin(t, svc)
	if _, err := db.Exec("UPDATE setup_tokens SET expires_at=0"); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, srv.URL)
	if resp, body := c.do(http.MethodPost, "/api/setup", map[string]any{"token": token, "username": "root", "password": testPassword}, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("过期令牌应拒绝: %d %s", resp.StatusCode, body)
	}

	token2, _, err := svc.IssueSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cl := newClient(t, srv.URL)
			resp, _ := cl.do(http.MethodPost, "/api/setup", map[string]any{"token": token2, "username": "root" + string(rune('a'+i)), "password": testPassword}, nil)
			results <- resp.StatusCode
		}(i)
	}
	wg.Wait()
	close(results)
	var ok, conflict int
	for code := range results {
		switch code {
		case http.StatusCreated:
			ok++
		case http.StatusConflict:
			conflict++
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatalf("并发初始化应恰好成功一次: ok=%d conflict=%d", ok, conflict)
	}
}

func TestLoginEnumerationAndCSRF(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	createUser(t, svc, "alice")
	c := newClient(t, srv.URL)
	_, unknown := c.login("nobody", testPassword)
	_, wrong := c.login("alice", "wrong-password-123")
	var a, b errorBody
	_ = json.Unmarshal(unknown, &struct{ Error *errorBody }{&a})
	_ = json.Unmarshal(wrong, &struct{ Error *errorBody }{&b})
	if a.Code != codeInvalidCreds || b.Code != codeInvalidCreds || a.Message != b.Message {
		t.Fatalf("登录失败信息泄露账号存在性: %+v %+v", a, b)
	}
	// 缺少 CSRF 头。
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/auth/login", strings.NewReader(`{"username":"alice","password":"x"}`))
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("缺少 CSRF 应 403，实际 %d", resp.StatusCode)
	}
	// 伪造 Origin。
	cl := newClient(t, srv.URL)
	if resp, _ := cl.do(http.MethodPost, "/api/auth/login", map[string]string{"username": "alice", "password": testPassword}, map[string]string{"Origin": "https://evil.test"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("跨源 Origin 应 403，实际 %d", resp.StatusCode)
	}
}

func TestRateLimitLogin(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 2, BanDuration: time.Minute})
	createUser(t, svc, "alice")
	c := newClient(t, srv.URL)
	for i := 0; i < 2; i++ {
		if resp, _ := c.login("alice", "wrong-password-123"); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("第 %d 次应为 401，实际 %d", i+1, resp.StatusCode)
		}
	}
	if resp, _ := c.login("alice", testPassword); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("超限应 429，实际 %d", resp.StatusCode)
	}
}

func enableTOTP(t *testing.T, svc *service.Service, username string) (string, []string) {
	t.Helper()
	secretB32, _, err := svc.BeginTOTPSetup(t.Context(), username)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secretB32)
	if err != nil {
		t.Fatal(err)
	}
	step := auth.TOTPStep(time.Now())
	enableCode := auth.TOTPCodeAt(raw, step)
	codes, err := svc.EnableTOTP(t.Context(), username, enableCode)
	if err != nil {
		t.Fatal(err)
	}
	// 启用验证码已被消费；登录测试使用下一个时间步的码。
	return auth.TOTPCodeAt(raw, step+1), codes
}

func TestTOTPEnableExtendsCurrentSession(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	createUser(t, svc, "alice")
	c := newClient(t, srv.URL)
	if resp, _ := c.login("alice", testPassword); resp.StatusCode != http.StatusOK {
		t.Fatal("登录失败")
	}
	other := newClient(t, srv.URL)
	if resp, _ := other.login("alice", testPassword); resp.StatusCode != http.StatusOK {
		t.Fatal("第二个会话登录失败")
	}
	resp, body := c.do(http.MethodPost, "/api/me/totp/setup", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("开始绑定失败: %d %s", resp.StatusCode, body)
	}
	var setup struct {
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(body, &setup); err != nil || setup.Secret == "" {
		t.Fatalf("绑定额度响应异常: %s", body)
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	if err != nil {
		t.Fatal(err)
	}
	code := auth.TOTPCodeAt(raw, auth.TOTPStep(time.Now()))
	if resp, body = c.do(http.MethodPost, "/api/me/totp/enable", map[string]string{"code": code}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("启用 TOTP 失败: %d %s", resp.StatusCode, body)
	}
	sessions, err := svc.WebSessions(t.Context(), "alice")
	if err != nil || len(sessions) != 1 {
		t.Fatalf("会话列表异常: %v %v", sessions, err)
	}
	if remaining := time.Until(sessions[0].ExpiresAt); remaining < 29*24*time.Hour {
		t.Fatalf("启用 TOTP 后当前会话未延长到一个月: %v", remaining)
	}
	if resp, _ := other.do(http.MethodGet, "/api/me", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("启用 TOTP 后其他旧会话应被撤销: %d", resp.StatusCode)
	}
}

func TestTOTPLoginAndReplay(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	createUser(t, svc, "alice")
	code, _ := enableTOTP(t, svc, "alice")

	c := newClient(t, srv.URL)
	resp, body := c.login("alice", testPassword)
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"totp_required":true`)) {
		t.Fatalf("应进入 TOTP 待验证状态: %d %s", resp.StatusCode, body)
	}
	// 待验证会话不能访问需二次验证的接口。
	if resp, _ := c.do(http.MethodGet, "/api/me/keys", nil, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("pending 会话应被拒绝: %d", resp.StatusCode)
	}
	if resp, body = c.do(http.MethodPost, "/api/auth/totp", map[string]string{"code": code}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("TOTP 完成失败: %d %s", resp.StatusCode, body)
	}
	if resp, _ = c.do(http.MethodGet, "/api/me", nil, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("完成后会话应有效: %d", resp.StatusCode)
	}
	// 同一时间步重放：重新登录后再次提交同一验证码必须失败。
	c2 := newClient(t, srv.URL)
	if resp, _ = c2.login("alice", testPassword); resp.StatusCode != http.StatusOK {
		t.Fatalf("重新登录失败: %d", resp.StatusCode)
	}
	if resp, _ = c2.do(http.MethodPost, "/api/auth/totp", map[string]string{"code": code}, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("验证码重放应失败: %d", resp.StatusCode)
	}
}

func TestRecoveryCodeSingleUse(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	createUser(t, svc, "alice")
	_, codes := enableTOTP(t, svc, "alice")

	c := newClient(t, srv.URL)
	_, _ = c.login("alice", testPassword)
	if resp, body := c.do(http.MethodPost, "/api/auth/totp", map[string]string{"code": codes[0]}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("恢复码登录失败: %d %s", resp.StatusCode, body)
	}
	c2 := newClient(t, srv.URL)
	_, _ = c2.login("alice", testPassword)
	if resp, _ := c2.do(http.MethodPost, "/api/auth/totp", map[string]string{"code": codes[0]}, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("恢复码重放应失败: %d", resp.StatusCode)
	}
}

func TestPasswordChangeRevokesOtherSessions(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	createUser(t, svc, "alice")
	c1 := newClient(t, srv.URL)
	c2 := newClient(t, srv.URL)
	if resp, _ := c1.login("alice", testPassword); resp.StatusCode != http.StatusOK {
		t.Fatal("登录失败")
	}
	if resp, _ := c2.login("alice", testPassword); resp.StatusCode != http.StatusOK {
		t.Fatal("登录失败")
	}
	const newPassword = "another-long-password-456"
	if resp, body := c1.do(http.MethodPost, "/api/me/password", map[string]string{"new_password": newPassword}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("改密失败: %d %s", resp.StatusCode, body)
	}
	if resp, _ := c2.do(http.MethodGet, "/api/me", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("其他设备会话应被撤销: %d", resp.StatusCode)
	}
	if resp, _ := c1.do(http.MethodGet, "/api/me", nil, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("当前会话应保留: %d", resp.StatusCode)
	}
}

func TestReauthRequiredAndKeys(t *testing.T) {
	srv, svc, db, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	createUser(t, svc, "alice")
	c := newClient(t, srv.URL)
	_, _ = c.login("alice", testPassword)
	// 新登录自带新鲜再认证窗口。
	if resp, body := c.do(http.MethodGet, "/api/me/keys", nil, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("读取公钥失败: %d %s", resp.StatusCode, body)
	}
	if _, err := db.Exec("UPDATE web_sessions SET reauth_at=0"); err != nil {
		t.Fatal(err)
	}
	if resp, _ := c.do(http.MethodPost, "/api/me/keys", map[string]string{"name": "laptop", "public_key": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJunk"}, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("过期再认证应被拒绝: %d", resp.StatusCode)
	}
	// 再认证后可以操作。
	if resp, body := c.do(http.MethodPost, "/api/auth/reauth", map[string]string{"password": testPassword}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("再认证失败: %d %s", resp.StatusCode, body)
	}
	publicKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKmFj2p5m9XrY3Vq0v8bZcQyG1k1oVh0fYQb2rO7o0uN"
	if resp, body := c.do(http.MethodPost, "/api/me/keys", map[string]string{"name": "laptop", "public_key": publicKey}, nil); resp.StatusCode != http.StatusCreated {
		t.Fatalf("登记公钥失败: %d %s", resp.StatusCode, body)
	}
}

func TestDisabledUserSessionInvalid(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	createUser(t, svc, "alice")
	c := newClient(t, srv.URL)
	_, _ = c.login("alice", testPassword)
	disabled := false
	if err := svc.EditUser(t.Context(), "alice", func(u *model.User) error { u.Enabled = &disabled; return nil }, nil); err != nil {
		t.Fatal(err)
	}
	if resp, _ := c.do(http.MethodGet, "/api/me", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("禁用用户会话应立即失效: %d", resp.StatusCode)
	}
}

func TestAPINotFoundAndHealth(t *testing.T) {
	srv, _, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	c := newClient(t, srv.URL)
	if resp, _ := c.do(http.MethodGet, "/api/nope", nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("未知 API 应 404: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/nope", nil)
	req.Header.Set("X-CSRF-Token", c.csrf)
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("未知 API POST 应 404 而非 405: %d", resp.StatusCode)
	}
	if resp, body := c.do(http.MethodGet, "/health", nil, nil); resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"ok"`)) {
		t.Fatalf("health 异常: %d %s", resp.StatusCode, body)
	}
}

func TestMappingAPILifecycle(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	createUser(t, svc, "alice")
	createUser(t, svc, "bob")
	c := newClient(t, srv.URL)
	if resp, _ := c.login("alice", testPassword); resp.StatusCode != http.StatusOK {
		t.Fatal("登录失败")
	}

	var card struct {
		ID        string `json:"id"`
		Subdomain string `json:"subdomain"`
		Command   string `json:"command"`
		SSHHost   string `json:"ssh_host"`
		SSHPort   int    `json:"ssh_port"`
		URL       string `json:"url"`
		Anonymous bool   `json:"anonymous"`
		Enabled   bool   `json:"enabled"`
	}
	resp, body := c.do(http.MethodPost, "/api/mappings", map[string]any{
		"name": "web", "protocol": "http", "target_host": "localhost", "target_port": 3000,
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("创建映射失败: %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &card); err != nil {
		t.Fatal(err)
	}
	if card.ID == "" || card.Subdomain == "" || !card.Enabled || card.Anonymous {
		t.Fatalf("映射默认状态异常: %s", body)
	}
	if card.SSHHost == "" || card.SSHPort == 0 || card.Command != "ssh -T -p "+strconv.Itoa(card.SSHPort)+" alice@"+card.SSHHost+" -R "+card.ID+":0:localhost:3000" {
		t.Fatalf("命令格式或访问地址异常: %s", body)
	}
	if !strings.Contains(card.URL, card.Subdomain) {
		t.Fatalf("访问地址异常: %s", body)
	}
	httpsClient := newClientWithHeaders(t, srv.URL, map[string]string{"X-Forwarded-Proto": "https"})
	if resp, _ := httpsClient.login("alice", testPassword); resp.StatusCode != http.StatusOK {
		t.Fatal("HTTPS 反代登录失败")
	}
	var forwarded struct {
		Mappings []struct {
			URL string `json:"url"`
		} `json:"mappings"`
	}
	if resp, body = httpsClient.do(http.MethodGet, "/api/mappings", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &forwarded) != nil ||
		len(forwarded.Mappings) != 1 || !strings.HasPrefix(forwarded.Mappings[0].URL, "https://") {
		t.Fatalf("TLS 反代下映射地址应使用 https: %d %s", resp.StatusCode, body)
	}

	var list struct {
		Mappings []json.RawMessage `json:"mappings"`
	}
	if resp, body = c.do(http.MethodGet, "/api/mappings", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &list) != nil || len(list.Mappings) != 1 {
		t.Fatalf("映射列表异常: %d %s", resp.StatusCode, body)
	}

	// 所有权：bob 不能修改 alice 的映射。
	bob := newClient(t, srv.URL)
	if resp, _ := bob.login("bob", testPassword); resp.StatusCode != http.StatusOK {
		t.Fatal("bob 登录失败")
	}
	if resp, body = bob.do(http.MethodPatch, "/api/mappings/"+card.ID, map[string]any{"name": "hijack"}, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("跨用户修改应被拒绝: %d %s", resp.StatusCode, body)
	}

	// 切换匿名并停用/恢复。
	if resp, body = c.do(http.MethodPatch, "/api/mappings/"+card.ID, map[string]any{"anonymous": true}, nil); resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"anonymous":true`)) {
		t.Fatalf("切换匿名失败: %d %s", resp.StatusCode, body)
	}
	if resp, body = c.do(http.MethodPost, "/api/mappings/"+card.ID+"/disable", nil, nil); resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"enabled":false`)) {
		t.Fatalf("停用失败: %d %s", resp.StatusCode, body)
	}
	if resp, body = c.do(http.MethodPost, "/api/mappings/"+card.ID+"/enable", nil, nil); resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"enabled":true`)) {
		t.Fatalf("启用失败: %d %s", resp.StatusCode, body)
	}

	// 根域授权入口返回一次性回调地址，且不跟随跳转。
	noRedirect := &http.Client{Jar: httpsClient.http.Jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/authorize?mapping="+card.ID+"&return=%2Fapp", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "https://") || !strings.Contains(resp.Header.Get("Location"), "/__puretun/callback?code=") {
		t.Fatalf("授权跳转异常: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	if resp, body = c.do(http.MethodDelete, "/api/mappings/"+card.ID, nil, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("删除映射失败: %d %s", resp.StatusCode, body)
	}
}

func TestCookieSecurityFollowsRequestScheme(t *testing.T) {
	srv, _, _, _ := newTestAPI(t, config.RateLimit{Enabled: false, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	// HTTP 请求必须使用无前缀、非 Secure 的 cookie。
	resp, err := http.Get(srv.URL + "/api/auth/csrf")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	httpCookie := strings.Join(resp.Header.Values("Set-Cookie"), "\n")
	if !strings.Contains(httpCookie, "puretun_csrf=") || strings.Contains(httpCookie, "Secure") {
		t.Fatalf("HTTP CSRF cookie 应无前缀且非 Secure: %s", httpCookie)
	}
	// TLS 终结在反向代理时，按 X-Forwarded-Proto 使用 __Host- 与 Secure。
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/auth/csrf", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	httpsCookie := strings.Join(resp2.Header.Values("Set-Cookie"), "\n")
	if !strings.Contains(httpsCookie, "__Host-puretun_csrf=") || !strings.Contains(httpsCookie, "Secure") {
		t.Fatalf("HTTPS CSRF cookie 应为 __Host- 且 Secure: %s", httpsCookie)
	}
}
