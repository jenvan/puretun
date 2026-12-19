package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/database"
	"github.com/jenvan/puretun/internal/model"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/session"
)

type privacyHarness struct {
	svc    *service.Service
	reg    *session.Registry
	next   http.Handler
	anon   bool
	host   string
	origin string
}

func newPrivacyHarness(t *testing.T) *privacyHarness {
	t.Helper()
	ctx := t.Context()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base := config.Layer{Config: config.Defaults()}
	base.Config.AppSecretKey = auth.GenerateKey()
	base.Config.Web.GatewayTTL = time.Hour
	base.Config.Web.GatewayCodeTTL = time.Minute
	svc, err := service.New(ctx, db.DB, base)
	if err != nil {
		t.Fatal(err)
	}
	reg := session.NewRegistry()
	svc.SetRuntime(reg)
	if err = svc.Start(ctx, func(config.Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err = svc.CreateUser(ctx, model.User{Username: "alice"}, "alice-long-password-1", false); err != nil {
		t.Fatal(err)
	}
	h := &privacyHarness{svc: svc, reg: reg}
	h.next = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.anon = httpproxy.IsAnonymous(r.Context())
		h.host = r.Host
		h.origin = r.Header.Get("Origin")
		if r.Header.Get("X-Puretun-User") != "" {
			t.Errorf("内部身份头未被剥离")
		}
		w.Header().Add("Set-Cookie", "puretun_gateway=hijack; Path=/")
		w.Header().Add("Set-Cookie", "app=ok; Path=/")
		_, _ = io.WriteString(w, "upstream")
	})
	return h
}

func (h *privacyHarness) bind(t *testing.T, mappingID, sub string) {
	t.Helper()
	c := session.NewConnSession("c1", "alice", "addr", 0, nil)
	c.SetConnCloser(func() error { return nil })
	if err := h.reg.Register(c, 0); err != nil {
		t.Fatal(err)
	}
	b := session.NewBinding("b1")
	b.Type = session.TunnelHTTP
	b.Protocol = model.ProtocolHTTP
	b.MappingID = mappingID
	b.Subdomain = sub
	b.SetEnabled(true)
	if err := h.reg.AddBinding("c1", b); err != nil {
		t.Fatal(err)
	}
}

func (h *privacyHarness) handler() *Privacy {
	return NewPrivacy(PrivacyDeps{Service: h.svc, Root: "tunnel.test", Next: h.next})
}

func TestPrivacyUnknownMappingUsesConfiguredResponse(t *testing.T) {
	h := newPrivacyHarness(t)
	p := NewPrivacy(PrivacyDeps{
		Service: h.svc, Root: "tunnel.test", Next: h.next,
		UnknownHost: func() (int, string) { return http.StatusForbidden, "未配置该映射" },
	})
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, request("other.tunnel.test", "/", nil))
	if rec.Code != http.StatusForbidden || rec.Body.String() != "未配置该映射\n" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("未匹配映射子域未使用自定义响应: %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
}

