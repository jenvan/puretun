package model

import "time"

// WebSession 是一份可撤销的 Web 登录会话；服务端只保存 cookie token 的摘要。
type WebSession struct {
	ID         string    `json:"id"`
	Username   string    `json:"-"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ReauthAt   time.Time `json:"reauth_at,omitempty"`
	IP         string    `json:"ip"`
	UserAgent  string    `json:"user_agent"`
	AuthLevel  string    `json:"auth_level"`
	Revoked    bool      `json:"revoked"`
}

// SessionAuthLevel 取值。
const (
	AuthPendingTOTP = "pending_totp"
	AuthFull        = "full"
)

// IsFull 报告会话是否已完成全部认证（含 TOTP）。
func (s WebSession) IsFull() bool { return s.AuthLevel == AuthFull }
