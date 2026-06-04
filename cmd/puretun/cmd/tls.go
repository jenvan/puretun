package cmd

import (
	"crypto/tls"
	"net"

	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
)

func tlsListen(addr string, mgr *httpproxy.CertManager) (net.Listener, error) {
	return tls.Listen("tcp", addr, mgr.TLSConfig())
}
