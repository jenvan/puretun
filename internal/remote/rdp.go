package remote

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/asn1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/service"
)

// RDCleanPath 协议版本：BASE_VERSION(3389) + 1。
const rdpCleanPathVersion1 = 3390

const (
	rdpMaxRequestBytes  = 64 << 10
	rdpMaxX224Bytes     = 512
	rdpHandshakeTimeout = 15 * time.Second
)

// RDCleanPath 错误码，与 Devolutions Gateway 对齐。
const (
	rdpErrNone             = 0
	rdpErrProxyConnect     = 1
	rdpErrUpgrade          = 2
	rdpErrTLSHandshake     = 3
	rdpErrUnsupportedProto = 4
	rdpErrNoCertChain      = 5
)

type rdCleanPathErr struct {
	ErrorCode      int `asn1:"explicit,tag:0"`
	HTTPStatusCode int `asn1:"explicit,tag:1,optional"`
	WSALastError   int `asn1:"explicit,tag:2,optional"`
	TLSAlertCode   int `asn1:"explicit,tag:3,optional"`
}

// asn1 只支持有符号整数；字符串必须 utf8，否则会被编码成 PrintableString。
type rdCleanPath struct {
	Version           int            `asn1:"explicit,tag:0"`
	Error             rdCleanPathErr `asn1:"explicit,tag:1,optional"`
	Destination       string         `asn1:"explicit,tag:2,optional,utf8"`
	ProxyAuth         string         `asn1:"explicit,tag:3,optional,utf8"`
	ServerAuth        string         `asn1:"explicit,tag:4,optional,utf8"`
	PreconnectionBlob string         `asn1:"explicit,tag:5,optional,utf8"`
	X224PDU           []byte         `asn1:"explicit,tag:6,optional"`
	CertChain         [][]byte       `asn1:"explicit,tag:7,optional"`
	ServerAddr        string         `asn1:"explicit,tag:9,optional,utf8"`
}

// RDPCertInfo 是目标证书探测结果。
type RDPCertInfo struct {
	Fingerprint string    `json:"fingerprint"`
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	NotAfter    time.Time `json:"not_after"`
	Known       bool      `json:"known"`
	Changed     bool      `json:"changed"`
}

var (
	errRDPCertUnconfirmed = errors.New("RDP 目标证书尚未确认")
	errRDPCertChanged     = errors.New("RDP 目标证书已变化")
)

// rdpHandshake 在已打开的反向通道上完成 X.224 与目标 TLS 握手，返回终结后的 TLS 连接和证书链。
func rdpHandshake(channel net.Conn, target string, req *rdCleanPath) (*tls.Conn, []byte, [][]byte, error) {
	if err := channel.SetDeadline(time.Now().Add(rdpHandshakeTimeout)); err != nil {
		return nil, nil, nil, err
	}
	if req.PreconnectionBlob != "" {
		if _, err := channel.Write([]byte(req.PreconnectionBlob)); err != nil {
			return nil, nil, nil, fmt.Errorf("写入 preconnection_blob: %w", err)
		}
	}
	if len(req.X224PDU) == 0 {
		return nil, nil, nil, errors.New("RDCleanPath 请求缺少 x224_connection_pdu")
	}
	if _, err := channel.Write(req.X224PDU); err != nil {
		return nil, nil, nil, fmt.Errorf("转发 X.224 请求: %w", err)
	}
	x224, err := readX224Response(channel)
	if err != nil {
		return nil, nil, nil, err
	}
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		host = target
	}
	tlsConn := tls.Client(channel, &tls.Config{
		// Windows RDP 证书通常自签；证书链要交给浏览器做 CredSSP pubKeyAuth，
		// 服务端在这里不信任校验，但通过 rdp_known_certs 做首次确认/变化阻断。
		InsecureSkipVerify: true, //nolint:gosec
		ServerName:         host,
	})
	if err := tlsConn.Handshake(); err != nil {
		return nil, nil, nil, fmt.Errorf("目标 TLS 握手: %w", err)
	}
	state := tlsConn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		_ = tlsConn.Close()
		return nil, nil, nil, errors.New("目标 TLS 未返回证书链")
	}
	chain := make([][]byte, 0, len(state.PeerCertificates))
	for _, c := range state.PeerCertificates {
		chain = append(chain, c.Raw)
	}
	_ = tlsConn.SetDeadline(time.Time{})
	return tlsConn, x224, chain, nil
}

