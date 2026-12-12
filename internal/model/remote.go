package model

import "time"

// SSHKnownHost 是用户为某映射确认过的目标 SSH 主机公钥。
type SSHKnownHost struct {
	Username    string    `json:"username"`
	MappingID   string    `json:"mapping_id"`
	TargetHost  string    `json:"target_host"`
	TargetPort  int       `json:"target_port"`
	KeyType     string    `json:"key_type"`
	Fingerprint string    `json:"fingerprint"`
	PublicKey   string    `json:"-"`
	ConfirmedAt time.Time `json:"confirmed_at"`
}
