package api

import (
	"net/http"
	"time"

	"github.com/jenvan/puretun/internal/model"
)

type quotaView struct {
	MaxConnections int  `json:"max_connections"`
	MaxMappings    int  `json:"max_mappings"`
	AllowTCP       bool `json:"allow_tcp"`
	AllowHTTP      bool `json:"allow_http"`
}

type meView struct {
	Username         string     `json:"username"`
	Role             string     `json:"role"`
	Enabled          bool       `json:"enabled"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	AllowedPorts     []int      `json:"allowed_ports"`
	Quotas           quotaView  `json:"quotas"`
	TOTPEnabled      bool       `json:"totp_enabled"`
	PendingTOTP      bool       `json:"pending_totp"`
	RecoveryCodes    int        `json:"recovery_codes"`
	ActiveSessions   int        `json:"active_sessions"`
	ReauthFresh      bool       `json:"reauth_fresh"`
	AssetsBaseURL    string     `json:"assets_base_url,omitempty"`
	SubdomainPrefix  string     `json:"subdomain_prefix,omitempty"`
	PWAManifestToken string     `json:"pwa_manifest_token,omitempty"`
}

func (h *handler) profile(w http.ResponseWriter, r *http.Request, sess model.WebSession, user model.User) {
	recovery, _ := h.Service.RecoveryCodeCount(r.Context(), user.Username)
	sessions, _ := h.Service.WebSessions(r.Context(), user.Username)
	cfg, _ := h.Service.SettingsCached()
	view := meView{
		AssetsBaseURL:    cfg.AssetsBaseURL,
		PWAManifestToken: h.Service.PWAManifestToken(user.Username),
		Username:         user.Username, Role: user.Role, Enabled: user.IsEnabled(),
		AllowedPorts:    user.AllowedPorts,
		SubdomainPrefix: user.SubdomainPrefix,
		Quotas: quotaView{
			MaxConnections: h.Service.MaxConnections(user),
			MaxMappings:    h.Service.MaxMappings(user),
			AllowTCP:       h.Service.AllowTCP(user),
			AllowHTTP:      h.Service.AllowHTTP(user),
		},
		TOTPEnabled: user.TOTPEnabled, PendingTOTP: !sess.IsFull(),
		RecoveryCodes: recovery, ActiveSessions: len(sessions),
		ReauthFresh: h.Service.ReauthFresh(sess),
	}
	if user.Expiry > 0 {
		expires := user.CreatedAt.Add(user.Expiry)
		view.ExpiresAt = &expires
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *handler) changePassword(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	if !h.requireFresh(w, sess) {
		return
	}
	var req struct {
		NewPassword string `json:"new_password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := h.Service.ChangePasswordFresh(r.Context(), sess.Username, req.NewPassword, sess.ID); err != nil {
		h.audit(r, sess.Username, "user.password", "user", sess.Username, "failure", nil)
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "user.password", "user", sess.Username, "success", nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *handler) listKeys(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	keys, err := h.Service.SSHKeys(r.Context(), sess.Username)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (h *handler) addKey(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	if !h.requireFresh(w, sess) {
		return
	}
	var req struct {
		Name      string `json:"name"`
		PublicKey string `json:"public_key"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	key, err := h.Service.AddSSHKey(r.Context(), sess.Username, req.Name, []byte(req.PublicKey))
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "key.add", "user", sess.Username, "success", map[string]any{"key": key.Name})
	writeJSON(w, http.StatusCreated, key)
}

func (h *handler) deleteKey(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	if !h.requireFresh(w, sess) {
		return
	}
	if err := h.Service.DeleteSSHKey(r.Context(), sess.Username, r.PathValue("name")); err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "key.delete", "user", sess.Username, "success", map[string]any{"key": r.PathValue("name")})
	w.WriteHeader(http.StatusNoContent)
}

type sessionView struct {
	model.WebSession
	Current bool `json:"current"`
}

func (h *handler) listSessions(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	list, err := h.Service.WebSessions(r.Context(), sess.Username)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	out := make([]sessionView, 0, len(list))
	for _, item := range list {
		out = append(out, sessionView{WebSession: item, Current: item.ID == sess.ID})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

func (h *handler) revokeSession(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	target := r.PathValue("id")
	list, err := h.Service.WebSessions(r.Context(), sess.Username)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	found := false
	for _, item := range list {
		if item.ID == target {
			found = true
			break
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, codeNotFound, "会话不存在")
		return
	}
	if err := h.Service.RevokeWebSession(r.Context(), target); err != nil {
		h.writeServiceError(w, err)
		return
	}
	if target == sess.ID {
		h.clearSessionCookie(w, r)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) revokeOtherSessions(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	if !h.requireFresh(w, sess) {
		return
	}
	if err := h.Service.RevokeOtherSessions(r.Context(), sess.Username, sess.ID); err != nil {
		h.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *handler) totpSetup(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	if !h.requireFresh(w, sess) {
		return
	}
	secret, url, err := h.Service.BeginTOTPSetup(r.Context(), sess.Username)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "otpauth_url": url})
}

func (h *handler) totpEnable(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	if !h.requireFresh(w, sess) {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	codes, err := h.Service.EnableTOTP(r.Context(), sess.Username, req.Code)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "totp.enable", "user", sess.Username, "success", nil)
	// 权限变化轮换会话标识；启用 TOTP 后当前会话也按 TOTP 会话有效期延长。
	rotated, token, err := h.Service.RotateWebSession(r.Context(), sess, model.AuthFull)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	ttl := h.Service.TOTPSessionTTL()
	if err := h.Service.ExtendWebSession(r.Context(), rotated.ID, ttl); err != nil {
		h.writeServiceError(w, err)
		return
	}
	// 启用二次验证后，旧的只完成密码登录的会话不能继续绕过 TOTP。
	if err := h.Service.RevokeOtherSessions(r.Context(), sess.Username, rotated.ID); err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.setSessionCookieTTL(w, r, token, ttl)
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes, "session_id": rotated.ID})
}

func (h *handler) totpDisable(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	if !h.requireFresh(w, sess) {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := h.Service.DisableTOTP(r.Context(), sess.Username, req.Code); err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "totp.disable", "user", sess.Username, "success", nil)
	if _, token, err := h.Service.RotateWebSession(r.Context(), sess, model.AuthFull); err == nil {
		h.setSessionCookie(w, r, token)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *handler) regenerateRecoveryCodes(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	if !h.requireFresh(w, sess) {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	codes, err := h.Service.RegenerateRecoveryCodes(r.Context(), sess.Username, req.Code)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "totp.recovery", "user", sess.Username, "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}