func readX224Response(r io.Reader) ([]byte, error) {
	head := make([]byte, 4)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, fmt.Errorf("读取 X.224 响应头: %w", err)
	}
	if head[0] != 0x03 {
		return nil, fmt.Errorf("X.224 响应不是 TPKT（首字节 0x%02x）", head[0])
	}
	total := int(head[2])<<8 | int(head[3])
	if total < 4 || total > rdpMaxX224Bytes {
		return nil, fmt.Errorf("X.224 响应长度非法: %d", total)
	}
	pdu := make([]byte, total)
	copy(pdu, head)
	if _, err := io.ReadFull(r, pdu[4:]); err != nil {
		return nil, fmt.Errorf("读取 X.224 响应体: %w", err)
	}
	return pdu, nil
}

func derElementTotalLen(buf []byte) (int, error) {
	if len(buf) < 2 {
		return 0, nil
	}
	lb := buf[1]
	if lb < 0x80 {
		return 2 + int(lb), nil
	}
	n := int(lb & 0x7f)
	if n == 0 || n > 4 {
		return 0, fmt.Errorf("非法 DER 长度")
	}
	if len(buf) < 2+n {
		return 0, nil
	}
	length := 0
	for i := 0; i < n; i++ {
		length = length<<8 | int(buf[2+i])
	}
	total := 2 + n + length
	if total > rdpMaxRequestBytes {
		return 0, fmt.Errorf("RDCleanPath PDU 过大: %d", total)
	}
	return total, nil
}

func buildRDCleanPathResponse(x224 []byte, certChain [][]byte, serverAddr string) ([]byte, error) {
	return asn1.Marshal(rdCleanPath{
		Version:    rdpCleanPathVersion1,
		X224PDU:    x224,
		CertChain:  certChain,
		ServerAddr: serverAddr,
	})
}

func buildRDCleanPathError(code int) []byte {
	der, _ := asn1.Marshal(rdCleanPath{Version: rdpCleanPathVersion1, Error: rdCleanPathErr{ErrorCode: code}})
	return der
}

// FingerprintForTest 暴露证书指纹算法给跨包测试。
func FingerprintForTest(der []byte) string { return certFingerprint(der) }

func certFingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return "SHA256:" + hex.EncodeToString(sum[:])
}

func syntheticX224Request() []byte {
	// PROTOCOL_SSL | PROTOCOL_HYBRID | PROTOCOL_HYBRID_EX = 0x0b。
	return []byte{
		0x03, 0x00, 0x00, 0x13,
		0x0e, 0xe0, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x01, 0x00, 0x08, 0x00, 0x0b, 0x00, 0x00, 0x00,
	}
}

func rdpTarget(mapping model.Mapping, fallback string) string {
	if mapping.TargetHost != "" && mapping.TargetPort > 0 {
		return net.JoinHostPort(mapping.TargetHost, itoa(mapping.TargetPort))
	}
	if fallback != "" {
		return fallback
	}
	return "rdp-target:3389"
}

