package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/util/ratelimit"
)

const adminPassword = "admin-long-password-1"

func loginAdmin(t *testing.T, srv string, svc *service.Service) *testClient {
	t.Helper()
	if err := svc.CreateUser(t.Context(), model.User{Username: "root", Role: "admin"}, adminPassword, false); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, srv)
	if resp, _ := c.login("root", adminPassword); resp.StatusCode != http.StatusOK {
		t.Fatalf("管理员登录失败: %d", resp.StatusCode)
	}
	return c
}

func TestAdminAuthorizationAndOverview(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	createUser(t, svc, "alice")
	alice := newClient(t, srv.URL)
	_, _ = alice.login("alice", testPassword)
	if resp, _ := alice.do(http.MethodGet, "/api/admin/overview", nil, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("普通用户应被拒绝: %d", resp.StatusCode)
	}
	root := loginAdmin(t, srv.URL, svc)
	var overview struct {
		UsersTotal    int    `json:"users_total"`
		Version       string `json:"version"`
		BuildTime     string `json:"build_time"`
		MappingsTotal int    `json:"mappings_total"`
	}
	if resp, body := root.do(http.MethodGet, "/api/admin/overview", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &overview) != nil {
		t.Fatalf("概览失败: %d %s", resp.StatusCode, body)
	}
	if overview.UsersTotal < 2 || overview.Version != "test" || overview.BuildTime != "now" {
		t.Fatalf("概览数据异常: %+v", overview)
	}
}

func TestAdminUserLifecycleAndAudit(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	root := loginAdmin(t, srv.URL, svc)
	if resp, body := root.do(http.MethodPost, "/api/admin/users", map[string]any{"Username": "bob", "Password": testPassword}, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("创建用户失败: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Users []struct {
			Username string `json:"Username"`
			Enabled  bool   `json:"Enabled"`
		} `json:"users"`
	}
	if resp, body := root.do(http.MethodGet, "/api/admin/users", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &list) != nil {
		t.Fatalf("用户列表失败: %d %s", resp.StatusCode, body)
	}
	found := false
	for _, u := range list.Users {
		if u.Username == "bob" {
			found = true
		}
	}
	if !found {
		t.Fatalf("新建用户未出现: %s", "bob")
	}
	if resp, _ := root.do(http.MethodPatch, "/api/admin/users/bob", map[string]any{"enabled": false}, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("停用用户失败: %d", resp.StatusCode)
	}
	if resp, _ := root.do(http.MethodDelete, "/api/admin/users/bob", nil, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("删除用户失败: %d", resp.StatusCode)
	}
	var audit struct {
		Audit []model.AuditLog `json:"audit"`
	}
	if resp, body := root.do(http.MethodGet, "/api/admin/audit?actor=root", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &audit) != nil {
		t.Fatalf("审计查询失败: %d %s", resp.StatusCode, body)
	}
	actions := map[string]bool{}
	for _, a := range audit.Audit {
		actions[a.Action] = true
	}
	for _, want := range []string{"user.create", "user.update", "user.delete", "auth.login"} {
		if !actions[want] {
			t.Fatalf("缺少审计动作 %s: %+v", want, actions)
		}
	}
}

func TestAdminCredentialChangesRevokeSessions(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	root := loginAdmin(t, srv.URL, svc)
	if resp, body := root.do(http.MethodPost, "/api/admin/users", map[string]any{"Username": "bob", "Password": testPassword}, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("创建用户失败: %d %s", resp.StatusCode, body)
	}
	// 重复创建（尤其是管理员用户名）不能覆盖既有账号。
	if resp, _ := root.do(http.MethodPost, "/api/admin/users", map[string]any{"Username": "root", "Password": "attacker-long-password-2"}, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("重复创建管理员应冲突，实际 %d", resp.StatusCode)
	}
	bob := newClient(t, srv.URL)
	if resp, _ := bob.login("bob", testPassword); resp.StatusCode != http.StatusOK {
		t.Fatal("bob 登录失败")
	}
	newPassword := "bob-new-long-password-3"
	if resp, body := root.do(http.MethodPatch, "/api/admin/users/bob", map[string]any{"password": newPassword}, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("重置密码失败: %d %s", resp.StatusCode, body)
	}
	if resp, _ := bob.do(http.MethodGet, "/api/me", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("管理员重置密码后旧 Web 会话应失效: %d", resp.StatusCode)
	}
	bob2 := newClient(t, srv.URL)
	if resp, _ := bob2.login("bob", newPassword); resp.StatusCode != http.StatusOK {
		t.Fatal("新密码登录失败")
	}
	// 启用 TOTP 后重置 TOTP，也要撤销该用户的既有 Web 会话。
	code, _ := enableTOTP(t, svc, "bob")
	bob3 := newClient(t, srv.URL)
	if _, _ = bob3.login("bob", newPassword); true {
		if resp, body := bob3.do(http.MethodPost, "/api/auth/totp", map[string]string{"code": code}, nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("完成 TOTP 登录失败: %d %s", resp.StatusCode, body)
		}
	}
	if resp, body := root.do(http.MethodPost, "/api/admin/users/bob/reset-totp", nil, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("重置 TOTP 失败: %d %s", resp.StatusCode, body)
	}
	if resp, _ := bob3.do(http.MethodGet, "/api/me", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("管理员重置 TOTP 后旧 Web 会话应失效: %d", resp.StatusCode)
	}
}

