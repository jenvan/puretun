package service

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/model"
)

func TestGatewayAuthorizationFlow(t *testing.T) {
	_, _, svc := setup(t)
	ctx := context.Background()
	createUser(t, svc, "gateway-user", nil)
	createUser(t, svc, "other-user", nil)
	m, err := svc.CreateMapping(ctx, MappingInput{Username: "gateway-user", Name: "web", Protocol: "http", Subdomain: "gw"})
	if err != nil {
		t.Fatal(err)
	}
	sess, _, err := svc.CreateWebSession(ctx, "gateway-user", model.AuthFull, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	// 回跳路径必须站内。
	if _, err = svc.AuthorizeGateway(ctx, sess, m.ID, "https://evil.test/", "tunnel.test"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("外部回跳应被拒绝: %v", err)
	}
	if _, err = svc.AuthorizeGateway(ctx, sess, m.ID, "//evil.test", "tunnel.test"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("协议相对回跳应被拒绝: %v", err)
	}
	// 所有权校验。
	otherSess, _, _ := svc.CreateWebSession(ctx, "other-user", model.AuthFull, "127.0.0.1", "test")
	if _, err = svc.AuthorizeGateway(ctx, otherSess, m.ID, "/", "tunnel.test"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("跨用户授权应被拒绝: %v", err)
	}

	callback, err := svc.AuthorizeGateway(ctx, sess, m.ID, "/dashboard?x=1", "tunnel.test")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(callback)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "gw.tunnel.test" || u.Path != "/__puretun/callback" {
		t.Fatalf("回调地址异常: %s", callback)
	}
	code := u.Query().Get("code")
	granted, token, returnPath, err := svc.ConsumeGatewayCode(ctx, code)
	if err != nil || granted.ID != m.ID || token == "" || returnPath != "/dashboard?x=1" {
		t.Fatalf("消费授权码失败: %+v %q %q %v", granted, token, returnPath, err)
	}
	if _, _, _, err = svc.ConsumeGatewayCode(ctx, code); !errors.Is(err, ErrGatewayCodeInvalid) {
		t.Fatalf("授权码应一次性: %v", err)
	}
	got, user, err := svc.GatewayAccess(ctx, token)
	if err != nil || got.ID != m.ID || user.Username != "gateway-user" {
		t.Fatalf("网关会话校验失败: %+v %v %v", got, user, err)
	}
	// 根会话撤销后网关会话立即失效。
	if err = svc.RevokeWebSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = svc.GatewayAccess(ctx, token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("根会话撤销后网关会话应失效: %v", err)
	}
}

func TestGatewayCodeExpiryAndDisabledMapping(t *testing.T) {
	_, _, svc := setup(t)
	ctx := context.Background()
	createUser(t, svc, "gateway-user", nil)
	m, err := svc.CreateMapping(ctx, MappingInput{Username: "gateway-user", Name: "web", Protocol: "http", Subdomain: "gw2"})
	if err != nil {
		t.Fatal(err)
	}
	sess, _, _ := svc.CreateWebSession(ctx, "gateway-user", model.AuthFull, "127.0.0.1", "test")
	callback, err := svc.AuthorizeGateway(ctx, sess, m.ID, "/", "tunnel.test")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(callback)
	code := u.Query().Get("code")
	if _, err = svc.store.DB.ExecContext(ctx, "UPDATE gateway_codes SET expires_at=0 WHERE mapping_id=?", m.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = svc.ConsumeGatewayCode(ctx, code); !errors.Is(err, ErrGatewayCodeInvalid) {
		t.Fatalf("过期授权码应被拒绝: %v", err)
	}
	// 映射停用后不能再授权。
	if _, err = svc.SetMappingEnabled(ctx, m.ID, "gateway-user", false); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.AuthorizeGateway(ctx, sess, m.ID, "/", "tunnel.test"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("停用映射不应授权: %v", err)
	}
	_ = time.Now
}