// checkRDPCert 依据 rdp_known_certs 校验目标证书；首次/替换必须携带匹配的 trust。
func (m *Manager) checkRDPCert(ctx context.Context, user string, mapping model.Mapping, info RDPCertInfo, trust string, replace bool) error {
	known, err := m.svc.RDPKnownCert(ctx, user, mapping.ID)
	hasKnown := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if hasKnown && known.Fingerprint == info.Fingerprint {
		return nil
	}
	if hasKnown {
		if !replace || trust != info.Fingerprint {
			return errRDPCertChanged
		}
	} else if trust != info.Fingerprint {
		return errRDPCertUnconfirmed
	}
	return m.svc.SaveRDPKnownCert(ctx, model.RDPKnownCert{
		Username: user, MappingID: mapping.ID, Fingerprint: info.Fingerprint,
		Subject: info.Subject, Issuer: info.Issuer, NotAfter: info.NotAfter,
	})
}

func (m *Manager) probeRDPTLS(ctx context.Context, mapping model.Mapping) (RDPCertInfo, error) {
	channel, err := m.dialBinding(ctx, mapping.ID)
	if err != nil {
		return RDPCertInfo{}, err
	}
	defer channel.Close()
	req := &rdCleanPath{Version: rdpCleanPathVersion1, X224PDU: syntheticX224Request()}
	target := rdpTarget(mapping, "")
	tlsConn, _, chain, err := rdpHandshake(channel, target, req)
	if err != nil {
		return RDPCertInfo{}, err
	}
	defer tlsConn.Close()
	cert := parseLeaf(chain[0])
	return RDPCertInfo{
		Fingerprint: certFingerprint(chain[0]), Subject: cert.Subject, Issuer: cert.Issuer,
		NotAfter: cert.NotAfter, Known: false,
	}, nil
}

type leafCert struct {
	Subject, Issuer string
	NotAfter        time.Time
}

func parseLeaf(der []byte) leafCert {
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return leafCert{Subject: "（无法解析）", Issuer: "（无法解析）"}
	}
	return leafCert{Subject: c.Subject.String(), Issuer: c.Issuer.String(), NotAfter: c.NotAfter}
}

// ProbeRDPCertificate 在建立远程会话前探测目标证书并返回已知/变化状态。
func (m *Manager) ProbeRDPCertificate(ctx context.Context, mapping model.Mapping, user model.User) (RDPCertInfo, error) {
	info, err := m.probeRDPTLS(ctx, mapping)
	if err != nil {
		return RDPCertInfo{}, err
	}
	known, err := m.svc.RDPKnownCert(ctx, user.Username, mapping.ID)
	if err == nil {
		info.Known = true
		info.Changed = known.Fingerprint != info.Fingerprint
	}
	return info, nil
}

