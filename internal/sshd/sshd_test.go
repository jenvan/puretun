package sshd

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/config"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	tcpproxy "github.com/jenvan/puretun/internal/proxy/tcp"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/util/ratelimit"
	"golang.org/x/crypto/ssh"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free addr: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func writeHostKey(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "hk")
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("genkey: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := writeFile(path, pem.EncodeToMemory(block)); err != nil {
		t.Fatalf("write: %v", err)
	}
	return path
}

func writeFile(path string, data []byte) error {
	f, err := openWrite(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(data)
	return err
}

// openWrite 在 0600 模式下创建文件；写在测试内避免引入额外依赖。
func openWrite(path string) (io.WriteCloser, error) {
	return osCreate(path)
}

// 测试启动框架：返回 server addr + cleanup + token 条目（运行时可改）。
type harness struct {
	addr     string
	registry *session.Registry
	tokens   map[string]*config.AccountEntry
	mu       sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
}

func newHarness(t *testing.T, rl ratelimit.Config) *harness {
	return newHarnessWithEgress(t, rl, true)
}

func newHarnessWithEgress(t *testing.T, rl ratelimit.Config, egress bool) *harness {
	t.Helper()
	signer, err := LoadOrCreateHostKey(writeHostKey(t))
	if err != nil {
		t.Fatalf("hostkey: %v", err)
	}
	h := &harness{
		addr:     freeAddr(t),
		registry: session.NewRegistry(),
		tokens:   map[string]*config.AccountEntry{},
		done:     make(chan struct{}),
	}
	limiter := ratelimit.New(rl)
	pool := tcpproxy.New(40000, 40500, []int{80, 443, 8080, 8443})
	router := httpproxy.NewRouter()
	srv, err := NewServer(Options{
		Listen:          h.addr,
		HostKey:         signer,
		HTTPPorts:       []int{80, 443, 8080, 8443},
		RootDomain:      "tunnel.example.com",
		SubdomainLength: 6,
		DefaultTTL:      time.Minute,
		Registry:        h.registry,
		Limiter:         limiter,
		AccountAuth: func(account, password string) *config.AccountEntry {
			if password == "" {
				return nil
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.tokens[account]
		},
		AccountByName: func(account string) *config.AccountEntry {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.tokens[account]
		},
		TCPPool:    pool,
		HTTPRouter: router,
		Logger:     slog.New(slog.DiscardHandler),

		EgressEnabled:     egress,
		EgressDialTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	go func() {
		_ = srv.Start(ctx)
		limiter.Close()
		close(h.done)
	}()
	// 等待端口就绪
	for i := 0; i < 50; i++ {
		c, err := net.DialTimeout("tcp", h.addr, 50*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Cleanup(func() {
		cancel()
		_ = srv.Close()
		<-h.done
	})
	return h
}

func (h *harness) addToken(account string, duration time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tokens[account] = &config.AccountEntry{Account: account, ValueHash: account, Duration: duration}
}

func dialClient(t *testing.T, addr, token string) (*ssh.Client, error) {
	t.Helper()
	cfg := &ssh.ClientConfig{
		User:            token,
		Auth:            []ssh.AuthMethod{ssh.Password("ignored")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         3 * time.Second,
	}
	return ssh.Dial("tcp", addr, cfg)
}

func TestPasswordAuthAcceptsValidToken(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addToken("good-token", 0)
	client, err := dialClient(t, h.addr, "good-token")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	// 等服务端完成 Register（异步）
	deadline := time.Now().Add(time.Second)
	for h.registry.Count() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if h.registry.Count() != 1 {
		t.Fatalf("registry 应有 1 条会话")
	}
}

func TestPasswordAuthRejectsUnknownToken(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	if _, err := dialClient(t, h.addr, "nope"); err == nil {
		t.Fatalf("应认证失败")
	}
}

func TestTokenSingleUse(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addToken("solo", 0)
	c1, err := dialClient(t, h.addr, "solo")
	if err != nil {
		t.Fatalf("first dial: %v", err)
	}
	defer c1.Close()
	if _, err := dialClient(t, h.addr, "solo"); err == nil {
		t.Fatalf("第二次应被拒绝")
	}
}

func TestRateLimit(t *testing.T) {
	h := newHarness(t, ratelimit.Config{
		Enabled: true, Window: time.Minute, MaxAttempts: 2, BanDuration: time.Minute,
	})
	for i := 0; i < 2; i++ {
		_, _ = dialClient(t, h.addr, "bad")
	}
	if _, err := dialClient(t, h.addr, "bad"); err == nil {
		t.Fatalf("第 3 次应被频控拒绝")
	}
}

func TestTcpipForwardEcho(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addToken("echo-tok", 0)
	client, err := dialClient(t, h.addr, "echo-tok")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	defer sess.Close()
	stderr, err := sess.StderrPipe()
	if err != nil {
		t.Fatalf("stderr pipe: %v", err)
	}

	// HTTP 端口 → 服务端分配子域并回 success
	ok, _, err := client.SendRequest("tcpip-forward", true, ssh.Marshal(struct {
		BindAddr string
		BindPort uint32
	}{"0.0.0.0", 80}))
	if err != nil {
		t.Fatalf("send forward: %v", err)
	}
	if !ok {
		t.Fatalf("HTTP 模式应回 success")
	}
	line, err := readLine(stderr, 2*time.Second)
	if err != nil {
		t.Fatalf("read stderr: %v", err)
	}
	if !strings.HasPrefix(line, "HTTP tunnel: https://") || !strings.Contains(line, "tunnel.example.com") {
		t.Fatalf("HTTP 回显内容不符: %q", line)
	}
}

func TestTcpForwardRoundTrip(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addToken("tcp-tok", 0)
	client, err := dialClient(t, h.addr, "tcp-tok")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	sess, _ := client.NewSession()
	defer sess.Close()
	stderr, _ := sess.StderrPipe()

	listener, err := client.Listen("tcp", "0.0.0.0:0") // BindPort=0 → 服务端动态分配
	if err != nil {
		t.Fatalf("client listen: %v", err)
	}
	// 不 defer Close — client.Close() 会携带关闭。
	// 显式 defer 会在 client 已死的 mux 上 SendRequest 卡死。

	// 从 stderr 取出 "TCP tunnel: <root>:<port>"
	line, err := readLine(stderr, 2*time.Second)
	if err != nil {
		t.Fatalf("read stderr: %v", err)
	}
	if !strings.HasPrefix(line, "TCP tunnel:") {
		t.Fatalf("回显不符: %q", line)
	}
	addr := strings.TrimSpace(strings.TrimPrefix(line, "TCP tunnel:"))
	_, portStr, _ := net.SplitHostPort(addr)

	// 客户端侧 echo 服务
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				_, _ = io.Copy(c, c)
				_ = c.Close()
			}(c)
		}
	}()

	// 外部连接到 127.0.0.1:<port>
	conn, err := net.Dial("tcp", "127.0.0.1:"+portStr)
	if err != nil {
		t.Fatalf("dial allocated port: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf) != "ping" {
		t.Fatalf("echo 不匹配: %q", buf)
	}

	// 客户端断开 → 端口应释放
	_ = client.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+portStr, 100*time.Millisecond)
		if err != nil {
			return // 端口已释放
		}
		_ = c.Close()
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("断开 2s 后端口仍可连，未释放")
}

func TestTcpForwardRejectsNonZeroPortNotInAllowedList(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addToken("nz", 0)
	client, err := dialClient(t, h.addr, "nz")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	// 无 AllowedPorts，非零端口应被拒绝（协议限制：客户端 listener 已注册在请求端口，无法 fallback）
	if _, err := client.Listen("tcp", "0.0.0.0:15555"); err == nil {
		t.Fatalf("非 0 BindPort 且无 AllowedPorts 应被拒绝")
	}
}

func TestDirectTCPIPRoundTrip(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addToken("egress-tok", 0)
	client, err := dialClient(t, h.addr, "egress-tok")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	// 本地 echo server 作为「目标公网地址」
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				_, _ = io.Copy(c, c)
				_ = c.Close()
			}(c)
		}
	}()

	// 通过 SSH 客户端发起 direct-tcpip（等价于 ssh -D 的 SOCKS 出站）
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	conn, err := client.Dial("tcp", net.JoinHostPort(host, portStr))
	if err != nil {
		t.Fatalf("client dial: %v", err)
	}
	defer conn.Close()

	if _, err := conn.Write([]byte("hello-egress")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, len("hello-egress"))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf) != "hello-egress" {
		t.Fatalf("echo 不匹配: %q", buf)
	}
	_ = conn.Close()

	// 出站流量应挂到一条 egress binding 上（连接关闭后 io.Copy 收尾并累计字节）
	deadline := time.Now().Add(2 * time.Second)
	var sawEgress bool
	for time.Now().Before(deadline) {
		var egress *session.TunnelBinding
		count := 0
		for _, s := range h.registry.Snapshot() {
			for _, b := range s.Bindings() {
				if b.Type.String() == "egress" {
					count++
					egress = b
				}
			}
		}
		if count == 1 && egress != nil && egress.BytesIn.Load() > 0 && egress.BytesOut.Load() > 0 {
			sawEgress = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !sawEgress {
		t.Fatalf("egress binding 未注册或流量未统计")
	}
}

func TestDirectTCPIPDisabled(t *testing.T) {
	h := newHarnessWithEgress(t, ratelimit.Config{}, false)
	h.addToken("no-egress", 0)
	client, err := dialClient(t, h.addr, "no-egress")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	// egress 关闭时，direct-tcpip 应被服务端拒绝
	if _, err := client.Dial("tcp", "127.0.0.1:1"); err == nil {
		t.Fatalf("egress 关闭时 direct-tcpip 应被拒绝")
	}
}

func readLine(r io.Reader, timeout time.Duration) (string, error) {
	type res struct {
		line string
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		br := bufio.NewReader(r)
		s, err := br.ReadString('\n')
		ch <- res{s, err}
	}()
	select {
	case r := <-ch:
		return strings.TrimRight(r.line, "\r\n"), r.err
	case <-time.After(timeout):
		return "", errors.New("timeout")
	}
}

// TestEchoForwardBeforeSession 模拟真实 OpenSSH：tcpip-forward 先于 session channel。
func TestEchoForwardBeforeSession(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addToken("fwd-first", 0)
	client, err := dialClient(t, h.addr, "fwd-first")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	// 1. 先发 tcpip-forward（此时 session channel 还没开）
	ok, _, err := client.SendRequest("tcpip-forward", true, ssh.Marshal(struct {
		BindAddr string
		BindPort uint32
	}{"0.0.0.0", 80}))
	if err != nil || !ok {
		t.Fatalf("forward failed: %v ok=%v", err, ok)
	}

	// 2. 再开 session channel（模拟 shell 请求）
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	defer sess.Close()
	stderr, _ := sess.StderrPipe()

	// 3. pending 消息应已 flush 到 stderr
	line, err := readLine(stderr, 2*time.Second)
	if err != nil {
		t.Fatalf("未收到回显: %v", err)
	}
	if !strings.Contains(line, "HTTP tunnel:") {
		t.Fatalf("回显内容不符: %q", line)
	}
}

// TestSessionRequestPolicy 校验 session channel 请求策略：
// 只接受 shell（保持连接 + stderr 回显，R-21），pty-req / exec 等交互式请求一律拒绝。
func TestSessionRequestPolicy(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addToken("policy", 0)
	client, err := dialClient(t, h.addr, "policy")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	ch, reqs, err := client.OpenChannel("session", nil)
	if err != nil {
		t.Fatalf("open session channel: %v", err)
	}
	defer ch.Close()
	go ssh.DiscardRequests(reqs)

	ptyPayload := ssh.Marshal(struct {
		Term                         string
		Columns, Rows, Width, Height uint32
		Modes                        string
	}{Term: "xterm", Columns: 80, Rows: 24})

	cases := []struct {
		name    string
		payload []byte
		want    bool
	}{
		{"pty-req", ptyPayload, false},
		{"exec", ssh.Marshal(struct{ Command string }{Command: "true"}), false},
		{"shell", nil, true},
	}
	for _, tc := range cases {
		ok, err := ch.SendRequest(tc.name, true, tc.payload)
		if err != nil {
			t.Fatalf("%s 发送失败: %v", tc.name, err)
		}
		if ok != tc.want {
			t.Fatalf("%s 期望 accept=%v，实际 accept=%v", tc.name, tc.want, ok)
		}
	}
}
