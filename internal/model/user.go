package model

import "time"

// User 对应 SQLite 中的隧道用户。固定子域随 M10 转移给持久映射。
type User struct {
	Account        string
	PasswordHash   string `json:"-"`
	Role           string
	Enabled        *bool
	Duration       time.Duration
	FixedSubdomain string
	AllowedPorts   []int
	Expiry         time.Duration
	Note           string
	CreatedAt      time.Time
}

func (u User) IsEnabled() bool { return u.Enabled == nil || *u.Enabled }
func (u User) IsExpired() bool { return u.Expiry > 0 && !time.Now().Before(u.CreatedAt.Add(u.Expiry)) }
