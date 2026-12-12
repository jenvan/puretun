// Package remote 实现浏览器经反向通道访问 SSH/VNC 目标的会话适配。
package remote

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/service"
)

var (
	ErrConcurrencyLimit = errors.New("remote: 并发远程会话已达上限")
	ErrMappingDisabled  = errors.New("remote: 映射不可用")
)

// Manager 管理远程会话并发配额与协议适配。
type Manager struct {
	svc    *service.Service
	logger *slog.Logger
	mu     sync.Mutex
	active map[string]int
}

// New 构造远程会话管理器。
func New(svc *service.Service, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{svc: svc, logger: logger, active: map[string]int{}}
}

func (m *Manager) acquire(mappingID string) bool {
	max := m.svc.RemoteConfig().MaxSessions
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[mappingID] >= max {
		return false
	}
	m.active[mappingID]++
	return true
}

func (m *Manager) release(mappingID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[mappingID] <= 1 {
		delete(m.active, mappingID)
		return
	}
	m.active[mappingID]--
}

func (m *Manager) idleTimeout() time.Duration {
	idle := m.svc.RemoteConfig().IdleTimeout
	if idle <= 0 {
		idle = 30 * time.Minute
	}
	return idle
}

// dialBinding 在超时内打开到映射目标的反向通道。
func (m *Manager) dialBinding(ctx context.Context, mappingID string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return m.svc.OpenMappingChannel(ctx, mappingID)
}

// closeWith 发送错误控制帧并以内部错误关闭连接。
func closeWith(ws *websocket.Conn, code, message string) {
	_ = ws.Write(context.Background(), websocket.MessageText, mustJSON(protocolError{Type: "error", Code: code, Message: message}))
	_ = ws.Close(websocket.StatusInternalError, code)
}

func mustJSON(v any) []byte {
	raw, err := jsonMarshal(v)
	if err != nil {
		return []byte(`{"type":"error","code":"internal"}`)
	}
	return raw
}

// RemoteTarget 返回用于审计与已知主机绑定的目标标识（不包含凭据）。
func RemoteTarget(mapping model.Mapping) string {
	host := mapping.TargetHost
	if host == "" {
		host = "unset"
	}
	return net.JoinHostPort(host, itoa(mapping.TargetPort))
}