// ServeRDP 处理 IronRDP 的 RDCleanPath 握手并桥接解密后的 RDP 字节流。
func (m *Manager) ServeRDP(ctx context.Context, ws *websocket.Conn, mapping model.Mapping, user model.User, ip, trust string, replace bool) {
	if !m.acquire(mapping.ID) {
		closeWith(ws, "concurrency_limit", "该映射的远程会话已达并发上限")
		return
	}
	defer m.release(mapping.ID)
	defer ws.CloseNow()
	ws.SetReadLimit(rdpMaxRequestBytes)

	readCtx, cancel := context.WithTimeout(ctx, m.idleTimeout())
	pdu, err := readRDCleanPathFromWS(readCtx, ws)
	cancel()
	if err != nil {
		closeWith(ws, "invalid_request", "读取 RDCleanPath 请求失败")
		return
	}
	var req rdCleanPath
	if rest, err := asn1.Unmarshal(pdu, &req); err != nil || len(rest) != 0 {
		_ = writeBinary(ws, buildRDCleanPathError(rdpErrUnsupportedProto))
		m.auditRDP(ctx, user.Username, mapping, ip, "failure", "invalid_rdcleanpath")
		return
	}
	if req.Version != rdpCleanPathVersion1 {
		m.logger.Warn("RDP 版本不匹配", "got", req.Version)
	}

	target := rdpTarget(mapping, strings.TrimSpace(req.Destination))
	channel, err := m.dialBinding(ctx, mapping.ID)
	if err != nil {
		_ = writeBinary(ws, buildRDCleanPathError(rdpErrProxyConnect))
		m.auditRDP(ctx, user.Username, mapping, ip, "failure", "target_unreachable")
		return
	}
	defer channel.Close()

	tlsConn, x224, chain, err := rdpHandshake(channel, target, &req)
	if err != nil {
		_ = writeBinary(ws, buildRDCleanPathError(rdpErrTLSHandshake))
		m.auditRDP(ctx, user.Username, mapping, ip, "failure", "handshake_failed")
		return
	}
	defer tlsConn.Close()
	leaf := parseLeaf(chain[0])
	info := RDPCertInfo{Fingerprint: certFingerprint(chain[0]), Subject: leaf.Subject, Issuer: leaf.Issuer, NotAfter: leaf.NotAfter}
	if err := m.checkRDPCert(ctx, user.Username, mapping, info, trust, replace); err != nil {
		m.logger.Warn("RDP 证书校验失败", "mapping", mapping.ID, "err", err)
		_ = writeBinary(ws, buildRDCleanPathError(rdpErrUnsupportedProto))
		m.auditRDP(ctx, user.Username, mapping, ip, "failure", "certificate_rejected")
		return
	}
	resp, err := buildRDCleanPathResponse(x224, chain, target)
	if err != nil {
		_ = writeBinary(ws, buildRDCleanPathError(rdpErrNoCertChain))
		return
	}
	if err := writeBinary(ws, resp); err != nil {
		return
	}
	m.auditRDP(ctx, user.Username, mapping, ip, "success", "connected")

	ws.SetReadLimit(8 << 20)
	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		buf := make([]byte, 64<<10)
		for {
			_ = tlsConn.SetReadDeadline(time.Now().Add(m.idleTimeout()))
			n, err := tlsConn.Read(buf)
			if n > 0 {
				wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				writeErr := ws.Write(wctx, websocket.MessageBinary, buf[:n])
				cancel()
				if writeErr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			readCtx, cancel := context.WithTimeout(ctx, m.idleTimeout())
			typ, data, err := ws.Read(readCtx)
			cancel()
			if err != nil {
				return
			}
			if typ != websocket.MessageBinary {
				continue
			}
			_ = tlsConn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if _, err := tlsConn.Write(data); err != nil {
				return
			}
		}
	}()
	select {
	case <-ctx.Done():
	case <-done:
	}
	m.auditRDP(ctx, user.Username, mapping, ip, "success", "closed")
}

func (m *Manager) auditRDP(ctx context.Context, actor string, mapping model.Mapping, ip, outcome, detail string) {
	_ = m.svc.Audit(context.WithoutCancel(ctx), serviceAuditEvent(actor, "remote.rdp", mapping, ip, outcome, detail))
}

func readRDCleanPathFromWS(ctx context.Context, ws *websocket.Conn) ([]byte, error) {
	var buf []byte
	for {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			return nil, err
		}
		if typ != websocket.MessageBinary {
			continue
		}
		buf = append(buf, data...)
		if len(buf) > rdpMaxRequestBytes {
			return nil, errors.New("RDCleanPath 请求过大")
		}
		total, err := derElementTotalLen(buf)
		if err != nil {
			return nil, err
		}
		if total > 0 && len(buf) >= total {
			return buf[:total], nil
		}
	}
}

func writeBinary(ws *websocket.Conn, data []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return ws.Write(ctx, websocket.MessageBinary, data)
}

func serviceAuditEvent(actor, action string, mapping model.Mapping, ip, outcome, detail string) service.AuditEvent {
	return service.AuditEvent{
		Actor: actor, Action: action, TargetType: "mapping", TargetID: mapping.ID,
		Outcome: outcome, IP: ip, Detail: map[string]any{"protocol": mapping.Protocol, "detail": detail},
	}
}
