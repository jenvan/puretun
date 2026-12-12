package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/remote"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/session"
	"golang.org/x/crypto/ssh"
)

// startSSHTarget 启动一个最小 SSH 目标：口令认证 + PTY + 回显 shell。
func startSSHTarget(t *testing.T, password string) (string, ssh.PublicKey) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
		if string(pass) != password {
			return nil, fmt.Errorf("wrong password")
		}
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go func(raw net.Conn) {
				conn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
				if err != nil {
					_ = raw.Close()
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(reqs)
				for newCh := range chans {
					if newCh.ChannelType() != "session" {
						_ = newCh.Reject(ssh.UnknownChannelType, "only session")
						continue
					}
					ch, reqs, err := newCh.Accept()
					if err != nil {
						continue
					}
					go func(ch ssh.Channel, reqs <-chan *ssh.Request) {
						for req := range reqs {
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
						}
					}(ch, reqs)
					go func(ch ssh.Channel) { _, _ = io.Copy(ch, ch) }(ch)
				}
			}(raw)
		}
	}()
	return ln.Addr().String(), signer.PublicKey()
}

func wsDial(t *testing.T, serverURL, path, cookie, origin string) *websocket.Conn {
	t.Helper()
	u, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Scheme = "ws"
	if i := strings.IndexByte(path, '?'); i >= 0 {
		u.Path, u.RawQuery = path[:i], path[i+1:]
	} else {
		u.Path = path
	}
	opts := &websocket.DialOptions{HTTPHeader: http.Header{}}
	if cookie != "" {
		opts.HTTPHeader.Set("Cookie", cookie)
	}
	if origin != "" {
		opts.HTTPHeader.Set("Origin", origin)
	}
	conn, _, err := websocket.Dial(t.Context(), u.String(), opts)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	return conn
}

func readJSONFrame(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	typ, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("读帧失败: %v", err)
	}
	if typ != websocket.MessageText {
		t.Fatalf("期望文本帧，实际 %v", typ)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("解析帧失败: %v (%s)", err, data)
	}
	return out
}

