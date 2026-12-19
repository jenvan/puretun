package sshd

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/model"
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

// 测试启动框架：返回 server addr + cleanup + 用户/公钥/映射条目（运行时可改）。
type harness struct {
	addr        string
	registry    *session.Registry
	router      *httpproxy.Router
	users       map[string]*model.User
	keys        map[string]map[string]bool
	mappingKeys map[string]string
	mappings    map[string]*model.Mapping
	maxConns    int
	allowEgress bool
	mu          sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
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
		addr:        freeAddr(t),
		registry:    session.NewRegistry(),
		router:      httpproxy.NewRouter(),
		users:       map[string]*model.User{},
		keys:        map[string]map[string]bool{},
		mappingKeys: map[string]string{},
		mappings:    map[string]*model.Mapping{},
		maxConns:    8,
		allowEgress: true,
		done:        make(chan struct{}),
	}
	limiter := ratelimit.New(rl)
	pool := tcpproxy.New(40000, 40500, []int{80, 443, 8080, 8443})
	router := h.router
	srv, err := NewServer(Options{
		Listen:          h.addr,
		HostKey:         signer,
		RootDomain:      "tunnel.example.com",
		SubdomainLength: 6,
		HTTPSEnabled:    true,
		DefaultTTL:      func() time.Duration { return time.Minute },
		Registry:        h.registry,
		Limiter:         limiter,
		PasswordAuth: func(username, password string) *model.User {
			if password == "" {
				return nil
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.users[username]
		},
		KeyAuth: func(username, fingerprint string) *model.User {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.keys[username][fingerprint] {
				return h.users[username]
			}
			return nil
		},
		MappingKeyAuth: func(username, fingerprint string) *model.Mapping {
			h.mu.Lock()
			defer h.mu.Unlock()
			id, ok := h.mappingKeys[fingerprint]
			if !ok {
				return nil
			}
			m, ok := h.mappings[id]
			if !ok || m.Username != username || !m.Enabled {
				return nil
			}
			copied := *m
			return &copied
		},
		UserByUsername: func(username string) *model.User {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.users[username]
		},
		MaxConnections: func(model.User) int {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.maxConns
		},
		AllowTCP: func(model.User) bool { return true },
		AllowEgress: func(model.User) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.allowEgress
		},
		Mapping: func(id string) (*model.Mapping, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			m, ok := h.mappings[id]
			if !ok {
				return nil, errors.New("mapping not found")
			}
			copied := *m
			return &copied, nil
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

func (h *harness) addUser(username string, duration time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.users[username] = &model.User{Username: username, PasswordHash: username, Duration: duration}
}

func (h *harness) addKey(username string, key ssh.PublicKey) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.keys[username] == nil {
		h.keys[username] = map[string]bool{}
	}
	h.keys[username][ssh.FingerprintSHA256(key)] = true
}

func (h *harness) addMapping(m model.Mapping) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.mappings[m.ID] = &m
}

func (h *harness) addMappingKey(mappingID string, key ssh.PublicKey) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.mappingKeys[ssh.FingerprintSHA256(key)] = mappingID
}

func dialClientKey(t *testing.T, addr, username string, key ssh.Signer) (*ssh.Client, error) {
	t.Helper()
	cfg := &ssh.ClientConfig{
		User:            username,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(key)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         3 * time.Second,
	}
	return ssh.Dial("tcp", addr, cfg)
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

func TestPasswordAuthAcceptsValidUser(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addUser("good-token", 0)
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

func TestUserMayOpenMultipleConnections(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addUser("multi", 0)
	c1, err := dialClient(t, h.addr, "multi")
	if err != nil {
		t.Fatalf("first dial: %v", err)
	}
	defer c1.Close()
	c2, err := dialClient(t, h.addr, "multi")
	if err != nil {
		t.Fatalf("second dial: %v", err)
	}
	defer c2.Close()
	deadline := time.Now().Add(time.Second)
	for h.registry.ConnectionCount("multi") < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := h.registry.ConnectionCount("multi"); n != 2 {
		t.Fatalf("同一用户应有 2 条连接，实际 %d", n)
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
	h.addUser("echo-tok", 0)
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
	}{"http", 0}))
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
	if !strings.HasPrefix(line, "HTTP tunnel: http://") || !strings.Contains(line, "tunnel.example.com") {
		t.Fatalf("HTTP 回显内容不符: %q", line)
	}
}

