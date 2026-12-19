package api

import (
	"crypto/subtle"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/model"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	"github.com/jenvan/puretun/internal/remote"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/util/httpinfo"
	"github.com/jenvan/puretun/internal/util/ratelimit"
)

// Deps 是 Web API 的运行时依赖。
type Deps struct {
	Service   *service.Service
	Web       http.Handler
	Logger    *slog.Logger
	RateLimit config.RateLimit

	Registry   *session.Registry
	CertMgr    *httpproxy.CertManager
	CertConf   func() []httpproxy.CertConfig
	SSHLimiter interface {
		Bans() []ratelimit.Ban
		Unban(string) bool
	}
	Version   string
	BuildTime string
	Remote    *remote.Manager
}

type handler struct {
	Deps
	limit *limiter
}

// NewHandler 注册 Web API 并返回带安全中间件的处理器。
func NewHandler(d Deps) http.Handler {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	h := &handler{Deps: d, limit: newLimiter(d.RateLimit.Window, d.RateLimit.MaxAttempts, d.RateLimit.BanDuration)}
	if !d.RateLimit.IsEnabled() {
		h.limit.max = 0
	}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /manifest.webmanifest", h.pwaManifestHandler)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /api/auth/csrf", h.csrfHandler)
	mux.HandleFunc("GET /api/site", h.siteInfo)
	mux.HandleFunc("GET /api/setup/status", h.setupStatus)
	mux.HandleFunc("POST /api/setup", h.setup)
	mux.HandleFunc("POST /api/auth/login", h.login)
	mux.HandleFunc("POST /api/auth/totp", h.completeTOTP)
	mux.HandleFunc("POST /api/auth/logout", h.withSession(false, h.logout))
	mux.HandleFunc("POST /api/auth/reauth", h.withSession(true, h.reauth))

	mux.HandleFunc("GET /api/me", h.withSession(false, h.profile))
	mux.HandleFunc("POST /api/me/password", h.withSession(true, h.changePassword))
	mux.HandleFunc("GET /api/me/keys", h.withSession(true, h.listKeys))
	mux.HandleFunc("POST /api/me/keys", h.withSession(true, h.addKey))
	mux.HandleFunc("DELETE /api/me/keys/{name}", h.withSession(true, h.deleteKey))
	mux.HandleFunc("GET /api/me/sessions", h.withSession(true, h.listSessions))
	mux.HandleFunc("DELETE /api/me/sessions/{id}", h.withSession(true, h.revokeSession))
	mux.HandleFunc("POST /api/me/sessions/revoke-others", h.withSession(true, h.revokeOtherSessions))
	mux.HandleFunc("POST /api/me/totp/setup", h.withSession(true, h.totpSetup))
	mux.HandleFunc("POST /api/me/totp/enable", h.withSession(true, h.totpEnable))
	mux.HandleFunc("POST /api/me/totp/disable", h.withSession(true, h.totpDisable))
	mux.HandleFunc("POST /api/me/recovery-codes", h.withSession(true, h.regenerateRecoveryCodes))

	mux.HandleFunc("GET /api/mappings", h.withSession(true, h.listMappings))
	mux.HandleFunc("POST /api/mappings", h.withSession(true, h.createMapping))
	mux.HandleFunc("PATCH /api/mappings/{id}", h.withSession(true, h.updateMapping))
	mux.HandleFunc("DELETE /api/mappings/{id}", h.withSession(true, h.deleteMapping))
	mux.HandleFunc("POST /api/mappings/{id}/enable", h.withSession(true, h.setMappingEnabled(true)))
	mux.HandleFunc("POST /api/mappings/{id}/disable", h.withSession(true, h.setMappingEnabled(false)))
	mux.HandleFunc("GET /api/mappings/{id}/rdp-certificate", h.withSession(true, h.rdpCertificate))
	mux.HandleFunc("GET /api/mappings/{id}/keys", h.withSession(true, h.listMappingKeys))
	mux.HandleFunc("POST /api/mappings/{id}/keys", h.withSession(true, h.addMappingKey))
	mux.HandleFunc("DELETE /api/mappings/{id}/keys/{keyID}", h.withSession(true, h.deleteMappingKey))
	mux.HandleFunc("GET /authorize", h.authorize)
	mux.HandleFunc("GET /api/ws/remote/{id}", h.wsSSH)
	mux.HandleFunc("GET /api/ws/vnc/{id}", h.wsVNC)
	mux.HandleFunc("GET /api/ws/rdp/{id}", h.wsRDP)

	// --- 管理面 ---
	mux.HandleFunc("GET /api/admin/overview", h.withAdmin(func(w http.ResponseWriter, r *http.Request, _ model.WebSession, _ model.User) { h.adminOverview(w, r) }))
	mux.HandleFunc("GET /api/admin/users", h.withAdmin(func(w http.ResponseWriter, r *http.Request, _ model.WebSession, _ model.User) { h.adminUsers(w, r) }))
	mux.HandleFunc("POST /api/admin/users", h.withAdmin(h.adminCreateUser))
	mux.HandleFunc("PATCH /api/admin/users/{name}", h.withAdmin(h.adminPatchUser))
	mux.HandleFunc("DELETE /api/admin/users/{name}", h.withAdmin(h.adminDeleteUser))
	mux.HandleFunc("POST /api/admin/users/{name}/reset-totp", h.withAdmin(h.adminResetTOTP))
	mux.HandleFunc("GET /api/admin/mappings", h.withAdmin(func(w http.ResponseWriter, r *http.Request, _ model.WebSession, _ model.User) { h.adminMappings(w, r) }))
	mux.HandleFunc("POST /api/admin/mappings/{id}/enable", h.withAdmin(h.adminSetMappingEnabled(true)))
	mux.HandleFunc("POST /api/admin/mappings/{id}/disable", h.withAdmin(h.adminSetMappingEnabled(false)))
	mux.HandleFunc("DELETE /api/admin/mappings/{id}", h.withAdmin(h.adminDeleteMapping))
	mux.HandleFunc("GET /api/admin/connections", h.withAdmin(func(w http.ResponseWriter, r *http.Request, _ model.WebSession, _ model.User) {
		h.adminConnections(w, r)
	}))
	mux.HandleFunc("DELETE /api/admin/connections/{id}", h.withAdmin(h.adminKickConnection))
	mux.HandleFunc("POST /api/admin/connections/{id}/extend", h.adminAdjustConnection(true))
	mux.HandleFunc("POST /api/admin/connections/{id}/shrink", h.adminAdjustConnection(false))
	mux.HandleFunc("GET /api/admin/history", h.withAdmin(func(w http.ResponseWriter, r *http.Request, _ model.WebSession, _ model.User) { h.adminHistory(w, r) }))
	mux.HandleFunc("GET /api/admin/audit", h.withAdmin(func(w http.ResponseWriter, r *http.Request, _ model.WebSession, _ model.User) { h.adminAudit(w, r) }))
	mux.HandleFunc("GET /api/admin/settings", h.withAdmin(h.adminSettings))
	mux.HandleFunc("PATCH /api/admin/settings/{key}", h.withAdmin(h.adminPatchSetting))
	mux.HandleFunc("GET /api/admin/certs", h.withAdmin(func(w http.ResponseWriter, r *http.Request, _ model.WebSession, _ model.User) { h.adminCerts(w, r) }))
	mux.HandleFunc("POST /api/admin/certs/reload", h.withAdmin(h.adminReloadCerts))
	mux.HandleFunc("POST /api/admin/certs", h.withAdmin(h.adminUploadCert))
	mux.HandleFunc("DELETE /api/admin/certs/{id}", h.withAdmin(h.adminDeleteCert))
	mux.HandleFunc("GET /api/admin/backups", h.withAdmin(func(w http.ResponseWriter, r *http.Request, _ model.WebSession, _ model.User) { h.adminBackups(w, r) }))
	mux.HandleFunc("GET /api/admin/backups/{name}", h.withAdmin(h.adminDownloadBackup))
	mux.HandleFunc("POST /api/admin/backups/restore", h.withAdmin(h.adminStageRestore))
	mux.HandleFunc("POST /api/admin/backups", h.withAdmin(h.adminCreateBackup))
	mux.HandleFunc("GET /api/admin/rate-limits", h.withAdmin(func(w http.ResponseWriter, r *http.Request, _ model.WebSession, _ model.User) {
		h.adminRateLimits(w, r)
	}))
	mux.HandleFunc("DELETE /api/admin/rate-limits/{ip}", h.withAdmin(h.adminUnban))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "接口不存在")
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "接口不存在")
	})
	mux.HandleFunc("/ws/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "WebSocket 接口尚未开放")
	})
	mux.HandleFunc("/webhooks/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "webhook 尚未定义")
	})
	mux.HandleFunc("/", d.Web.ServeHTTP)

	return h.middleware(mux)
}