func setupRemoteFixture(t *testing.T, protocol, targetAddr, password string) (baseURL, cookie, mappingID string, svc *service.Service, reg *session.Registry) {
	t.Helper()
	srv, svc, _, reg := newTestAPIWith(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute}, func(d *Deps) {
		d.Remote = remote.New(d.Service, nil)
	})
	if err := svc.CreateUser(t.Context(), model.User{Username: "alice"}, testPassword, false); err != nil {
		t.Fatal(err)
	}
	createUser(t, svc, "bob")
	in := service.MappingInput{Username: "alice", Name: "target", Protocol: protocol, TargetHost: "127.0.0.1", TargetPort: 22}
	if protocol == model.ProtocolHTTP {
		in.Subdomain = "x"
	}
	m, err := svc.CreateMapping(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	conn := session.NewConnSession("conn-"+m.ID, "alice", "127.0.0.1:1", time.Hour, nil)
	conn.SetConnCloser(func() error { return nil })
	if err := reg.Register(conn, 0); err != nil {
		t.Fatal(err)
	}
	b := session.NewBinding("bind-" + m.ID)
	b.Type = session.TunnelWebOnly
	b.Protocol = protocol
	b.MappingID = m.ID
	b.SetEnabled(true)
	b.SetDial(func(context.Context) (net.Conn, error) { return net.Dial("tcp", targetAddr) })
	if err := reg.AddBinding(conn.ID, b); err != nil {
		t.Fatal(err)
	}
	sess, token, err := svc.CreateWebSession(t.Context(), "alice", model.AuthFull, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	_ = sess
	return srv.URL, "puretun_session=" + token, m.ID, svc, reg
}

func TestRemoteSSHHostKeyTrustAuthAndEcho(t *testing.T) {
	targetAddr, targetKey := startSSHTarget(t, "target-password")
	base, cookie, mappingID, _, _ := setupRemoteFixture(t, model.ProtocolSSH, targetAddr, "target-password")

	// 首次连接：无已知指纹，只返回主机密钥后关闭。
	first := wsDial(t, base, "/api/ws/remote/"+mappingID, cookie, "")
	start := map[string]any{"type": "start", "username": "user", "password": "target-password", "cols": 80, "rows": 24}
	raw, _ := json.Marshal(start)
	if err := first.Write(t.Context(), websocket.MessageText, raw); err != nil {
		t.Fatal(err)
	}
	hostkey := readJSONFrame(t, first)
	if hostkey["type"] != "hostkey" || hostkey["fingerprint"] != ssh.FingerprintSHA256(targetKey) {
		t.Fatalf("主机密钥帧异常: %+v", hostkey)
	}
	_ = first.Close(websocket.StatusNormalClosure, "done")

	// 携带确认指纹重连：认证、PTY、回显。
	second := wsDial(t, base, "/api/ws/remote/"+mappingID, cookie, "")
	start["trust"] = ssh.FingerprintSHA256(targetKey)
	raw, _ = json.Marshal(start)
	if err := second.Write(t.Context(), websocket.MessageText, raw); err != nil {
		t.Fatal(err)
	}
	ready := readJSONFrame(t, second)
	if ready["type"] != "ready" {
		t.Fatalf("未收到 ready: %+v", ready)
	}
	if err := second.Write(t.Context(), websocket.MessageBinary, []byte("hello-m14\n")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	received := false
	for !received {
		typ, data, err := second.Read(ctx)
		if err != nil {
			t.Fatalf("读取回显失败: %v", err)
		}
		if typ == websocket.MessageBinary && strings.Contains(string(data), "hello-m14") {
			received = true
		}
	}
	_ = second.Write(t.Context(), websocket.MessageText, []byte(`{"type":"close"}`))
	_ = second.Close(websocket.StatusNormalClosure, "done")
}

func TestRemoteSSHAuthFailureAndHostKeyChange(t *testing.T) {
	targetAddr, targetKey := startSSHTarget(t, "target-password")
	base, cookie, mappingID, svc, _ := setupRemoteFixture(t, model.ProtocolSSH, targetAddr, "target-password")

	// 先完成一次信任，写入已知主机。
	conn := wsDial(t, base, "/api/ws/remote/"+mappingID, cookie, "")
	raw, _ := json.Marshal(map[string]any{"type": "start", "username": "user", "password": "target-password", "trust": ssh.FingerprintSHA256(targetKey)})
	_ = conn.Write(t.Context(), websocket.MessageText, raw)
	frame := readJSONFrame(t, conn)
	if frame["type"] != "ready" {
		t.Fatalf("首次信任后应 ready: %+v", frame)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "done")

	// 错误口令：主机密钥已信任，直接进入认证失败。
	bad := wsDial(t, base, "/api/ws/remote/"+mappingID, cookie, "")
	raw, _ = json.Marshal(map[string]any{"type": "start", "username": "user", "password": "wrong", "trust": ssh.FingerprintSHA256(targetKey)})
	_ = bad.Write(t.Context(), websocket.MessageText, raw)
	frame = readJSONFrame(t, bad)
	if frame["type"] != "error" || frame["code"] != "auth_failed" {
		t.Fatalf("错误口令应返回 auth_failed: %+v", frame)
	}
	_ = bad.Close(websocket.StatusNormalClosure, "done")

	// 指纹变化：篡改已知主机后连接被阻断。
	if err := svc.SaveKnownHost(t.Context(), model.SSHKnownHost{
		Username: "alice", MappingID: mappingID, TargetHost: "127.0.0.1", TargetPort: 22,
		KeyType: "ssh-ed25519", Fingerprint: "SHA256:changed", PublicKey: "x",
	}); err != nil {
		t.Fatal(err)
	}
	changed := wsDial(t, base, "/api/ws/remote/"+mappingID, cookie, "")
	raw, _ = json.Marshal(map[string]any{"type": "start", "username": "user", "password": "target-password"})
	_ = changed.Write(t.Context(), websocket.MessageText, raw)
	frame = readJSONFrame(t, changed)
	if frame["type"] != "hostkey" || frame["changed"] != true {
		t.Fatalf("指纹变化应阻断: %+v", frame)
	}
	_ = changed.Close(websocket.StatusNormalClosure, "done")

	// 用户明确确认替换指纹后可继续连接，并更新记录。
	replaced := wsDial(t, base, "/api/ws/remote/"+mappingID, cookie, "")
	raw, _ = json.Marshal(map[string]any{"type": "start", "username": "user", "password": "target-password", "trust": ssh.FingerprintSHA256(targetKey), "replace_hostkey": true})
	_ = replaced.Write(t.Context(), websocket.MessageText, raw)
	frame = readJSONFrame(t, replaced)
	if frame["type"] != "ready" {
		t.Fatalf("确认替换指纹后应可连接: %+v", frame)
	}
	_ = replaced.Close(websocket.StatusNormalClosure, "done")
}

func TestRemoteVNCBridgeAndAccessControl(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) { _, _ = io.Copy(c, c) }(c)
		}
	}()
	base, cookie, mappingID, svc, _ := setupRemoteFixture(t, model.ProtocolVNC, echo.Addr().String(), "")

	conn := wsDial(t, base, "/api/ws/vnc/"+mappingID, cookie, "")
	if err := conn.Write(t.Context(), websocket.MessageBinary, []byte("rfb-bytes")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	typ, data, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || string(data) != "rfb-bytes" {
		t.Fatalf("VNC 二进制桥接异常: %v %q", err, data)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "done")

	// 跨用户：bob 不能访问 alice 的映射。
	_, bobToken, err := svc.CreateWebSession(t.Context(), "bob", model.AuthFull, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	u2, _ := url.Parse(base)
	u2.Scheme = "ws"
	u2.Path = "/api/ws/vnc/" + mappingID
	if _, _, err := websocket.Dial(t.Context(), u2.String(), &websocket.DialOptions{HTTPHeader: http.Header{
		"Cookie": {"puretun_session=" + bobToken},
	}}); err == nil {
		t.Fatalf("跨用户 WebSocket 应被拒绝")
	}

	// 跨源 Origin 被拒绝。
	u, _ := url.Parse(base)
	u.Scheme = "ws"
	u.Path = "/api/ws/vnc/" + mappingID
	_, _, err = websocket.Dial(t.Context(), u.String(), &websocket.DialOptions{HTTPHeader: http.Header{
		"Cookie": {cookie}, "Origin": {"https://evil.test"},
	}})
	if err == nil {
		t.Fatalf("跨源 WebSocket 应被拒绝")
	}
}
