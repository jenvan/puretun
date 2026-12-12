package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/admin"
	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/service"
	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
)

func TestServeM9(t *testing.T) {
	t.Chdir(t.TempDir())
	for key, value := range map[string]string{
		"APP_SECRET_KEY": auth.GenerateKey(), "PURETUN_LISTEN_HTTP": "127.0.0.1:0", "PURETUN_LISTEN_HTTPS": "",
		"PURETUN_TCP_POOL_WEB_ONLY_RANGE": "[6000,6099]", "PURETUN_DATABASE_PATH": "state.db", "PURETUN_HOST_KEY": "host.pem", "PURETUN_LISTEN_ADMIN_SOCKET": "./server.sock",
	} {
		t.Setenv(key, value)
	}
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sshAddr := reserved.Addr().String()
	_ = reserved.Close()
	t.Setenv("PURETUN_LISTEN_SSH", sshAddr)
	client := admin.NewClient("./server.sock")
	launch := func() func() {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		cmd := &cobra.Command{}
		cmd.SetContext(ctx)
		done := make(chan error, 1)
		go func() { done <- runServe(cmd, nil) }()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case err := <-done:
				cancel()
				t.Fatalf("服务提前退出: %v", err)
			case <-timer.C:
				cancel()
				<-done
				t.Fatal("管理 socket 未就绪")
			case <-ticker.C:
				var initial service.SettingsView
				if client.Get("/api/settings", &initial) == nil {
					return sync.OnceFunc(func() {
						cancel()
						if err := <-done; err != nil {
							t.Error(err)
						}
					})
				}
			}
		}
	}
	stop := launch()
	defer stop()
	password := "test-local-long-password"
	sshOptions := &ssh.ClientConfig{User: "alice", Auth: []ssh.AuthMethod{ssh.Password(password)}, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: time.Second}
	if conn, err := ssh.Dial("tcp", sshAddr, sshOptions); err == nil {
		_ = conn.Close()
		t.Fatal("空库接受了 SSH 连接")
	}
	if err := client.Post("/api/users", map[string]any{"Username": "alice", "Password": password}, nil); err != nil {
		t.Fatal(err)
	}
	sshConn, err := ssh.Dial("tcp", sshAddr, sshOptions)
	if err != nil {
		t.Fatal(err)
	}
	_ = sshConn.Close()
	var update service.SettingsView
	if err = client.Patch("/api/settings/ratelimit.enabled", map[string]any{"revision": 0, "value": "false"}, &update); err != nil || update.Status != "pending" {
		t.Fatalf("修改设置未进入待应用状态: %+v %v", update.State, err)
	}
	var listed json.RawMessage
	if err = client.Get("/api/users", &listed); err != nil || bytes.Contains(listed, []byte(password)) || bytes.Contains(listed, []byte("argon2id")) {
		t.Fatalf("用户列表读取失败或泄露凭据: %v", err)
	}
	backup, err := filepath.Abs("snapshot.db")
	if err != nil {
		t.Fatal(err)
	}
	if err = client.Post("/api/database/backup", map[string]string{"path": backup}, nil); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(backup); err != nil || st.Size() == 0 {
		t.Fatalf("备份文件不存在或为空: %v", err)
	}
	stop()
	defer launch()()
	if err = client.Get("/api/settings", &update); err != nil || update.Status != "applied" || update.Effective["ratelimit.enabled"].Value != false {
		t.Fatalf("重启后没有应用保存的配置: %+v %v", update.State, err)
	}
}
