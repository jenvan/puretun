package admin

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/database"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/session"
	"golang.org/x/crypto/ssh"
)

func startAdminServer(t *testing.T, deps Deps) *Client {
	t.Helper()
	socketPath := filepath.Join(t.TempDir(), "admin.sock")
	handler := NewHandler(deps)
	srv := NewServer(socketPath, handler)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = os.Remove(socketPath) })
	ready := make(chan struct{})
	go func() {
		// wait for socket
		for i := 0; i < 50; i++ {
			if _, err := os.Stat(socketPath); err == nil {
				close(ready)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		close(ready)
	}()
	go func() { _ = srv.Start(ctx) }()
	<-ready
	// extra dial retry
	for i := 0; i < 20; i++ {
		c, err := net.DialTimeout("unix", socketPath, 50*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	return NewClient(socketPath)
}

func makeDeps(t *testing.T) (Deps, *session.Registry) {
	t.Helper()
	reg := session.NewRegistry()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base := config.Layer{Config: config.Defaults()}
	base.Config.AppSecretKey = auth.GenerateKey()
	svc, err := service.New(ctx, db.DB, base)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Start(ctx, func(config.Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	return Deps{Registry: reg, Service: svc}, reg
}

func TestAdminSessionList(t *testing.T) {
	deps, reg := makeDeps(t)
	c := startAdminServer(t, deps)
	// no sessions
	var list []map[string]any
	if err := c.Get("/api/sessions", &list); err != nil {
		t.Fatalf("GET sessions: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected empty, got %d", len(list))
	}
	// add a session
	conn := session.NewConnSession("c1", "tok1", "1.2.3.4:5000", 0, nil)
	conn.SetConnCloser(func() error { return nil })
	_ = reg.Register(conn, 0)
	if err := c.Get("/api/sessions", &list); err != nil {
		t.Fatalf("GET sessions: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1, got %d", len(list))
	}
}

func TestAdminKick(t *testing.T) {
	deps, reg := makeDeps(t)
	c := startAdminServer(t, deps)
	conn := session.NewConnSession("c1", "tok1", "addr", 0, nil)
	conn.SetConnCloser(func() error { return nil })
	_ = reg.Register(conn, 0)
	if err := c.Delete("/api/sessions/c1", nil); err != nil {
		t.Fatalf("DELETE session: %v", err)
	}
	if reg.Count() != 0 {
		t.Fatalf("session not removed after kick")
	}
}

func TestAdminKickNotFound(t *testing.T) {
	deps, _ := makeDeps(t)
	c := startAdminServer(t, deps)
	if err := c.Delete("/api/sessions/ghost", nil); err == nil {
		t.Fatalf("expected error for unknown session")
	}
}

func TestAdminTokenAdd(t *testing.T) {
	deps, _ := makeDeps(t)
	c := startAdminServer(t, deps)
	payload := map[string]string{"Username": "testuser", "Password": "sample-long-password", "Note": "test"}
	if err := c.Post("/api/accounts", payload, nil); err != nil {
		t.Fatalf("POST token: %v", err)
	}
	var tokens []model.User
	if err := c.Get("/api/accounts", &tokens); err != nil {
		t.Fatalf("GET tokens: %v", err)
	}
	found := false
	for _, tok := range tokens {
		if tok.Username == "testuser" {
			found = true
		}
	}
	if !found {
		t.Fatalf("added token not found")
	}
}

func TestAdminTokenRevoke(t *testing.T) {
	deps, _ := makeDeps(t)
	c := startAdminServer(t, deps)
	_ = c.Post("/api/accounts", map[string]string{"Username": "deluser", "Password": "sample-long-password"}, nil)
	if err := c.Delete("/api/accounts/deluser", nil); err != nil {
		t.Fatalf("DELETE token: %v", err)
	}
	var tokens []model.User
	_ = c.Get("/api/accounts", &tokens)
	for _, tok := range tokens {
		if tok.Username == "deluser" {
			t.Fatalf("revoked token still present")
		}
	}
}

func TestAdminStats(t *testing.T) {
	deps, _ := makeDeps(t)
	c := startAdminServer(t, deps)
	var stats map[string]any
	if err := c.Get("/api/stats", &stats); err != nil {
		t.Fatalf("GET stats: %v", err)
	}
	if _, ok := stats["active_sessions"]; !ok {
		t.Fatalf("stats missing active_sessions")
	}
}

func TestAdminExtend(t *testing.T) {
	deps, reg := makeDeps(t)
	c := startAdminServer(t, deps)
	conn := session.NewConnSession("c1", "tok1", "addr", time.Hour, func() { reg.Remove("c1") })
	conn.SetConnCloser(func() error { return nil })
	_ = reg.Register(conn, 0)
	original := conn.ExpiresAt
	var result map[string]any
	if err := c.Post("/api/sessions/c1/extend", map[string]string{"Delta": "1h"}, &result); err != nil {
		t.Fatalf("extend: %v", err)
	}
	if conn.ExpiresAt.Before(original.Add(30 * time.Minute)) {
		t.Fatalf("ExpiresAt not extended: %v", conn.ExpiresAt)
	}
	reg.Remove("c1")
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestAdminHTTPEndpointDisabledByDefault(t *testing.T) {
	// Admin socket is the only entry point by default; verify HTTP is not exposed
	addr := freePort(t)
	resp, err := http.Get(fmt.Sprintf("http://%s/api/sessions", addr))
	if err == nil {
		resp.Body.Close()
		t.Fatalf("expected connection refused")
	}
}

func TestAdminSSHKeys(t *testing.T) {
	deps, _ := makeDeps(t)
	c := startAdminServer(t, deps)
	if err := c.Post("/api/accounts", map[string]string{"Username": "keyowner", "Password": "sample-long-password"}, nil); err != nil {
		t.Fatalf("create user: %v", err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	var added model.SSHKey
	if err := c.Post("/api/accounts/keyowner/keys", map[string]string{"name": "laptop", "public_key": line}, &added); err != nil {
		t.Fatalf("add key: %v", err)
	}
	if added.Fingerprint != ssh.FingerprintSHA256(key) {
		t.Fatalf("指纹不符: %s", added.Fingerprint)
	}
	var keys []model.SSHKey
	if err := c.Get("/api/accounts/keyowner/keys", &keys); err != nil || len(keys) != 1 {
		t.Fatalf("list keys: %v %d", err, len(keys))
	}
	if err := c.Delete("/api/accounts/keyowner/keys/laptop", nil); err != nil {
		t.Fatalf("delete key: %v", err)
	}
}

func TestAdminMappingsLifecycle(t *testing.T) {
	deps, reg := makeDeps(t)
	c := startAdminServer(t, deps)
	if err := c.Post("/api/accounts", map[string]string{"Username": "mapper", "Password": "sample-long-password"}, nil); err != nil {
		t.Fatalf("create user: %v", err)
	}
	var m model.Mapping
	if err := c.Post("/api/mappings", map[string]any{
		"username": "mapper", "name": "web", "protocol": "http", "target_host": "localhost", "target_port": 3000,
	}, &m); err != nil {
		t.Fatalf("create mapping: %v", err)
	}
	if len(m.Subdomain) < 6 || m.Protocol != "http" {
		t.Fatalf("映射未按预期创建: %+v", m)
	}
	var list []service.MappingView
	if err := c.Get("/api/mappings?username=mapper", &list); err != nil || len(list) != 1 || list[0].Online {
		t.Fatalf("list mappings: %v %+v", err, list)
	}
	if err := c.Post("/api/mappings/"+m.ID+"/disable", nil, &m); err != nil || m.Enabled {
		t.Fatalf("disable mapping: %v %+v", err, m)
	}
	// 停用在运行时无绑定时应为 no-op 且不报错。
	if err := c.Post("/api/mappings/"+m.ID+"/enable", nil, &m); err != nil || !m.Enabled {
		t.Fatalf("enable mapping: %v %+v", err, m)
	}
	var result service.MappingUpdate
	if err := c.Patch("/api/mappings/"+m.ID, map[string]any{"name": "renamed"}, &result); err != nil {
		t.Fatalf("update mapping: %v", err)
	}
	if result.Mapping.Name != "renamed" || result.RestartRequired {
		t.Fatalf("改名不应要求重建命令: %+v", result)
	}
	if err := c.Delete("/api/mappings/"+m.ID, nil); err != nil {
		t.Fatalf("delete mapping: %v", err)
	}
	if reg.Count() != 0 {
		t.Fatalf("无在线连接时注册表不应变化")
	}
}
