package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/service"
)

type mappingCard struct {
	model.Mapping
	Online        bool   `json:"online"`
	URL           string `json:"url,omitempty"`
	PublicAddress string `json:"public_address,omitempty"`
	Command       string `json:"command"`
	BytesIn       int64  `json:"bytes_in"`
	BytesOut      int64  `json:"bytes_out"`
	WebPath       string `json:"web_path,omitempty"`
	SSHHost       string `json:"ssh_host"`
	SSHPort       int    `json:"ssh_port"`
}

func escape(v string) string { return url.QueryEscape(v) }

func (h *handler) mappingCard(m model.Mapping, scheme string) mappingCard {
	cfg, err := h.Service.SettingsCached()
	if err != nil {
		cfg = config.Defaults()
	}
	root := cfg.Domain.Root
	sshPort := config.ListenPort(cfg.Listen.SSH)
	if scheme == "" {
		scheme = "http"
		if cfg.Listen.HTTPS != "" {
			scheme = "https"
		}
	}
	card := mappingCard{Mapping: m}
	if binding, ok := h.Service.MappingBinding(m.ID); ok {
		card.Online = true
		card.BytesIn, card.BytesOut = binding.BytesIn, binding.BytesOut
		if binding.Port > 0 && m.TCPAccess != model.TCPAccessSSH {
			card.PublicAddress = fmt.Sprintf("%s:%d", root, binding.Port)
		}
	} else if m.TCPPort != nil && m.TCPAccess != model.TCPAccessSSH {
		card.PublicAddress = fmt.Sprintf("%s:%d", root, *m.TCPPort)
	}
	if m.Protocol == model.ProtocolHTTP && m.Subdomain != "" {
		card.URL = fmt.Sprintf("%s://%s.%s", scheme, m.Subdomain, root)
	}
	switch m.Protocol {
	case model.ProtocolSSH:
		card.WebPath = "/ssh/" + m.ID
	case model.ProtocolVNC:
		card.WebPath = "/vnc/" + m.ID
	case model.ProtocolRDP:
		card.WebPath = "/rdp/" + m.ID
	}
	targetHost := m.TargetHost
	if targetHost == "" {
		targetHost = "<目标主机>"
	}
	targetPort := m.TargetPort
	if targetPort == 0 {
		targetPort = 0
	}
	card.SSHHost = root
	card.SSHPort = sshPort
	// 账号@主机在前，-R 在后，便于在命令末尾追加映射。
	card.Command = fmt.Sprintf("ssh -T -p %d %s@%s -R %s:0:%s:%d", sshPort, m.Username, root, m.ID, targetHost, targetPort)
	return card
}

func (h *handler) listMappings(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	list, err := h.Service.Mappings(r.Context(), sess.Username)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	cards := make([]mappingCard, 0, len(list))
	for _, item := range list {
		cards = append(cards, h.mappingCard(item.Mapping, requestScheme(r)))
	}
	writeJSON(w, http.StatusOK, map[string]any{"mappings": cards})
}

func (h *handler) createMapping(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	var in service.MappingInput
	if !decodeJSON(w, r, &in) {
		return
	}
	in.Username = sess.Username
	m, err := h.Service.CreateMapping(r.Context(), in)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "mapping.create", "mapping", m.ID, "success", map[string]any{"protocol": m.Protocol})
	writeJSON(w, http.StatusCreated, h.mappingCard(m, requestScheme(r)))
}

func (h *handler) updateMapping(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	var patch service.MappingPatch
	if !decodeJSON(w, r, &patch) {
		return
	}
	result, err := h.Service.UpdateMapping(r.Context(), r.PathValue("id"), sess.Username, patch)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "mapping.update", "mapping", r.PathValue("id"), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"mapping":          h.mappingCard(result.Mapping, requestScheme(r)),
		"restart_required": result.RestartRequired,
		"reason":           result.Reason,
	})
}

func (h *handler) setMappingEnabled(enabled bool) func(http.ResponseWriter, *http.Request, model.WebSession, model.User) {
	return func(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
		m, err := h.Service.SetMappingEnabled(r.Context(), r.PathValue("id"), sess.Username, enabled)
		if err != nil {
			h.writeServiceError(w, err)
			return
		}
		action := "mapping.disable"
		if enabled {
			action = "mapping.enable"
		}
		h.audit(r, sess.Username, action, "mapping", m.ID, "success", nil)
		writeJSON(w, http.StatusOK, h.mappingCard(m, requestScheme(r)))
	}
}

func (h *handler) deleteMapping(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	if err := h.Service.DeleteMapping(r.Context(), r.PathValue("id"), sess.Username); err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "mapping.delete", "mapping", r.PathValue("id"), "success", nil)
	w.WriteHeader(http.StatusNoContent)
}

// authorize 在根域为映射所有者签发一次性授权码，并跳转子域回调。
func (h *handler) authorize(w http.ResponseWriter, r *http.Request) {
	redirect := r.URL.RequestURI()
	cookie, err := r.Cookie(h.sessionCookieName(r))
	if err != nil || cookie.Value == "" {
		http.Redirect(w, r, "/login?redirect="+escape(redirect), http.StatusFound)
		return
	}
	sess, _, err := h.Service.WebSession(r.Context(), cookie.Value)
	if err != nil {
		h.clearSessionCookie(w, r)
		http.Redirect(w, r, "/login?redirect="+escape(redirect), http.StatusFound)
		return
	}
	if !sess.IsFull() {
		http.Redirect(w, r, "/login?step=totp&redirect="+escape(redirect), http.StatusFound)
		return
	}
	returnPath := r.URL.Query().Get("return")
	if returnPath == "" {
		returnPath = "/"
	}
	callback, err := h.Service.AuthorizeGatewayWithScheme(r.Context(), sess, r.URL.Query().Get("mapping"), returnPath, r.Host, requestScheme(r))
	if err != nil {
		switch {
		case err == service.ErrForbidden || strings.Contains(err.Error(), "无权限"):
			http.Error(w, "无权访问该映射", http.StatusForbidden)
		default:
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, callback, http.StatusFound)
}

// rdpCertificate 在建立 IronRDP 会话前探测目标证书，供浏览器首次确认/变化提示。
func (h *handler) rdpCertificate(w http.ResponseWriter, r *http.Request, sess model.WebSession, user model.User) {
	mapping, err := h.Service.Mapping(r.Context(), r.PathValue("id"), sess.Username)
	if err != nil {
		writeError(w, http.StatusNotFound, codeNotFound, "映射不存在")
		return
	}
	if mapping.Protocol != model.ProtocolRDP {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "该映射不是 RDP 类型")
		return
	}
	if !mapping.Enabled {
		writeError(w, http.StatusServiceUnavailable, codeForbidden, "映射已停用")
		return
	}
	if online, _, _ := h.Service.MappingStats(mapping.ID); !online {
		writeError(w, http.StatusServiceUnavailable, codeNotFound, "映射离线")
		return
	}
	info, err := h.Remote.ProbeRDPCertificate(r.Context(), mapping, user)
	if err != nil {
		writeError(w, http.StatusBadGateway, codeInternal, "无法连接 RDP 目标："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}
