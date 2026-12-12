package api

import (
	"net/http"
	"net/url"

	"github.com/coder/websocket"
	"github.com/jenvan/puretun/internal/model"
)

// wsHandler 校验会话、映射归属与协议后升级为 WebSocket。
func (h *handler) wsHandler(protocol string, serve func(*websocket.Conn, model.Mapping, model.User, string)) http.HandlerFunc {
	return h.withSession(true, func(w http.ResponseWriter, r *http.Request, sess model.WebSession, user model.User) {
		mapping, err := h.Service.Mapping(r.Context(), r.PathValue("id"), sess.Username)
		if err != nil {
			writeError(w, http.StatusNotFound, codeNotFound, "映射不存在")
			return
		}
		if mapping.Protocol != protocol {
			writeError(w, http.StatusBadRequest, codeInvalidRequest, "映射协议不匹配")
			return
		}
		if !mapping.Enabled {
			writeError(w, http.StatusServiceUnavailable, codeForbidden, "映射已停用")
			return
		}
		if online, _, _ := h.Service.MappingStats(mapping.ID); !online {
			writeError(w, http.StatusServiceUnavailable, codeNotFound, "映射离线，请等待客户端重连")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || normalizeHost(u.Host) != normalizeHost(r.Host) {
				writeError(w, http.StatusForbidden, codeForbidden, "跨源 WebSocket 被拒绝")
				return
			}
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			OriginPatterns:     []string{"*"},
			InsecureSkipVerify: true, // Origin 已在上方严格校验
			CompressionMode:    websocket.CompressionDisabled,
		})
		if err != nil {
			return
		}
		serve(conn, mapping, user, clientIP(r))
	})
}

func (h *handler) wsSSH(w http.ResponseWriter, r *http.Request) {
	h.wsHandler(model.ProtocolSSH, func(conn *websocket.Conn, mapping model.Mapping, user model.User, ip string) {
		h.Remote.ServeSSH(r.Context(), conn, mapping, user, ip)
	})(w, r)
}

func (h *handler) wsVNC(w http.ResponseWriter, r *http.Request) {
	h.wsHandler(model.ProtocolVNC, func(conn *websocket.Conn, mapping model.Mapping, user model.User, ip string) {
		h.Remote.ServeVNC(r.Context(), conn, mapping, user, ip)
	})(w, r)
}

func (h *handler) wsRDP(w http.ResponseWriter, r *http.Request) {
	trust := r.URL.Query().Get("trust")
	replace := r.URL.Query().Get("replace") == "1"
	h.wsHandler(model.ProtocolRDP, func(conn *websocket.Conn, mapping model.Mapping, user model.User, ip string) {
		h.Remote.ServeRDP(r.Context(), conn, mapping, user, ip, trust, replace)
	})(w, r)
}
