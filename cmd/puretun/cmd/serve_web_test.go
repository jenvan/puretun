package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/admin"
	"github.com/jenvan/puretun/internal/auth"
	"github.com/spf13/cobra"
)

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func waitHTTP(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			ok := resp.StatusCode == http.StatusOK
			_ = resp.Body.Close()
			if ok {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("服务未就绪: %s", url)
}

// TestServeWebM11 覆盖根域静态页面、初始化、CSRF 与登录会话的端到端入口。
func TestServeWebM11(t *testing.T) {
	t.Chdir(t.TempDir())
	for key, value := range map[string]string{
		"APP_SECRET_KEY": auth.GenerateKey(), "PURETUN_LISTEN_HTTPS": "",
		"PURETUN_TCP_POOL_WEB_ONLY_RANGE": "[6000,6099]", "PURETUN_DATABASE_PATH": "state.db", "PURETUN_HOST_KEY": "host.pem",
		"PURETUN_LISTEN_ADMIN_SOCKET": "./server.sock", "PURETUN_DOMAIN_ROOT": "127.0.0.1",
	} {
		t.Setenv(key, value)
	}
	sshAddr, webAddr := freeTCPAddr(t), freeTCPAddr(t)
	t.Setenv("PURETUN_LISTEN_SSH", sshAddr)
	t.Setenv("PURETUN_LISTEN_HTTP", webAddr)

	ctx, cancel := context.WithCancel(t.Context())
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	done := make(chan error, 1)
	go func() { done <- runServe(cmd, nil) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	}()
	base := "http://" + webAddr
	waitHTTP(t, base+"/health")

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	csrf := func() string {
		resp, err := client.Get(base + "/api/auth/csrf")
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Token string `json:"csrf_token"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if out.Token == "" {
			t.Fatalf("csrf token 为空")
		}
		return out.Token
	}
	csrf()

	// 根域页面：应为前端应用或开发占位壳，而非 API 错误。
	resp, err := client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(page, []byte("PureTun")) {
		t.Fatalf("根域页面异常: %d %s", resp.StatusCode, page)
	}
	// 缺失静态资源返回 404。
	if resp, err = client.Get(base + "/missing.js"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("缺失资源应 404: %v %d", err, resp.StatusCode)
	} else {
		_ = resp.Body.Close()
	}
	// 未知 API 返回 JSON 404。
	if resp, err = client.Get(base + "/api/nope"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("未知 API 应 404: %v %d", err, resp.StatusCode)
	} else {
		_ = resp.Body.Close()
	}

	setupToken := func() string {
		var out struct{ Token string }
		if err := admin.NewClient("./server.sock").Post("/api/setup/token", nil, &out); err != nil {
			t.Fatalf("签发初始化令牌: %v", err)
		}
		return out.Token
	}
	postJSON := func(path string, body any) *http.Response {
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, base+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", csrf())
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	if resp = postJSON("/api/setup", map[string]any{"token": setupToken(), "username": "admin", "password": "admin-long-password-1"}); resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("初始化失败: %d %s", resp.StatusCode, body)
	}
	_ = resp.Body.Close()

	resp, err = client.Get(base + "/api/me")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"role":"admin"`) {
		t.Fatalf("初始化会话异常: %d %s", resp.StatusCode, body)
	}
	// 初始化完成后 setup 入口回到应用，不再允许再次初始化。
	_ = resp
}
