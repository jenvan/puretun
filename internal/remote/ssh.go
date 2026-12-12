package remote

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/service"
	"golang.org/x/crypto/ssh"
)

type wsFrame struct {
	typ  websocket.MessageType
	data []byte
	err  error
}

func (m *Manager) readFrames(ctx context.Context, ws *websocket.Conn) <-chan wsFrame {
	out := make(chan wsFrame)
	go func() {
		defer close(out)
		for {
			readCtx, cancel := context.WithTimeout(ctx, m.idleTimeout())
			typ, data, err := ws.Read(readCtx)
			cancel()
			select {
			case out <- wsFrame{typ: typ, data: data, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return out
}

func (m *Manager) audit(ctx context.Context, actor string, mapping model.Mapping, ip, outcome, detail string, err error) {
	action := "remote.ssh"
	event := service.AuditEvent{
		Actor: actor, Action: action, TargetType: "mapping", TargetID: mapping.ID,
		Outcome: outcome, IP: ip,
		Detail: map[string]any{"protocol": mapping.Protocol, "detail": detail},
	}
	if err != nil {
		event.Detail["error"] = err.Error()
	}
	_ = m.svc.Audit(context.WithoutCancel(ctx), event)
}

// probeHostKey 打开反向通道完成 SSH 握手，只采集目标主机公钥；不发送任何凭据。
func (m *Manager) probeHostKey(ctx context.Context, mappingID, target string) (ssh.PublicKey, error) {
	channel, err := m.dialBinding(ctx, mappingID)
	if err != nil {
		return nil, err
	}
	defer channel.Close()
	var observed ssh.PublicKey
	cfg := &ssh.ClientConfig{
		User: "puretun-probe",
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			observed = key
			return nil
		},
	}
	// 无认证方法时握手会在认证阶段失败，但主机公钥已采集；错误在此忽略。
	_, _, _, _ = ssh.NewClientConn(channel, target, cfg)
	if observed == nil {
		return nil, errors.New("未获得目标主机密钥")
	}
	return observed, nil
}

// ServeSSH 在已鉴权的 WebSocket 上建立到映射目标的 SSH 交互会话。
func (m *Manager) ServeSSH(ctx context.Context, ws *websocket.Conn, mapping model.Mapping, user model.User, ip string) {
	if !m.acquire(mapping.ID) {
		closeWith(ws, "concurrency_limit", "该映射的远程会话已达并发上限")
		return
	}
	defer m.release(mapping.ID)
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	frames := m.readFrames(ctx, ws)

	first, ok := <-frames
	if !ok || first.err != nil || first.typ != websocket.MessageText {
		closeWith(ws, "invalid_request", "首帧必须是 SSH 连接参数")
		return
	}
	var start startMessage
	if err := jsonUnmarshal(first.data, &start); err != nil || start.Type != "start" {
		closeWith(ws, "invalid_request", "首帧必须是 start JSON")
		return
	}
	if start.Cols <= 0 {
		start.Cols = 80
	}
	if start.Rows <= 0 {
		start.Rows = 24
	}

	observed, err := m.probeHostKey(ctx, mapping.ID, RemoteTarget(mapping))
	if err != nil {
		m.audit(ctx, user.Username, mapping, ip, "failure", "target_unreachable", err)
		closeWith(ws, "target_unreachable", "无法连接目标：映射离线或已停用")
		return
	}
	fingerprint := ssh.FingerprintSHA256(observed)
	known, knownErr := m.svc.KnownHost(ctx, user.Username, mapping.ID)
	hasKnown := knownErr == nil
	if knownErr != nil && !errors.Is(knownErr, sql.ErrNoRows) {
		m.logger.Error("读取目标指纹失败", "mapping", mapping.ID, "err", knownErr)
	}
	if hasKnown && known.Fingerprint != fingerprint {
		if !start.Replace || start.Trust != fingerprint {
			m.audit(ctx, user.Username, mapping, ip, "failure", "hostkey_changed", nil)
			_ = writeJSON(ws, hostKeyMessage{Type: "hostkey", Fingerprint: fingerprint, KeyType: observed.Type(), Known: true, Changed: true})
			_ = writeJSON(ws, protocolError{Type: "error", Code: "hostkey_changed", Message: "目标主机密钥已变化，连接已阻断"})
			_ = ws.Close(websocket.StatusPolicyViolation, "hostkey_changed")
			return
		}
		m.audit(ctx, user.Username, mapping, ip, "success", "hostkey_replaced", nil)
		if err := m.svc.SaveKnownHost(ctx, model.SSHKnownHost{
			Username: user.Username, MappingID: mapping.ID, TargetHost: mapping.TargetHost, TargetPort: mapping.TargetPort,
			KeyType: observed.Type(), Fingerprint: fingerprint, PublicKey: string(ssh.MarshalAuthorizedKey(observed)),
		}); err != nil {
			m.logger.Warn("替换目标指纹失败", "mapping", mapping.ID, "err", err)
		}
	}
	if !hasKnown {
		if start.Trust == "" {
			_ = writeJSON(ws, hostKeyMessage{Type: "hostkey", Fingerprint: fingerprint, KeyType: observed.Type()})
			_ = ws.Close(websocket.StatusNormalClosure, "hostkey_confirmation_required")
			return
		}
		if start.Trust != fingerprint {
			m.audit(ctx, user.Username, mapping, ip, "failure", "hostkey_mismatch", nil)
			closeWith(ws, "hostkey_mismatch", "确认的指纹与目标主机密钥不一致")
			return
		}
		host := mapping.TargetHost
		if host == "" {
			host = "unset"
		}
		if err := m.svc.SaveKnownHost(ctx, model.SSHKnownHost{
			Username: user.Username, MappingID: mapping.ID, TargetHost: host, TargetPort: mapping.TargetPort,
			KeyType: observed.Type(), Fingerprint: fingerprint, PublicKey: string(ssh.MarshalAuthorizedKey(observed)),
		}); err != nil {
			m.logger.Warn("保存目标指纹失败", "mapping", mapping.ID, "err", err)
		}
	}

	auth := make([]ssh.AuthMethod, 0, 2)
	if start.Password != "" {
		auth = append(auth, ssh.Password(start.Password))
		start.Password = ""
	}
	if start.PrivateKey != "" {
		signer, err := ssh.ParsePrivateKey([]byte(start.PrivateKey))
		start.PrivateKey = ""
		if err != nil {
			m.audit(ctx, user.Username, mapping, ip, "failure", "invalid_private_key", err)
			closeWith(ws, "auth_failed", "临时私钥格式无效")
			return
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if len(auth) == 0 {
		closeWith(ws, "auth_failed", "需要目标密码或临时私钥")
		return
	}

	channel, err := m.dialBinding(ctx, mapping.ID)
	if err != nil {
		m.audit(ctx, user.Username, mapping, ip, "failure", "target_unreachable", err)
		closeWith(ws, "target_unreachable", "无法连接目标：映射离线或已停用")
		return
	}
	defer channel.Close()
	confirmed := fingerprint
	cfg := &ssh.ClientConfig{
		User: start.Username,
		Auth: auth,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if ssh.FingerprintSHA256(key) != confirmed {
				return errors.New("目标主机密钥在会话期间发生变化")
			}
			return nil
		},
	}
	clientConn, chans, reqs, err := ssh.NewClientConn(channel, RemoteTarget(mapping), cfg)
	if err != nil {
		m.logger.Info("目标认证失败", "mapping", mapping.ID, "user", start.Username)
		m.audit(ctx, user.Username, mapping, ip, "failure", "auth_failed", err)
		closeWith(ws, "auth_failed", "目标认证失败")
		return
	}
	client := ssh.NewClient(clientConn, chans, reqs)
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		m.audit(ctx, user.Username, mapping, ip, "failure", "session_failed", err)
		closeWith(ws, "session_failed", "无法创建目标会话")
		return
	}
	defer session.Close()
	if err := session.RequestPty("xterm-256color", start.Rows, start.Cols, ssh.TerminalModes{}); err != nil {
		closeWith(ws, "pty_failed", "目标拒绝分配 PTY")
		return
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		closeWith(ws, "internal", "无法读取目标输出")
		return
	}
	stderr, _ := session.StderrPipe()
	stdin, err := session.StdinPipe()
	if err != nil {
		closeWith(ws, "internal", "无法写入目标输入")
		return
	}
	if err := session.Shell(); err != nil {
		closeWith(ws, "shell_failed", "无法启动目标 shell")
		return
	}
	if err := writeJSON(ws, map[string]string{"type": "ready"}); err != nil {
		return
	}
	m.audit(ctx, user.Username, mapping, ip, "success", "connected", nil)

	var writeMu sync.Mutex
	writeBin := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return ws.Write(wctx, websocket.MessageBinary, data)
	}
	copyOutput := func(r io.Reader) {
		buf := make([]byte, 32<<10)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				if writeErr := writeBin(buf[:n]); writeErr != nil {
					_ = session.Close()
					return
				}
			}
			if err != nil {
				return
			}
		}
	}
	go copyOutput(stdout)
	go copyOutput(stderr)

	waitCh := make(chan error, 1)
	go func() { waitCh <- session.Wait() }()
	for {
		select {
		case <-ctx.Done():
			m.audit(ctx, user.Username, mapping, ip, "success", "server_closed", nil)
			return
		case waitErr := <-waitCh:
			status := 0
			var exitErr *ssh.ExitError
			if errors.As(waitErr, &exitErr) {
				status = exitErr.ExitStatus()
			}
			_ = writeJSON(ws, map[string]any{"type": "exit", "status": status})
			_ = ws.Close(websocket.StatusNormalClosure, "exit")
			m.audit(ctx, user.Username, mapping, ip, "success", "exited", nil)
			return
		case frame, ok := <-frames:
			if !ok || frame.err != nil {
				m.audit(ctx, user.Username, mapping, ip, "success", "closed", nil)
				return
			}
			switch frame.typ {
			case websocket.MessageBinary:
				if _, err := stdin.Write(frame.data); err != nil {
					m.audit(ctx, user.Username, mapping, ip, "success", "closed", err)
					return
				}
			case websocket.MessageText:
				var msg resizeMessage
				if err := jsonUnmarshal(frame.data, &msg); err != nil {
					continue
				}
				switch msg.Type {
				case "resize":
					if msg.Cols > 0 && msg.Rows > 0 {
						_ = session.WindowChange(msg.Rows, msg.Cols)
					}
				case "close":
					m.audit(ctx, user.Username, mapping, ip, "success", "closed", nil)
					return
				}
			}
		}
	}
}
