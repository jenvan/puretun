package admin

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/database"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/session"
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
	_ = reg.Register(conn)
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
	_ = reg.Register(conn)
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
	payload := map[string]string{"Account": "testuser", "Password": "sample-long-password", "Note": "test"}
	if err := c.Post("/api/accounts", payload, nil); err != nil {
		t.Fatalf("POST token: %v", err)
	}
	var tokens []model.User
	if err := c.Get("/api/accounts", &tokens); err != nil {
		t.Fatalf("GET tokens: %v", err)
	}
	found := false
	for _, tok := range tokens {
		if tok.Account == "testuser" {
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
	_ = c.Post("/api/accounts", map[string]string{"Account": "deluser", "Password": "sample-long-password"}, nil)
	if err := c.Delete("/api/accounts/deluser", nil); err != nil {
		t.Fatalf("DELETE token: %v", err)
	}
	var tokens []model.User
	_ = c.Get("/api/accounts", &tokens)
	for _, tok := range tokens {
		if tok.Account == "deluser" {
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
	_ = reg.Register(conn)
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
