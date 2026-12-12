package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/remote"
)

type testRDCleanPath struct {
	Version     int    `asn1:"explicit,tag:0"`
	Destination string `asn1:"explicit,tag:2,optional,utf8"`
	X224PDU     []byte `asn1:"explicit,tag:6,optional"`
}

func startRDPTarget(t *testing.T) (string, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "puretun-mock-rdp"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
	fingerprint := remoteFingerprint(der)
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
				defer raw.Close()
				head := make([]byte, 4)
				if _, err := io.ReadFull(raw, head); err != nil {
					return
				}
				n := int(head[2])<<8 | int(head[3])
				if n < 4 || n > 512 {
					return
				}
				if _, err := io.ReadFull(raw, make([]byte, n-4)); err != nil {
					return
				}
				// X.224 Connection Confirm + RDP_NEG_RSP（选择 SSL|HYBRID|HYBRID_EX）。
				if _, err := raw.Write([]byte{
					0x03, 0x00, 0x00, 0x13,
					0x0e, 0xd0, 0x00, 0x00, 0x12, 0x34, 0x00,
					0x02, 0x00, 0x08, 0x00, 0x0b, 0x00, 0x00, 0x00,
				}); err != nil {
					return
				}
				tlsConn := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{cert}})
				if err := tlsConn.Handshake(); err != nil {
					return
				}
				_, _ = io.Copy(tlsConn, tlsConn)
			}(raw)
		}
	}()
	return ln.Addr().String(), fingerprint
}

func remoteFingerprint(der []byte) string {
	return remote.FingerprintForTest(der)
}

func makeRDPRequest(t *testing.T) []byte {
	t.Helper()
	x224 := []byte{
		0x03, 0x00, 0x00, 0x13,
		0x0e, 0xe0, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x01, 0x00, 0x08, 0x00, 0x0b, 0x00, 0x00, 0x00,
	}
	raw, err := asn1.Marshal(testRDCleanPath{Version: 3390, Destination: "127.0.0.1:3389", X224PDU: x224})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func readRDPResponse(t *testing.T, conn *websocket.Conn) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var buf []byte
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("读取 RDCleanPath 应答失败: %v", err)
		}
		if typ != websocket.MessageBinary {
			continue
		}
		buf = append(buf, data...)
		if len(buf) >= 2 {
			lb := buf[1]
			total := 0
			if lb < 0x80 {
				total = 2 + int(lb)
			} else {
				n := int(lb & 0x7f)
				if len(buf) < 2+n {
					continue
				}
				length := 0
				for i := 0; i < n; i++ {
					length = length<<8 | int(buf[2+i])
				}
				total = 2 + n + length
			}
			if len(buf) >= total {
				return buf[:total]
			}
		}
	}
}

