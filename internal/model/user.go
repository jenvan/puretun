package model

import "time"

// User 对应 SQLite 中的隧道用户。映射、公钥与连接均以 username 关联。
// 配额字段为 nil 表示继承 account_defaults 中的全局默认值。
type User struct {
	Username        string
	PasswordHash    string `json:"-"`
	Role            string
	Enabled         *bool
	Duration        time.Duration
	AllowedPorts    []int
	Expiry          time.Duration
	Note            string
	CreatedAt       time.Time
	MaxConnections  *int
	MaxMappings     *int
	AllowTCP        *bool
	AllowEgress     *bool
	AllowHTTP       *bool
	SubdomainPrefix string

	// TOTP 安全状态；种子仅存密文，不参与 JSON 序列化。
	TOTPSecret        []byte `json:"-"`
	TOTPSecretVersion int    `json:"-"`
	TOTPEnabled       bool
	TOTPLastStep      int64 `json:"-"`
}

func (u User) IsEnabled() bool { return u.Enabled == nil || *u.Enabled }
func (u User) IsExpired() bool {
	return u.Expiry > 0 && !time.Now().Before(u.CreatedAt.Add(u.Expiry))
}

// IsAdmin 报告用户是否拥有管理员角色。
func (u User) IsAdmin() bool { return u.Role == "admin" }