func TestPrivacyRewriteHostForUpstream(t *testing.T) {
	h := newPrivacyHarness(t)
	ctx := context.Background()
	m, err := h.svc.CreateMapping(ctx, service.MappingInput{
		Username: "alice", Name: "dsh", Protocol: "http", Subdomain: "dsh",
		TargetHost: "127.0.0.1", TargetPort: 3080, Anonymous: true, RewriteHost: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.bind(t, m.ID, "dsh")
	p := h.handler()
	req := request("dsh.tunnel.test", "/", nil)
	req.Header.Set("Origin", "https://dsh.niuren.cn")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "upstream" {
		t.Fatalf("Host 改写访问失败: %d %s", rec.Code, rec.Body.String())
	}
	if h.host != "127.0.0.1:3080" || h.origin != "http://127.0.0.1:3080" {
		t.Fatalf("上游 Host/Origin 未改写为目标地址: host=%q origin=%q", h.host, h.origin)
	}
}

func TestProxiedHTTPSGatewayUsesSecureCookieAndRedirect(t *testing.T) {
	h := newPrivacyHarness(t)
	ctx := context.Background()
	m, err := h.svc.CreateMapping(ctx, service.MappingInput{Username: "alice", Name: "web", Protocol: "http", Subdomain: "secure"})
	if err != nil {
		t.Fatal(err)
	}
	h.bind(t, m.ID, "secure")
	p := h.handler()

	req := request("secure.tunnel.test", "/hello", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("私有映射应跳转授权: %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "https://tunnel.test/authorize?") {
		t.Fatalf("反代 HTTPS 下授权跳转应为 https: %s", loc)
	}

	sess, _, err := h.svc.CreateWebSession(ctx, "alice", model.AuthFull, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	callback, err := h.svc.AuthorizeGatewayWithScheme(ctx, sess, m.ID, "/path", "tunnel.test", "https")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(callback)
	cb := request("secure.tunnel.test", callbackPath+"?code="+u.Query().Get("code"), nil)
	cb.RemoteAddr = "127.0.0.1:12345"
	cb.Header.Set("X-Forwarded-Proto", "https")
	cbRec := httptest.NewRecorder()
	p.ServeHTTP(cbRec, cb)
	if cbRec.Code != http.StatusFound {
		t.Fatalf("回调失败: %d", cbRec.Code)
	}
	cookies := cbRec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "__Host-puretun_gateway" || !cookies[0].Secure {
		t.Fatalf("反代 HTTPS 下网关 cookie 应为 __Host- 且 Secure: %+v", cookies)
	}
}

func request(host, target string, cookie *http.Cookie) *http.Request {
	r := httptest.NewRequest("GET", target, nil)
	r.Host = host
	if cookie != nil {
		r.AddCookie(cookie)
	}
	return r
}

func TestPrivateMappingRequiresAuthorization(t *testing.T) {
	h := newPrivacyHarness(t)
	ctx := context.Background()
	m, err := h.svc.CreateMapping(ctx, service.MappingInput{Username: "alice", Name: "web", Protocol: "http", Subdomain: "priv", TargetHost: "localhost", TargetPort: 3000})
	if err != nil {
		t.Fatal(err)
	}
	h.bind(t, m.ID, "priv")
	p := h.handler()

	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, request("priv.tunnel.test", "/hello?a=1", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("私有映射应跳转授权: %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "http://tunnel.test/authorize?") || !strings.Contains(loc, url.QueryEscape(m.ID)) {
		t.Fatalf("授权跳转异常: %s", loc)
	}

	// 匿名映射直接放行，并标记匿名上下文。
	anonymous := true
	if _, err = h.svc.UpdateMapping(ctx, m.ID, "alice", service.MappingPatch{Anonymous: &anonymous}); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, request("priv.tunnel.test", "/hello", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "upstream" || !h.anon {
		t.Fatalf("匿名访问异常: %d anon=%v body=%s", rec.Code, h.anon, rec.Body.String())
	}
	if cookies := rec.Header().Values("Set-Cookie"); len(cookies) != 1 || !strings.Contains(cookies[0], "app=ok") {
		t.Fatalf("保留 cookie 未正确过滤: %v", cookies)
	}
}

func TestGatewayCallbackAndSessionCookie(t *testing.T) {
	h := newPrivacyHarness(t)
	ctx := context.Background()
	m, err := h.svc.CreateMapping(ctx, service.MappingInput{Username: "alice", Name: "web", Protocol: "http", Subdomain: "owned"})
	if err != nil {
		t.Fatal(err)
	}
	h.bind(t, m.ID, "owned")
	p := h.handler()

	sess, _, err := h.svc.CreateWebSession(ctx, "alice", model.AuthFull, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	callback, err := h.svc.AuthorizeGateway(ctx, sess, m.ID, "/path?q=1", "tunnel.test")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(callback)
	code := u.Query().Get("code")

	// 用错子域回调应失败。
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, request("other.tunnel.test", callbackPath+"?code="+code, nil))
	// other 子域没有映射，返回 404。
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未知子域应 404: %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, request("owned.tunnel.test", callbackPath+"?code="+code, nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/path?q=1" {
		t.Fatalf("回调异常: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "puretun_gateway" || cookies[0].Value == "" {
		t.Fatalf("网关 cookie 异常: %v", cookies)
	}
	if cookies[0].Domain != "" || cookies[0].Path != "/" || !cookies[0].HttpOnly {
		t.Fatalf("网关 cookie 应为 host-only/HttpOnly: %+v", cookies[0])
	}

	// 携带网关 cookie 访问映射为所有者上下文。
	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, request("owned.tunnel.test", "/app", cookies[0]))
	if rec.Code != http.StatusOK || h.anon {
		t.Fatalf("网关会话访问异常: %d anon=%v", rec.Code, h.anon)
	}
	// 授权码重放失败。
	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, request("owned.tunnel.test", callbackPath+"?code="+code, nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("授权码重放应失败: %d", rec.Code)
	}
}

func TestDisabledAndOfflineMapping(t *testing.T) {
	h := newPrivacyHarness(t)
	ctx := context.Background()
	m, err := h.svc.CreateMapping(ctx, service.MappingInput{Username: "alice", Name: "web", Protocol: "http", Subdomain: "off", Anonymous: true})
	if err != nil {
		t.Fatal(err)
	}
	p := h.handler()
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, request("off.tunnel.test", "/", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "离线") {
		t.Fatalf("离线映射应返回 503: %d %s", rec.Code, rec.Body.String())
	}
	h.bind(t, m.ID, "off")
	if _, err = h.svc.SetMappingEnabled(ctx, m.ID, "alice", false); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, request("off.tunnel.test", "/", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "停用") {
		t.Fatalf("停用映射应返回 503: %d %s", rec.Code, rec.Body.String())
	}
}
