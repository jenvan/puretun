package model

import "time"

// 映射协议。HTTP 走根域子域网关，其余类型经反向通道由 Web 远程页面接入，
// 或按 tcp_mode 显式开放公网 TCP。
const (
	ProtocolHTTP = "http"
	ProtocolTCP  = "tcp"
	ProtocolSSH  = "ssh"
	ProtocolVNC  = "vnc"
	ProtocolRDP  = "rdp"
)

// 公网 TCP 暴露模式：none 仅 Web 入口，auto 由服务端在端口池随机分配，
// fixed 使用映射预约的固定端口。
const (
	TCPModeNone  = "none"
	TCPModeAuto  = "auto"
	TCPModeFixed = "fixed"
)

// TCP 访问方式：direct 监听公网裸 TCP；ssh 不开放公网端口，只能经 SSH -L 访问。
const (
	TCPAccessDirect = "direct"
	TCPAccessSSH    = "ssh"
)

// ProtocolKnown 报告协议名是否合法。
func ProtocolKnown(p string) bool {
	switch p {
	case ProtocolHTTP, ProtocolTCP, ProtocolSSH, ProtocolVNC, ProtocolRDP:
		return true
	}
	return false
}

// Mapping 是持久映射：资源预约（子域、固定公网端口）随映射保留，断线仅移除运行时绑定。
type Mapping struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	Name        string    `json:"name"`
	Group       string    `json:"group"`
	Protocol    string    `json:"protocol"`
	TargetHost  string    `json:"target_host"`
	TargetPort  int       `json:"target_port"`
	Enabled     bool      `json:"enabled"`
	Anonymous   bool      `json:"anonymous"`
	Subdomain   string    `json:"subdomain,omitempty"`
	TCPMode     string    `json:"tcp_mode"`
	TCPPort     *int      `json:"tcp_port,omitempty"`
	TCPAccess   string    `json:"tcp_access"`
	RewriteHost bool      `json:"rewrite_host"`
	Revision    int64     `json:"revision"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// WebOnly 报告映射是否只有 Web 入口（不创建公网 TCP 监听）。
func (m Mapping) WebOnly() bool { return m.TCPMode == TCPModeNone }

// MappingKey 是仅允许访问指定 TCP 映射的 SSH 公钥；不能用于账号登录或其他映射。
type MappingKey struct {
	ID          int64     `json:"id"`
	MappingID   string    `json:"mapping_id"`
	Name        string    `json:"name"`
	Algorithm   string    `json:"algorithm"`
	PublicKey   string    `json:"public_key"`
	Fingerprint string    `json:"fingerprint"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
}

// SSHKey 是一把具名 SSH 公钥；指纹为 SHA256 base64 形式，全局唯一。
type SSHKey struct {
	ID          int64     `json:"id"`
	Username    string    `json:"username"`
	Name        string    `json:"name"`
	Algorithm   string    `json:"algorithm"`
	PublicKey   string    `json:"public_key"`
	Fingerprint string    `json:"fingerprint"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
}
