package remote

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/coder/websocket"
)

// startMessage 是 SSH 会话的第一帧（text JSON）。
type startMessage struct {
	Type       string `json:"type"`
	Username   string `json:"username"`
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	Trust      string `json:"trust,omitempty"`           // 首次确认时回传的指纹
	Replace    bool   `json:"replace_hostkey,omitempty"` // 用户明确确认替换变化后的主机密钥
	Cols       int    `json:"cols,omitempty"`
	Rows       int    `json:"rows,omitempty"`
}

type resizeMessage struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

type protocolError struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type hostKeyMessage struct {
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	KeyType     string `json:"key_type"`
	Known       bool   `json:"known"`
	Changed     bool   `json:"changed"`
}

func jsonMarshal(v any) ([]byte, error)      { return json.Marshal(v) }
func jsonUnmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

func itoa(v int) string { return strconv.Itoa(v) }

// writeJSON 以有界超时发送一帧文本控制消息。
func writeJSON(ws *websocket.Conn, v any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return ws.Write(ctx, websocket.MessageText, mustJSON(v))
}
