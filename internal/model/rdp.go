package model

import "time"

// RDPKnownCert 是用户为某映射确认过的目标 RDP TLS 叶子证书。
type RDPKnownCert struct {
	Username    string    `json:"username"`
	MappingID   string    `json:"mapping_id"`
	Fingerprint string    `json:"fingerprint"`
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	NotAfter    time.Time `json:"not_after"`
	ConfirmedAt time.Time `json:"confirmed_at"`
}