func (h *handler) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				h.Logger.Error("API panic", "panic", rec)
				writeError(w, http.StatusInternalServerError, codeInternal, "服务内部错误")
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if secureRequest(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		h.ensureCSRF(w, r)
		if isUnsafe(r.Method) && !h.checkCSRF(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isUnsafe(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// secureRequest 以实际请求协议决定 cookie 前缀与 Secure，
// 避免 HTTP 请求被写入 Secure 的 __Host- cookie 而被浏览器丢弃。
func secureRequest(r *http.Request) bool { return httpinfo.Secure(r) }

func requestScheme(r *http.Request) string {
	if secureRequest(r) {
		return "https"
	}
	return "http"
}

func (h *handler) sessionCookieName(r *http.Request) string {
	if secureRequest(r) {
		return "__Host-puretun_session"
	}
	return "puretun_session"
}

func (h *handler) csrfCookieName(r *http.Request) string {
	if secureRequest(r) {
		return "__Host-puretun_csrf"
	}
	return "puretun_csrf"
}

func (h *handler) setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge int, httpOnly bool) {
	c := &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: httpOnly, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode,
	}
	http.SetCookie(w, c)
}

func (h *handler) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	ttl := int((12 * time.Hour).Seconds())
	if cfg, err := h.Service.SettingsCached(); err == nil {
		ttl = int(cfg.Web.SessionTTL.Seconds())
	}
	h.setCookie(w, r, h.sessionCookieName(r), token, ttl, true)
}

