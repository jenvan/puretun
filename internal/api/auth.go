package api

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/repository"
	"github.com/jenvan/puretun/internal/service"
)

func (h *handler) setupStatus(w http.ResponseWriter, r *http.Request) {
	needs, err := h.Service.NeedsSetup(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "无法读取初始化状态")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"needs_setup": needs})
}

func (h *handler) setup(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if h.limited(w, "setup:"+ip) {
		return
	}
	var req struct {
		Token    string `json:"token"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	user, err := h.Service.SetupAdmin(r.Context(), req.Token, strings.TrimSpace(req.Username), req.Password)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	sess, token, err := h.Service.CreateWebSession(r.Context(), user.Username, model.AuthFull, ip, r.UserAgent())
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "初始化成功但创建会话失败")
		return
	}
	h.limit.reset("setup:" + ip)
	h.audit(r, user.Username, "auth.setup", "user", user.Username, "success", nil)
	h.setSessionCookie(w, r, token)
	h.Logger.Info("管理员初始化完成", "username", user.Username, "ip", ip)
	writeJSON(w, http.StatusCreated, map[string]any{"username": user.Username, "role": "admin", "session_id": sess.ID})
}

func (h *handler) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	username := strings.TrimSpace(req.Username)
	auditName := loginAuditName(username)
	ipKey := "login-ip:" + ip
	if h.limited(w, ipKey) {
		return
	}
	key := "login:" + ip + ":" + loginKeyName(username)
	if h.limited(w, key) {
		return
	}
	sess, user, token, err := h.Service.LoginWeb(r.Context(), username, req.Password, ip, r.UserAgent())
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidCredentials), errors.Is(err, service.ErrUnauthorized):
			h.audit(r, auditName, "auth.login", "user", auditName, "failure", nil)
			writeError(w, http.StatusUnauthorized, codeInvalidCreds, "用户名或密码错误")
		default:
			h.Logger.Warn("登录失败", "err", err)
			writeError(w, http.StatusInternalServerError, codeInternal, "登录暂时不可用")
		}
		return
	}
	h.limit.reset(ipKey)
	h.limit.reset(key)
	h.audit(r, user.Username, "auth.login", "user", user.Username, "success", map[string]any{"totp_required": !sess.IsFull()})
	h.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{
		"username": user.Username, "totp_required": !sess.IsFull(), "session_id": sess.ID,
	})
}

func loginKeyName(username string) string {
	name := strings.ToLower(strings.TrimSpace(username))
	if len(name) <= 64 {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:])
}

func loginAuditName(username string) string {
	if len(username) <= 64 {
		return username
	}
	return loginKeyName(username)
}

func (h *handler) completeTOTP(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(h.sessionCookieName(r))
	if err != nil || cookie.Value == "" {
		writeError(w, http.StatusUnauthorized, codeUnauthorized, "请先登录")
		return
	}
	sess, _, err := h.Service.WebSession(r.Context(), cookie.Value)
	if err != nil {
		h.clearSessionCookie(w, r)
		writeError(w, http.StatusUnauthorized, codeUnauthorized, "会话已失效，请重新登录")
		return
	}
	ip := clientIP(r)
	key := "totp:" + ip + ":" + sess.Username
	if h.limited(w, key) {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if sess.IsFull() {
		h.limit.reset(key)
		writeJSON(w, http.StatusOK, map[string]any{"username": sess.Username, "already_full": true})
		return
	}
	if err := h.Service.VerifySecondFactor(r.Context(), sess.Username, req.Code); err != nil {
		h.audit(r, sess.Username, "auth.totp", "user", sess.Username, "failure", nil)
		writeError(w, http.StatusUnauthorized, codeInvalidTOTP, "验证码无效或已使用")
		return
	}
	rotated, token, err := h.Service.RotateWebSession(r.Context(), sess, model.AuthFull)
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "无法完成登录")
		return
	}
	ttl := h.Service.TOTPSessionTTL()
	if err := h.Service.ExtendWebSession(r.Context(), rotated.ID, ttl); err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "无法延长会话")
		return
	}
	h.limit.reset(key)
	h.audit(r, sess.Username, "auth.totp", "user", sess.Username, "success", nil)
	h.setSessionCookieTTL(w, r, token, ttl)
	writeJSON(w, http.StatusOK, map[string]any{"username": rotated.Username, "session_id": rotated.ID})
}

func (h *handler) logout(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	_ = h.Service.RevokeWebSession(r.Context(), sess.ID)
	h.clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) reauth(w http.ResponseWriter, r *http.Request, sess model.WebSession, user model.User) {
	ip := clientIP(r)
	key := "reauth:" + ip + ":" + sess.Username
	if h.limited(w, key) {
		return
	}
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if h.Service.Authenticate(r.Context(), sess.Username, req.Password) == nil {
		writeError(w, http.StatusUnauthorized, codeInvalidCreds, "密码错误")
		return
	}
	if user.TOTPEnabled {
		if err := h.Service.VerifySecondFactor(r.Context(), sess.Username, req.Code); err != nil {
			writeError(w, http.StatusUnauthorized, codeInvalidTOTP, "验证码无效或已使用")
			return
		}
	}
	if err := h.Service.MarkReauth(r.Context(), sess.ID); err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "无法记录再认证")
		return
	}
	h.limit.reset(key)
	h.audit(r, sess.Username, "auth.reauth", "user", sess.Username, "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reauth_at": time.Now().UTC()})
}

func (h *handler) writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalid):
		writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
	case errors.Is(err, service.ErrForbidden):
		writeError(w, http.StatusForbidden, codeForbidden, "无权执行该操作")
	case errors.Is(err, service.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, codeInvalidCreds, "用户名或密码错误")
	case errors.Is(err, service.ErrSetupTokenInvalid):
		writeError(w, http.StatusBadRequest, codeInvalidSetupTok, "初始化令牌无效或已过期")
	case errors.Is(err, service.ErrSetupClosed):
		writeError(w, http.StatusConflict, codeSetupClosed, "系统已完成初始化")
	case errors.Is(err, service.ErrTOTPInvalid):
		writeError(w, http.StatusBadRequest, codeInvalidTOTP, "验证码无效或已使用")
	case errors.Is(err, service.ErrTOTPEnabled):
		writeError(w, http.StatusConflict, codeConflict, "已启用两步验证，请先关闭再重新绑定")
	case errors.Is(err, service.ErrTOTPNotEnabled):
		writeError(w, http.StatusConflict, codeConflict, "尚未启用两步验证")
	case errors.Is(err, service.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, codeUnauthorized, "会话已失效")
	case errors.Is(err, repository.ErrConflict):
		writeError(w, http.StatusConflict, codeConflict, "版本冲突，请刷新后重试")
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, codeNotFound, "目标不存在")
	default:
		h.Logger.Error("API 业务失败", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "服务内部错误")
	}
}