func TestTcpForwardRoundTrip(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addUser("tcp-tok", 0)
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
	h.addUser("nz", 0)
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
	h.addUser("egress-tok", 0)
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
	h.addUser("no-egress", 0)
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
	h.addUser("fwd-first", 0)
	client, err := dialClient(t, h.addr, "fwd-first")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	// 1. 先发 tcpip-forward（此时 session channel 还没开）
	ok, _, err := client.SendRequest("tcpip-forward", true, ssh.Marshal(struct {
		BindAddr string
		BindPort uint32
	}{"http", 0}))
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
	h.addUser("policy", 0)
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

func TestPublicKeyAuth(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addUser("key-user", 0)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	h.addKey("key-user", signer.PublicKey())

	client, err := dialClientKey(t, h.addr, "key-user", signer)
	if err != nil {
		t.Fatalf("公钥认证失败: %v", err)
	}
	defer client.Close()

	// 未登记的另一把密钥不得通过。
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	other, _ := ssh.NewSignerFromKey(otherPriv)
	if _, err := dialClientKey(t, h.addr, "key-user", other); err == nil {
		t.Fatalf("未登记公钥应被拒绝")
	}
}

func TestNamedMappingHTTPBinding(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addUser("alice", 0)
	const mappingID = "mp-abcdefghij"
	h.addMapping(model.Mapping{ID: mappingID, Username: "alice", Name: "web", Protocol: model.ProtocolHTTP, Subdomain: "alice", Enabled: true})

	client, err := dialClient(t, h.addr, "alice")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	defer sess.Close()
	stderr, _ := sess.StderrPipe()

	ok, reply, err := client.SendRequest("tcpip-forward", true, ssh.Marshal(struct {
		BindAddr string
		BindPort uint32
	}{mappingID, 0}))
	if err != nil || !ok {
		t.Fatalf("命名映射绑定失败: ok=%v err=%v", ok, err)
	}
	if port := binary.BigEndian.Uint32(reply); port != 443 {
		t.Fatalf("HTTPS 已启用时应回复 443，实际 %d", port)
	}
	line, err := readLine(stderr, 2*time.Second)
	if err != nil || !strings.Contains(line, "HTTP tunnel: https://alice.tunnel.example.com") {
		t.Fatalf("回显不符: %q %v", line, err)
	}
	deadline := time.Now().Add(time.Second)
	for !h.registry.MappingOnline(mappingID) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !h.registry.MappingOnline(mappingID) {
		t.Fatalf("映射未标记在线")
	}

	// 在线改子域应即时切换网关路由。
	if !h.registry.UpdateMappingSubdomain(mappingID, "alice2") {
		t.Fatalf("在线改子域失败")
	}
	if h.router.Has("alice") || !h.router.Has("alice2") {
		t.Fatalf("网关路由未随子域切换")
	}

	// 同一映射第二个有效绑定必须被拒绝。
	second, err := dialClient(t, h.addr, "alice")
	if err != nil {
		t.Fatalf("second dial: %v", err)
	}
	defer second.Close()
	if ok, _, _ := second.SendRequest("tcpip-forward", true, ssh.Marshal(struct {
		BindAddr string
		BindPort uint32
	}{mappingID, 0})); ok {
		t.Fatalf("重复绑定应被拒绝")
	}

	// 客户端断开后映射回到离线，但持久记录仍在。
	_ = client.Close()
	deadline = time.Now().Add(2 * time.Second)
	for h.registry.MappingOnline(mappingID) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if h.registry.MappingOnline(mappingID) {
		t.Fatalf("断线后映射仍在线")
	}
}

func TestWebOnlyMappingLogicalPort(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addUser("bob", 0)
	const mappingID = "mp-sshwebonly"
	h.addMapping(model.Mapping{ID: mappingID, Username: "bob", Name: "ssh", Protocol: model.ProtocolSSH, TCPMode: model.TCPModeNone, Enabled: true})

	client, err := dialClient(t, h.addr, "bob")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	ok, reply, err := client.SendRequest("tcpip-forward", true, ssh.Marshal(struct {
		BindAddr string
		BindPort uint32
	}{mappingID, 0}))
	if err != nil || !ok {
		t.Fatalf("Web-only 绑定失败: ok=%v err=%v", ok, err)
	}
	port := int(binary.BigEndian.Uint32(reply))
	if port < 60000 || port > 60999 {
		t.Fatalf("逻辑端口应在 Web-only 区间，实际 %d", port)
	}
	if _, ok := h.registry.LookupByLogicalPort(port); !ok {
		t.Fatalf("逻辑端口索引缺失")
	}
	// 不得额外创建公网监听。
	if _, ok := h.registry.LookupByPort(port); ok {
		t.Fatalf("Web-only 映射不应占用公网端口索引")
	}
}

func TestUnknownMappingRejected(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addUser("carol", 0)
	client, err := dialClient(t, h.addr, "carol")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	if ok, _, _ := client.SendRequest("tcpip-forward", true, ssh.Marshal(struct {
		BindAddr string
		BindPort uint32
	}{"mp-not-exist", 0})); ok {
		t.Fatalf("未知映射应被拒绝")
	}
}

func TestDisabledMappingRejectsHTTP(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.addUser("dana", 0)
	const mappingID = "mp-disabled"
	h.addMapping(model.Mapping{ID: mappingID, Username: "dana", Name: "web", Protocol: model.ProtocolHTTP, Subdomain: "dana", Enabled: false})

	client, err := dialClient(t, h.addr, "dana")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	if ok, _, _ := client.SendRequest("tcpip-forward", true, ssh.Marshal(struct {
		BindAddr string
		BindPort uint32
	}{mappingID, 0})); !ok {
		t.Fatalf("停用映射仍应允许绑定，等待重新开启")
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://dana.tunnel.example.com/", nil)
	req.Host = "dana.tunnel.example.com"
	h.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("停用映射应返回 503，实际 %d", rec.Code)
	}
}

func TestConnectionQuota(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.mu.Lock()
	h.maxConns = 1
	h.mu.Unlock()
	h.addUser("quota", 0)
	first, err := dialClient(t, h.addr, "quota")
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	defer first.Close()
	deadline := time.Now().Add(time.Second)
	for h.registry.ConnectionCount("quota") == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := dialClient(t, h.addr, "quota"); err == nil {
		// 握手可能已完成后再被服务端关闭，等待注册结果确认配额生效。
		time.Sleep(100 * time.Millisecond)
	}
	if n := h.registry.ConnectionCount("quota"); n != 1 {
		t.Fatalf("配额应只保留 1 条连接，实际 %d", n)
	}
}

func TestDirectTCPIPRequiresUserAuthorization(t *testing.T) {
	h := newHarness(t, ratelimit.Config{})
	h.mu.Lock()
	h.allowEgress = false
	h.mu.Unlock()
	h.addUser("no-egress-user", 0)
	client, err := dialClient(t, h.addr, "no-egress-user")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Dial("tcp", "127.0.0.1:1"); err == nil {
		t.Fatalf("用户未获出站授权时 direct-tcpip 应被拒绝")
	}
}

func TestMappingSSHLocalForwardOwnerAndMappingKey(t *testing.T) {
	h := newHarnessWithEgress(t, ratelimit.Config{}, false)
	h.addUser("owner", 0)
	h.addUser("other", 0)
	const mappingID = "mp-ownerlocal"
	h.addMapping(model.Mapping{ID: mappingID, Username: "owner", Name: "db", Protocol: model.ProtocolTCP, TCPMode: model.TCPModeAuto, TCPAccess: model.TCPAccessSSH, TargetHost: "db", TargetPort: 3306, Enabled: true})

	// 发布端只建立 tcpip-forward；-L 访问会通过映射 ID 复用这条反向绑定。
	publisher, err := dialClient(t, h.addr, "owner")
	if err != nil {
		t.Fatalf("publisher dial: %v", err)
	}
	defer publisher.Close()
	if ok, _, err := publisher.SendRequest("tcpip-forward", true, ssh.Marshal(struct {
		BindAddr string
		BindPort uint32
	}{mappingID, 0})); err != nil || !ok {
		t.Fatalf("publisher forward failed: ok=%v err=%v", ok, err)
	}
	binding, ok := h.registry.LookupByMapping(mappingID)
	if !ok {
		t.Fatalf("SSH 访问映射未上线")
	}
	if binding.Port != 0 {
		t.Fatalf("SSH 访问方式不应分配公网端口，实际 %d", binding.Port)
	}

	// 测试用 echo 目标，替代真实客户端 forwarded-tcpip 链路。
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("echo listen: %v", err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				_, _ = io.Copy(c, c)
				_ = c.Close()
			}(c)
		}
	}()
	binding.SetDial(func(context.Context) (net.Conn, error) { return net.Dial("tcp", echo.Addr().String()) })

	owner, err := dialClient(t, h.addr, "owner")
	if err != nil {
		t.Fatalf("owner dial: %v", err)
	}
	defer owner.Close()
	conn, err := owner.Dial("tcp", mappingID+":3306")
	if err != nil {
		t.Fatalf("owner 本地转发失败: %v", err)
	}
	if _, err := conn.Write([]byte("owner-ok")); err != nil {
		t.Fatalf("owner write: %v", err)
	}
	buf := make([]byte, len("owner-ok"))
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "owner-ok" {
		t.Fatalf("owner echo 失败: %q %v", buf, err)
	}
	_ = conn.Close()

	// 所有者自己的账号公钥同样可以通过 -L 访问，无需映射级密钥。
	_, ownerPriv, _ := ed25519.GenerateKey(rand.Reader)
	ownerSigner, _ := ssh.NewSignerFromKey(ownerPriv)
	h.addKey("owner", ownerSigner.PublicKey())
	ownerKeyClient, err := dialClientKey(t, h.addr, "owner", ownerSigner)
	if err != nil {
		t.Fatalf("owner key auth: %v", err)
	}
	defer ownerKeyClient.Close()
	okc, err := ownerKeyClient.Dial("tcp", mappingID+":3306")
	if err != nil {
		t.Fatalf("owner key local forward: %v", err)
	}
	if _, err := okc.Write([]byte("ownkey")); err != nil {
		t.Fatalf("owner key write: %v", err)
	}
	ownerKeyBuf := make([]byte, len("ownkey"))
	if _, err := io.ReadFull(okc, ownerKeyBuf); err != nil || string(ownerKeyBuf) != "ownkey" {
		t.Fatalf("owner key echo 失败: %q %v", ownerKeyBuf, err)
	}
	_ = okc.Close()

	// 其他账号即使知道映射 ID，也不能访问。
	other, err := dialClient(t, h.addr, "other")
	if err != nil {
		t.Fatalf("other dial: %v", err)
	}
	defer other.Close()
	if c, err := other.Dial("tcp", mappingID+":3306"); err == nil {
		_ = c.Close()
		t.Fatalf("其他用户不应能访问该映射")
	}

	// 映射级访问密钥：可以访问该映射，不能访问该用户的其他映射。
	_, mappingPriv, _ := ed25519.GenerateKey(rand.Reader)
	mappingSigner, _ := ssh.NewSignerFromKey(mappingPriv)
	h.addMappingKey(mappingID, mappingSigner.PublicKey())
	shared, err := dialClientKey(t, h.addr, "owner", mappingSigner)
	if err != nil {
		t.Fatalf("映射密钥认证失败: %v", err)
	}
	defer shared.Close()
	sc, err := shared.Dial("tcp", mappingID+":3306")
	if err != nil {
		t.Fatalf("映射密钥本地转发失败: %v", err)
	}
	if _, err := sc.Write([]byte("key-ok")); err != nil {
		t.Fatalf("key write: %v", err)
	}
	keyBuf := make([]byte, len("key-ok"))
	if _, err := io.ReadFull(sc, keyBuf); err != nil || string(keyBuf) != "key-ok" {
		t.Fatalf("key echo 失败: %q %v", keyBuf, err)
	}
	_ = sc.Close()

	const otherMappingID = "mp-otherlocal"
	h.addMapping(model.Mapping{ID: otherMappingID, Username: "owner", Name: "other", Protocol: model.ProtocolTCP, TCPMode: model.TCPModeAuto, TCPAccess: model.TCPAccessSSH, TargetHost: "db", TargetPort: 3307, Enabled: true})
	if c, err := shared.Dial("tcp", otherMappingID+":3307"); err == nil {
		_ = c.Close()
		t.Fatalf("映射密钥不应能访问其他映射")
	}

	// 映射密钥会话不能通过 -R 在线发布新映射。
	if ok, _, err := shared.SendRequest("tcpip-forward", true, ssh.Marshal(struct {
		BindAddr string
		BindPort uint32
	}{"http", 0})); err != nil || ok {
		t.Fatalf("映射密钥不应能发起 tcpip-forward: ok=%v err=%v", ok, err)
	}
}
