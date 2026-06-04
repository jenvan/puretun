package httpproxy

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func selfSignedCert(t *testing.T, hosts ...string) CertConfig {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("gen key: %v", err)
	}
	tmpl := selfSignedTemplate(hosts)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	keyDer, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	return CertConfig{
		Cert: writeTempPEM(t, "CERTIFICATE", der),
		Key:  writeTempPEM(t, "EC PRIVATE KEY", keyDer),
	}
}

func TestCertManagerReload(t *testing.T) {
	cfg := selfSignedCert(t, "alice.tunnel.example.com")
	m, err := NewCertManager([]CertConfig{cfg})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	hello := &tls.ClientHelloInfo{ServerName: "alice.tunnel.example.com", Conn: fakeConn{}}
	cert, err := m.GetCertificate(hello)
	if err != nil || cert == nil {
		t.Fatalf("get cert: %v %v", cert, err)
	}
}

func TestCertManagerEmpty(t *testing.T) {
	m, err := NewCertManager(nil)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	_, err = m.GetCertificate(&tls.ClientHelloInfo{ServerName: "x", Conn: fakeConn{}})
	if err == nil {
		t.Fatalf("expected error on empty cert store")
	}
}

func TestHTTPSRoundTrip(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("tls-ok"))
	}))
	defer backend.Close()

	r := NewRouter()
	r.Add("sec", dialTCP(backend.Listener.Addr().String()))

	certCfg := selfSignedCert(t, "sec.tunnel.example.com")
	m, err := NewCertManager([]CertConfig{certCfg})
	if err != nil {
		t.Fatalf("cert manager: %v", err)
	}

	ln, err := tls.Listen("tcp", "127.0.0.1:0", m.TLSConfig())
	if err != nil {
		t.Fatalf("tls listen: %v", err)
	}
	srv := &http.Server{Handler: r}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	tlsCli := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return net.Dial("tcp", ln.Addr().String())
		},
	}}
	req, _ := http.NewRequest("GET", "https://sec.tunnel.example.com/", nil)
	resp, err := tlsCli.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
}
