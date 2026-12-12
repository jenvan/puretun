package model

import "time"

// AuditLog 是不可变的审计记录；Detail 为已脱敏 JSON 字符串。
type AuditLog struct {
	ID         int64     `json:"id"`
	At         time.Time `json:"at"`
	Actor      string    `json:"actor"`
	Action     string    `json:"action"`
	TargetType string    `json:"target_type"`
	TargetID   string    `json:"target_id"`
	Outcome    string    `json:"outcome"`
	IP         string    `json:"ip"`
	Detail     string    `json:"detail,omitempty"`
}

// ConnectionHistory 是已结束 SSH 连接的元信息，不包含终端内容。
type ConnectionHistory struct {
	ID         string    `json:"id"`
	Username   string    `json:"username"`
	RemoteAddr string    `json:"remote_addr"`
	StartedAt  time.Time `json:"started_at"`
	EndedAt    time.Time `json:"ended_at"`
	Reason     string    `json:"reason"`
	Bindings   int       `json:"bindings"`
	BytesIn    int64     `json:"bytes_in"`
	BytesOut   int64     `json:"bytes_out"`
}

// TrafficDaily 是按日、用户与映射聚合的流量。
type TrafficDaily struct {
	Day       string `json:"day"`
	Username  string `json:"username"`
	MappingID string `json:"mapping_id"`
	BytesIn   int64  `json:"bytes_in"`
	BytesOut  int64  `json:"bytes_out"`
}