func TestRDPCertificateProbeAndSession(t *testing.T) {
	targetAddr, fingerprint := startRDPTarget(t)
	base, cookie, mappingID, _, _ := setupRemoteFixture(t, model.ProtocolRDP, targetAddr, "")

	// 探测证书：首次未知。
	var probe map[string]any
	probeStatus, probeBody := getJSONWithCookie(t, base, "/api/mappings/"+mappingID+"/rdp-certificate", cookie, &probe)
	if probeStatus != 200 {
		t.Fatalf("证书探测失败: %d %s", probeStatus, probeBody)
	}
	if probe["fingerprint"] != fingerprint || probe["known"] != false || probe["changed"] != false {
		t.Fatalf("首次探测结果异常: %+v", probe)
	}

	// 未确认证书时连接被拒绝（返回 RDCleanPath 错误 PDU）。
	unconfirmed := wsDial(t, base, "/api/ws/rdp/"+mappingID, cookie, "")
	_ = unconfirmed.Write(t.Context(), websocket.MessageBinary, makeRDPRequest(t))
	resp := readRDPResponse(t, unconfirmed)
	if len(resp) == 0 {
		t.Fatalf("缺少错误应答")
	}
	_ = unconfirmed.Close(websocket.StatusNormalClosure, "done")

	// 确认指纹后建立会话：收到 X.224 CC、证书链与 server_addr，之后可双向传字节。
	conn := wsDial(t, base, "/api/ws/rdp/"+mappingID+"?trust="+url.QueryEscape(fingerprint), cookie, "")
	_ = conn.Write(t.Context(), websocket.MessageBinary, makeRDPRequest(t))
	response := readRDPResponse(t, conn)
	var parsed struct {
		Version    int      `asn1:"explicit,tag:0"`
		X224       []byte   `asn1:"explicit,tag:6,optional"`
		CertChain  [][]byte `asn1:"explicit,tag:7,optional"`
		ServerAddr string   `asn1:"explicit,tag:9,optional,utf8"`
	}
	if _, err := asn1.Unmarshal(response, &parsed); err != nil {
		t.Fatalf("解析应答失败: %v", err)
	}
	if parsed.Version != 3390 || len(parsed.CertChain) == 0 || len(parsed.X224) == 0 {
		t.Fatalf("应答内容异常: version=%d chain=%d x224=%d", parsed.Version, len(parsed.CertChain), len(parsed.X224))
	}
	if remoteFingerprint(parsed.CertChain[0]) != fingerprint {
		t.Fatalf("证书链指纹不匹配")
	}
	_ = conn.Write(t.Context(), websocket.MessageBinary, []byte("rdp-echo-m16"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got := false
	for !got {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("读取回显失败: %v", err)
		}
		if typ == websocket.MessageBinary && string(data) == "rdp-echo-m16" {
			got = true
		}
	}
	_ = conn.Close(websocket.StatusNormalClosure, "done")

	// 第二次探测应为已确认且未变化。
	probeStatus, probeBody = getJSONWithCookie(t, base, "/api/mappings/"+mappingID+"/rdp-certificate", cookie, &probe)
	if probeStatus != 200 {
		t.Fatalf("二次探测失败: %d %s", probeStatus, probeBody)
	}
	if probe["known"] != true || probe["changed"] != false {
		t.Fatalf("二次探测结果异常: %+v", probe)
	}
}

func TestRDPCertificateChangeRequiresReplace(t *testing.T) {
	targetAddr, fingerprint := startRDPTarget(t)
	base, cookie, mappingID, svc, _ := setupRemoteFixture(t, model.ProtocolRDP, targetAddr, "")
	if err := svc.SaveRDPKnownCert(t.Context(), model.RDPKnownCert{
		Username: "alice", MappingID: mappingID, Fingerprint: "SHA256:stale",
		Subject: "old", Issuer: "old", NotAfter: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	// 不带 replace 的连接被拒绝。
	conn := wsDial(t, base, "/api/ws/rdp/"+mappingID+"?trust="+url.QueryEscape(fingerprint), cookie, "")
	_ = conn.Write(t.Context(), websocket.MessageBinary, makeRDPRequest(t))
	_ = readRDPResponse(t, conn)
	_ = conn.Close(websocket.StatusNormalClosure, "done")

	// 明确确认替换后连接成功。
	replaced := wsDial(t, base, "/api/ws/rdp/"+mappingID+"?trust="+url.QueryEscape(fingerprint)+"&replace=1", cookie, "")
	_ = replaced.Write(t.Context(), websocket.MessageBinary, makeRDPRequest(t))
	resp := readRDPResponse(t, replaced)
	var parsed struct {
		Version int `asn1:"explicit,tag:0"`
		Error   struct {
			ErrorCode int `asn1:"explicit,tag:0"`
		} `asn1:"explicit,tag:1,optional"`
		X224       []byte   `asn1:"explicit,tag:6,optional"`
		CertChain  [][]byte `asn1:"explicit,tag:7,optional"`
		ServerAddr string   `asn1:"explicit,tag:9,optional,utf8"`
	}
	if _, err := asn1.Unmarshal(resp, &parsed); err != nil || len(parsed.CertChain) == 0 || parsed.Error.ErrorCode != 0 {
		t.Fatalf("替换后连接失败: err=%v code=%d chain=%d", err, parsed.Error.ErrorCode, len(parsed.CertChain))
	}
	_ = replaced.Close(websocket.StatusNormalClosure, "done")
}

func getJSONWithCookie(t *testing.T, base, path, cookie string, out any) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil {
		_ = json.Unmarshal(raw, out)
	}
	return resp.StatusCode, string(raw)
}

func TestRDPAccessControl(t *testing.T) {
	targetAddr, _ := startRDPTarget(t)
	base, cookie, mappingID, svc, _ := setupRemoteFixture(t, model.ProtocolRDP, targetAddr, "")

	// 跨用户：bob 不能访问 alice 的 RDP 映射。
	if _, bobToken, err := svc.CreateWebSession(t.Context(), "bob", model.AuthFull, "127.0.0.1", "test"); err != nil {
		t.Fatal(err)
	} else {
		u, _ := url.Parse(base)
		u.Scheme = "ws"
		u.Path = "/api/ws/rdp/" + mappingID
		if _, _, err := websocket.Dial(t.Context(), u.String(), &websocket.DialOptions{HTTPHeader: map[string][]string{
			"Cookie": {"puretun_session=" + bobToken},
		}}); err == nil {
			t.Fatalf("跨用户 RDP WebSocket 应被拒绝")
		}
	}

	// 跨源 Origin 被拒绝。
	u, _ := url.Parse(base)
	u.Scheme = "ws"
	u.Path = "/api/ws/rdp/" + mappingID
	if _, _, err := websocket.Dial(t.Context(), u.String(), &websocket.DialOptions{HTTPHeader: map[string][]string{
		"Cookie": {cookie}, "Origin": {"https://evil.test"},
	}}); err == nil {
		t.Fatalf("跨源 RDP WebSocket 应被拒绝")
	}
}