func (h *handler) setSessionCookieTTL(w http.ResponseWriter, r *http.Request, token string, ttl time.Duration) {
	h.setCookie(w, r, h.sessionCookieName(r), token, int(ttl.Seconds()), true)
}

func (h *handler) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	h.setCookie(w, r, h.sessionCookieName(r), "", -1, true)
}

// ensureCSRF 在任何请求上保证存在可被前端读取的 CSRF cookie。
func (h *handler) ensureCSRF(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/auth/csrf" {
		return // 由 csrfHandler 生成，避免同一响应重复 Set-Cookie
	}
	if _, err := r.Cookie(h.csrfCookieName(r)); err == nil {
		return
	}
	token, _, err := auth.NewToken()
	if err != nil {
		return
	}
	h.setCookie(w, r, h.csrfCookieName(r), token, 0, false)
}

// checkCSRF 校验 Origin 与双提交 CSRF token；失败直接写响应。
func (h *handler) checkCSRF(w http.ResponseWriter, r *http.Request) bool {
	if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(r, origin) {
		writeError(w, http.StatusForbidden, codeForbidden, "来源不被允许")
		return false
	}
	cookie, err := r.Cookie(h.csrfCookieName(r))
	if err != nil || cookie.Value == "" {
		writeError(w, http.StatusForbidden, codeForbidden, "缺少 CSRF 凭据")
		return false
	}
	header := r.Header.Get("X-CSRF-Token")
	if header == "" || subtle.ConstantTimeCompare([]byte(header), []byte(cookie.Value)) != 1 {
		writeError(w, http.StatusForbidden, codeForbidden, "CSRF 校验失败")
		return false
	}
	return true
}

// sameOrigin 严格比较 scheme、主机名与端口；Host 校验不能忽略端口或协议，
// 否则同主机其他端口上的用户服务可以借助 cookie 发起 CSRF/WebSocket 请求。
func sameOrigin(r *http.Request, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" || scheme != requestScheme(r) {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	port := u.Port()
	if port == "" {
		port = defaultOriginPort(scheme)
	}
	reqHost, reqPort, ok := requestHostPort(r)
	if !ok {
		return false
	}
	return host == reqHost && port == reqPort
}

func defaultOriginPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

func requestHostPort(r *http.Request) (string, string, bool) {
	hostport := strings.TrimSuffix(strings.ToLower(r.Host), ".")
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host, port = hostport, ""
	}
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if host == "" {
		return "", "", false
	}
	if port == "" {
		port = defaultOriginPort(requestScheme(r))
	}
	return host, port, true
}

func normalizeHost(hostport string) string {
	h := hostport
	if i := strings.LastIndex(h, ":"); i > 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	return strings.TrimSuffix(strings.ToLower(h), ".")
}

func (h *handler) csrfHandler(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(h.csrfCookieName(r))
	if err != nil || cookie.Value == "" {
		token, _, genErr := auth.NewToken()
		if genErr != nil {
			writeError(w, http.StatusInternalServerError, codeInternal, "无法生成 CSRF 凭据")
			return
		}
		h.setCookie(w, r, h.csrfCookieName(r), token, 0, false)
		cookie = &http.Cookie{Value: token}
	}
	writeJSON(w, http.StatusOK, map[string]string{"csrf_token": cookie.Value})
}

// withSession 解析会话并注入处理函数；full=true 时拒绝待完成 TOTP 的会话。
func (h *handler) withSession(full bool, fn func(http.ResponseWriter, *http.Request, model.WebSession, model.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(h.sessionCookieName(r))
		if err != nil || cookie.Value == "" {
			writeError(w, http.StatusUnauthorized, codeUnauthorized, "请先登录")
			return
		}
		sess, user, err := h.Service.WebSession(r.Context(), cookie.Value)
		if err != nil {
			h.clearSessionCookie(w, r)
			writeError(w, http.StatusUnauthorized, codeUnauthorized, "会话已失效，请重新登录")
			return
		}
		if full && !sess.IsFull() {
			writeError(w, http.StatusForbidden, codeTOTPRequired, "需要完成两步验证")
			return
		}
		fn(w, r, sess, user)
	}
}

// requireFresh 要求会话在 reauth_ttl 内完成过再认证。
func (h *handler) requireFresh(w http.ResponseWriter, sess model.WebSession) bool {
	if h.Service.ReauthFresh(sess) {
		return true
	}
	writeError(w, http.StatusForbidden, codeReauthRequired, "该操作需要重新验证身份")
	return false
}

func clientIP(r *http.Request) string { return httpinfo.ClientIP(r) }

func (h *handler) limited(w http.ResponseWriter, key string) bool {
	ok, retry := h.limit.allow(key)
	if !ok {
		w.Header().Set("Retry-After", strings.TrimSuffix(retry.Round(time.Second).String(), "s")+"")
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "尝试过于频繁，请稍后再试")
		return true
	}
	return false
}
