package httpproxy

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// CertConfig 描述一对证书 / 私钥路径。
type CertConfig struct {
	Cert string
	Key  string
}

// CertManager 持有可原子热替换的证书集合，提供给 tls.Config.GetCertificate 使用。
type CertManager struct {
	certs atomic.Pointer[[]*tls.Certificate]
}

// NewCertManager 从配置列表加载证书；列表为空时返回空管理器（热加载后生效）。
func NewCertManager(configs []CertConfig) (*CertManager, error) {
	m := &CertManager{}
	var empty []*tls.Certificate
	m.certs.Store(&empty)
	if len(configs) == 0 {
		return m, nil
	}
	return m, m.Reload(configs)
}

// Reload 原子替换证书集合；任一加载失败则整体不更新。
func (m *CertManager) Reload(configs []CertConfig) error {
	return m.ReloadAll(configs, nil)
}

// ReloadAll 同时加载配置文件证书与后台上传证书；上传证书优先匹配，
// 便于在不改配置文件的情况下替换根域证书。任一失败则整体不更新。
func (m *CertManager) ReloadAll(configs []CertConfig, uploaded []tls.Certificate) error {
	loaded := make([]*tls.Certificate, 0, len(configs)+len(uploaded))
	for i := range uploaded {
		cert := uploaded[i]
		if cert.Leaf == nil && len(cert.Certificate) > 0 {
			leaf, err := x509.ParseCertificate(cert.Certificate[0])
			if err == nil {
				cert.Leaf = leaf
			}
		}
		loaded = append(loaded, &cert)
	}
	for _, c := range configs {
		cert, err := tls.LoadX509KeyPair(c.Cert, c.Key)
		if err != nil {
			return fmt.Errorf("tls: 加载 %s 失败: %w", c.Cert, err)
		}
		// 解析 Leaf 以便 SNI 匹配
		if cert.Leaf == nil && len(cert.Certificate) > 0 {
			leaf, err := x509.ParseCertificate(cert.Certificate[0])
			if err == nil {
				cert.Leaf = leaf
			}
		}
		loaded = append(loaded, &cert)
	}
	m.certs.Store(&loaded)
	return nil
}

// GetCertificate 实现 tls.Config.GetCertificate；SNI 精确匹配，
// 无匹配时回退第一个（通配符兜底）。
func (m *CertManager) GetCertificate(info *tls.ClientHelloInfo) (*tls.Certificate, error) {
	certs := *m.certs.Load()
	if len(certs) == 0 {
		return nil, fmt.Errorf("tls: 无可用证书")
	}
	name := strings.ToLower(info.ServerName)
	for _, c := range certs {
		if c.Leaf != nil && c.Leaf.VerifyHostname(name) == nil {
			return c, nil
		}
	}
	return certs[0], nil
}

// CertInfo 是已加载证书的公开信息。
type CertInfo struct {
	Subject   string    `json:"subject"`
	Issuer    string    `json:"issuer"`
	DNSNames  []string  `json:"dns_names"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
}

// List 返回当前有效证书信息，供管理端列出到期时间。
func (m *CertManager) List() []CertInfo {
	certs := *m.certs.Load()
	out := make([]CertInfo, 0, len(certs))
	for _, c := range certs {
		if c.Leaf == nil {
			continue
		}
		out = append(out, CertInfo{
			Subject: c.Leaf.Subject.String(), Issuer: c.Leaf.Issuer.String(),
			DNSNames: c.Leaf.DNSNames, NotBefore: c.Leaf.NotBefore, NotAfter: c.Leaf.NotAfter,
		})
	}
	return out
}

// TLSConfig 构造供 tls.NewListener 使用的 *tls.Config。
func (m *CertManager) TLSConfig() *tls.Config {
	return &tls.Config{
		GetCertificate: m.GetCertificate,
		NextProtos:     []string{"h2", "http/1.1"},
	}
}
