package model

import "time"

// TLSCertificate 是后台上传的 TLS 证书；私钥以密文保存。
type TLSCertificate struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	CertPEM    []byte    `json:"-"`
	KeyCipher  []byte    `json:"-"`
	KeyVersion int       `json:"-"`
	NotAfter   time.Time `json:"not_after"`
	CreatedAt  time.Time `json:"created_at"`
}