func TestAdminSettingsConflict(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	root := loginAdmin(t, srv.URL, svc)
	var view service.SettingsView
	if resp, body := root.do(http.MethodGet, "/api/admin/settings", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &view) != nil {
		t.Fatalf("设置读取失败: %d %s", resp.StatusCode, body)
	}
	revision := view.Revision
	if resp, body := root.do(http.MethodPatch, "/api/admin/settings/session.default_duration", map[string]any{"revision": revision, "value": "0"}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("设置保存失败: %d %s", resp.StatusCode, body)
	}
	if resp, _ := root.do(http.MethodPatch, "/api/admin/settings/session.default_duration", map[string]any{"revision": revision, "value": "1h"}, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("旧 revision 应冲突: %d", resp.StatusCode)
	}
}

func TestAdminBackupsAndCerts(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	root := loginAdmin(t, srv.URL, svc)
	if resp, body := root.do(http.MethodPost, "/api/admin/backups", nil, nil); resp.StatusCode != http.StatusCreated {
		t.Fatalf("创建备份失败: %d %s", resp.StatusCode, body)
	}
	var backups struct {
		Backups []map[string]any `json:"backups"`
	}
	if resp, body := root.do(http.MethodGet, "/api/admin/backups", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &backups) != nil || len(backups.Backups) != 1 {
		t.Fatalf("备份列表异常: %d %s", resp.StatusCode, body)
	}
	var certs struct {
		Certs []any `json:"certs"`
	}
	if resp, body := root.do(http.MethodGet, "/api/admin/certs", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &certs) != nil || len(certs.Certs) != 0 {
		t.Fatalf("证书列表异常: %d %s", resp.StatusCode, body)
	}
}

type fakeSSHLimiter struct {
	bans     []ratelimit.Ban
	unbanned []string
}

func (f *fakeSSHLimiter) Bans() []ratelimit.Ban { return f.bans }
func (f *fakeSSHLimiter) Unban(ip string) bool  { f.unbanned = append(f.unbanned, ip); return true }

func TestAdminRateLimits(t *testing.T) {
	fake := &fakeSSHLimiter{bans: []ratelimit.Ban{{IP: "203.0.113.7", ExpiresAt: time.Now().Add(time.Minute)}}}
	srv, svc, _, _ := newTestAPIWith(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute}, func(d *Deps) {
		d.SSHLimiter = fake
	})
	root := loginAdmin(t, srv.URL, svc)
	var list struct {
		Bans []struct {
			IP string `json:"ip"`
		} `json:"bans"`
	}
	if resp, body := root.do(http.MethodGet, "/api/admin/rate-limits", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &list) != nil || len(list.Bans) != 1 {
		t.Fatalf("封禁列表异常: %d %s", resp.StatusCode, body)
	}
	if resp, _ := root.do(http.MethodDelete, "/api/admin/rate-limits/203.0.113.7", nil, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("解封失败: %d", resp.StatusCode)
	}
	if len(fake.unbanned) != 1 || fake.unbanned[0] != "203.0.113.7" {
		t.Fatalf("未调用 SSH 解封: %v", fake.unbanned)
	}
}

func TestAdminConnectionsAndHistory(t *testing.T) {
	srv, svc, _, reg := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	root := loginAdmin(t, srv.URL, svc)
	conn := session.NewConnSession("c-admin", "alice", "10.0.0.5:1234", time.Hour, func() { reg.Remove("c-admin") })
	conn.SetConnCloser(func() error { return nil })
	if err := reg.Register(conn, 0); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Connections []struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		} `json:"connections"`
	}
	if resp, body := root.do(http.MethodGet, "/api/admin/connections", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &list) != nil || len(list.Connections) != 1 {
		t.Fatalf("连接列表异常: %d %s", resp.StatusCode, body)
	}
	if resp, body := root.do(http.MethodPost, "/api/admin/connections/c-admin/extend", map[string]any{"duration": "1h"}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("续期失败: %d %s", resp.StatusCode, body)
	}
	if resp, _ := root.do(http.MethodDelete, "/api/admin/connections/c-admin", nil, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("踢出失败: %d", resp.StatusCode)
	}
	var history struct {
		History []model.ConnectionHistory `json:"history"`
	}
	if resp, body := root.do(http.MethodGet, "/api/admin/history?username=alice", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &history) != nil {
		t.Fatalf("历史查询失败: %d %s", resp.StatusCode, body)
	}
	if len(history.History) != 1 || history.History[0].Reason != "kicked" {
		t.Fatalf("连接历史异常: %+v", history.History)
	}
}

func TestAdminMappings(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	root := loginAdmin(t, srv.URL, svc)
	createUser(t, svc, "alice")
	m, err := svc.CreateMapping(t.Context(), service.MappingInput{Username: "alice", Name: "web", Protocol: "http", Subdomain: "adm"})
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Mappings []struct {
			ID string `json:"id"`
		} `json:"mappings"`
	}
	if resp, body := root.do(http.MethodGet, "/api/admin/mappings", nil, nil); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &list) != nil || len(list.Mappings) != 1 {
		t.Fatalf("映射列表异常: %d %s", resp.StatusCode, body)
	}
	if resp, _ := root.do(http.MethodPost, "/api/admin/mappings/"+m.ID+"/disable", nil, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("管理员停用映射失败: %d", resp.StatusCode)
	}
	if resp, _ := root.do(http.MethodPost, "/api/admin/mappings/"+m.ID+"/enable", nil, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("管理员启用映射失败: %d", resp.StatusCode)
	}
	if resp, _ := root.do(http.MethodDelete, "/api/admin/mappings/"+m.ID, nil, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("管理员删除映射失败: %d", resp.StatusCode)
	}
}
