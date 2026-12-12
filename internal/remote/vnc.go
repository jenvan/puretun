package remote

import (
	"context"
	"time"

	"github.com/coder/websocket"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/service"
)

// ServeVNC 把 WebSocket 二进制帧直接桥接到映射目标（RFB 由 noVNC 在浏览器内实现）。
func (m *Manager) ServeVNC(ctx context.Context, ws *websocket.Conn, mapping model.Mapping, user model.User, ip string) {
	if !m.acquire(mapping.ID) {
		closeWith(ws, "concurrency_limit", "该映射的远程会话已达并发上限")
		return
	}
	defer m.release(mapping.ID)
	defer ws.CloseNow()
	ws.SetReadLimit(4 << 20)
	channel, err := m.dialBinding(ctx, mapping.ID)
	if err != nil {
		m.auditVNC(ctx, user.Username, mapping, ip, "failure", err)
		closeWith(ws, "target_unreachable", "无法连接目标：映射离线或已停用")
		return
	}
	defer channel.Close()
	m.auditVNC(ctx, user.Username, mapping, ip, "success", nil)

	m.logger.Info("VNC 会话开始", "mapping", mapping.ID, "user", user.Username)
	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		buf := make([]byte, 64<<10)
		for {
			_ = channel.SetReadDeadline(time.Now().Add(m.idleTimeout()))
			n, err := channel.Read(buf)
			if n > 0 {
				m.logger.Debug("VNC 目标发送", "mapping", mapping.ID, "bytes", n)
				wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				writeErr := ws.Write(wctx, websocket.MessageBinary, buf[:n])
				cancel()
				if writeErr != nil {
					return
				}
			}
			if err != nil {
				m.logger.Info("VNC 目标读取结束", "mapping", mapping.ID, "err", err)
				return
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			readCtx, cancel := context.WithTimeout(ctx, m.idleTimeout())
			typ, data, err := ws.Read(readCtx)
			cancel()
			if err != nil {
				m.logger.Info("VNC 浏览器读取结束", "mapping", mapping.ID, "err", err)
				return
			}
			if typ != websocket.MessageBinary {
				continue
			}
			m.logger.Debug("VNC 浏览器发送", "mapping", mapping.ID, "bytes", len(data))
			_ = channel.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if _, err := channel.Write(data); err != nil {
				return
			}
		}
	}()
	select {
	case <-ctx.Done():
		m.logger.Info("VNC 会话上下文结束", "mapping", mapping.ID)
	case <-done:
		m.logger.Info("VNC 会话结束", "mapping", mapping.ID)
	}
}

func (m *Manager) auditVNC(ctx context.Context, actor string, mapping model.Mapping, ip, outcome string, err error) {
	event := service.AuditEvent{
		Actor: actor, Action: "remote.vnc", TargetType: "mapping", TargetID: mapping.ID,
		Outcome: outcome, IP: ip, Detail: map[string]any{"protocol": mapping.Protocol},
	}
	_ = m.svc.Audit(context.WithoutCancel(ctx), event)
}
