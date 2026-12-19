package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jenvan/puretun/internal/model"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	"github.com/jenvan/puretun/internal/repository"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/util"
)

func (h *handler) withAdmin(fn func(http.ResponseWriter, *http.Request, model.WebSession, model.User)) http.HandlerFunc {
	return h.withSession(true, func(w http.ResponseWriter, r *http.Request, sess model.WebSession, user model.User) {
		if !user.IsAdmin() {
			writeError(w, http.StatusForbidden, codeForbidden, "需要管理员权限")
			return
		}
		fn(w, r, sess, user)
	})
}

func (h *handler) audit(r *http.Request, actor, action, targetType, targetID, outcome string, detail map[string]any) {
	_ = h.Service.Audit(r.Context(), service.AuditEvent{
		Actor: actor, Action: action, TargetType: targetType, TargetID: targetID, Outcome: outcome,
		IP: clientIP(r), Detail: detail,
	})
}

type adminUserView struct {
	model.User
	OnlineConnections  int  `json:"online_connections"`
	MappingCount       int  `json:"mapping_count"`
	AllowHTTPEffective bool `json:"allow_http_effective"`
	AllowTCPEffective  bool `json:"allow_tcp_effective"`
}

func (h *handler) adminUsers(w http.ResponseWriter, r *http.Request) {
	users, err := h.Service.Users(r.Context())
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	out := make([]adminUserView, 0, len(users))
	for _, u := range users {
		count, _ := h.Service.MappingCount(r.Context(), u.Username)
		out = append(out, adminUserView{
			User: u, OnlineConnections: h.Registry.ConnectionCount(u.Username), MappingCount: count,
			AllowHTTPEffective: h.Service.AllowHTTP(u), AllowTCPEffective: h.Service.AllowTCP(u),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

func (h *handler) adminCreateUser(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	var req struct {
		model.User
		Password      string `json:"password"`
		InheritExpiry bool   `json:"inherit_expiry"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Role = "user"
	if err := h.Service.CreateUser(r.Context(), req.User, req.Password, req.InheritExpiry); err != nil {
		h.audit(r, sess.Username, "user.create", "user", req.Username, "failure", nil)
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "user.create", "user", req.Username, "success", map[string]any{"role": "user"})
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) adminPatchUser(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	name := r.PathValue("name")
	var patch struct {
		Duration        *string `json:"duration"`
		Expiry          *string `json:"expiry"`
		Enabled         *bool   `json:"enabled"`
		AllowedPorts    []int   `json:"allowed_ports"`
		Password        *string `json:"password"`
		MaxConnections  *int    `json:"max_connections"`
		MaxMappings     *int    `json:"max_mappings"`
		AllowTCP        *bool   `json:"allow_tcp"`
		AllowEgress     *bool   `json:"allow_egress"`
		AllowHTTP       *bool   `json:"allow_http"`
		SubdomainPrefix *string `json:"subdomain_prefix"`
		ExpiryAt        *string `json:"expiry_at"`
		ResetQuotas     bool    `json:"reset_quotas"`
	}
	if !decodeJSON(w, r, &patch) {
		return
	}
	update := func(u *model.User) error {
		if patch.Duration != nil {
			d, err := util.ParseDuration(*patch.Duration)
			if err != nil {
				return service.ErrInvalid
			}
			u.Duration = d
		}
		if patch.Expiry != nil {
			d, err := util.ParseDuration(*patch.Expiry)
			if err != nil {
				return service.ErrInvalid
			}
			u.Expiry = d
		}
		if patch.Enabled != nil {
			u.Enabled = patch.Enabled
		}
		if patch.AllowedPorts != nil {
			u.AllowedPorts = patch.AllowedPorts
		}
		if patch.ResetQuotas {
			u.MaxConnections, u.MaxMappings, u.AllowTCP, u.AllowHTTP = nil, nil, nil, nil
		}
		if patch.MaxConnections != nil {
			v := *patch.MaxConnections
			u.MaxConnections = &v
		}
		if patch.MaxMappings != nil {
			v := *patch.MaxMappings
			u.MaxMappings = &v
		}
		if patch.AllowTCP != nil {
			v := *patch.AllowTCP
			u.AllowTCP = &v
		}
		if patch.AllowEgress != nil {
			v := *patch.AllowEgress
			u.AllowEgress = &v
		}
		if patch.AllowHTTP != nil {
			v := *patch.AllowHTTP
			u.AllowHTTP = &v
		}
		if patch.SubdomainPrefix != nil {
			u.SubdomainPrefix = strings.TrimSpace(*patch.SubdomainPrefix)
		}
		if patch.ExpiryAt != nil {
			if strings.TrimSpace(*patch.ExpiryAt) == "" {
				u.Expiry = 0
			} else {
				t, err := time.Parse(time.RFC3339, *patch.ExpiryAt)
				if err != nil {
					return service.ErrInvalid
				}
				d := t.Sub(u.CreatedAt)
				if d < 0 {
					d = time.Nanosecond
				}
				u.Expiry = d
			}
		}
		return nil
	}
	if patch.Password != nil && !h.requireFresh(w, sess) {
		return
	}
	if err := h.Service.EditUserAsAdmin(r.Context(), name, update, patch.Password); err != nil {
		h.audit(r, sess.Username, "user.update", "user", name, "failure", nil)
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "user.update", "user", name, "success", nil)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) adminDeleteUser(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	name := r.PathValue("name")
	if err := h.Service.DeleteUser(r.Context(), name); err != nil {
		h.audit(r, sess.Username, "user.delete", "user", name, "failure", nil)
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "user.delete", "user", name, "success", nil)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) adminResetTOTP(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	name := r.PathValue("name")
	if !h.requireFresh(w, sess) {
		return
	}
	if err := h.Service.ResetTOTP(r.Context(), name); err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "user.reset_totp", "user", name, "success", nil)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) adminMappings(w http.ResponseWriter, r *http.Request) {
	list, err := h.Service.Mappings(r.Context(), r.URL.Query().Get("username"))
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

func (h *handler) adminSetMappingEnabled(enabled bool) func(http.ResponseWriter, *http.Request, model.WebSession, model.User) {
	return func(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
		id := r.PathValue("id")
		m, err := h.Service.SetMappingEnabled(r.Context(), id, "", enabled)
		if err != nil {
			h.writeServiceError(w, err)
			return
		}
		action := "mapping.disable"
		if enabled {
			action = "mapping.enable"
		}
		h.audit(r, sess.Username, action, "mapping", id, "success", map[string]any{"owner": m.Username})
		writeJSON(w, http.StatusOK, h.mappingCard(m, requestScheme(r)))
	}
}

func (h *handler) adminDeleteMapping(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	id := r.PathValue("id")
	if err := h.Service.DeleteMapping(r.Context(), id, ""); err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "mapping.delete", "mapping", id, "success", nil)
	w.WriteHeader(http.StatusNoContent)
}

type adminConnectionView struct {
	ID         string          `json:"id"`
	Username   string          `json:"username"`
	RemoteAddr string          `json:"remote_addr"`
	StartedAt  time.Time       `json:"started_at"`
	ExpiresAt  time.Time       `json:"expires_at,omitempty"`
	Bindings   []adminBindView `json:"bindings"`
}

type adminBindView struct {
	ID          string `json:"id"`
	MappingID   string `json:"mapping_id,omitempty"`
	Type        string `json:"type"`
	Protocol    string `json:"protocol"`
	Subdomain   string `json:"subdomain,omitempty"`
	Port        int    `json:"port,omitempty"`
	LogicalPort int    `json:"logical_port,omitempty"`
	Enabled     bool   `json:"enabled"`
	BytesIn     int64  `json:"bytes_in"`
	BytesOut    int64  `json:"bytes_out"`
}

func buildAdminConnection(s *session.ConnSession) adminConnectionView {
	binds := s.Bindings()
	out := adminConnectionView{ID: s.ID, Username: s.Username, RemoteAddr: s.RemoteAddr, StartedAt: s.StartedAt, ExpiresAt: s.ExpiresAt}
	for _, b := range binds {
		out.Bindings = append(out.Bindings, adminBindView{
			ID: b.ID, MappingID: b.MappingID, Type: b.Type.String(), Protocol: b.Protocol,
			Subdomain: b.Subdomain, Port: b.Port, LogicalPort: b.LogicalPort, Enabled: b.Enabled(),
			BytesIn: b.BytesIn.Load(), BytesOut: b.BytesOut.Load(),
		})
	}
	return out
}

func (h *handler) adminConnections(w http.ResponseWriter, _ *http.Request) {
	snap := h.Registry.Snapshot()
	out := make([]adminConnectionView, 0, len(snap))
	for _, s := range snap {
		out = append(out, buildAdminConnection(s))
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": out})
}

func (h *handler) adminKickConnection(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	id := r.PathValue("id")
	if !h.Registry.Kick(id) {
		writeError(w, http.StatusNotFound, codeNotFound, "连接不存在")
		return
	}
	h.audit(r, sess.Username, "connection.kick", "connection", id, "success", nil)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) adminAdjustConnection(delta bool) http.HandlerFunc {
	return h.withAdmin(func(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
		var req struct {
			Duration string `json:"duration"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		d, err := util.ParseDuration(req.Duration)
		if err != nil || d <= 0 {
			writeError(w, http.StatusBadRequest, codeInvalidRequest, "时长无效")
			return
		}
		id := r.PathValue("id")
		var expires time.Time
		var ok bool
		action := "connection.extend"
		if delta {
			expires, ok = h.Registry.Extend(id, d)
		} else {
			expires, ok = h.Registry.Reduce(id, d)
			action = "connection.shrink"
		}
		if !ok {
			writeError(w, http.StatusNotFound, codeNotFound, "连接不存在")
			return
		}
		h.audit(r, sess.Username, action, "connection", id, "success", map[string]any{"duration": req.Duration})
		writeJSON(w, http.StatusOK, map[string]any{"expires_at": expires})
	})
}

func (h *handler) adminHistory(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	items, total, err := h.Service.ConnectionHistory(r.Context(), r.URL.Query().Get("username"), limit, offset)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"history": items, "total": total})
}

func (h *handler) adminAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	items, total, err := h.Service.AuditLogs(r.Context(), repository.AuditFilter{
		Actor: q.Get("actor"), Action: q.Get("action"), TargetType: q.Get("target_type"),
		Limit: limit, Offset: offset,
	})
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit": items, "total": total})
}

func (h *handler) adminSettings(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	view, err := h.Service.Settings(r.Context())
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *handler) adminPatchSetting(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	var req struct {
		Revision *int64  `json:"revision"`
		Value    *string `json:"value"`
		Unset    bool    `json:"unset"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Revision == nil || req.Unset == (req.Value != nil) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "必须提供 revision 且 value/unset 二选一")
		return
	}
	key := r.PathValue("key")
	view, err := h.Service.UpdateSetting(r.Context(), *req.Revision, key, req.Value)
	if err != nil {
		h.audit(r, sess.Username, "settings.update", "setting", key, "failure", nil)
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "settings.update", "setting", key, "success", map[string]any{"revision": view.Revision})
	writeJSON(w, http.StatusOK, view)
}

func (h *handler) adminCerts(w http.ResponseWriter, r *http.Request) {
	active := []httpproxy.CertInfo{}
	if h.CertMgr != nil {
		active = h.CertMgr.List()
	}
	uploaded, err := h.Service.Certificates(r.Context())
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"certs": active, "uploaded": uploaded})
}

// reloadCertificates 合并配置文件证书与后台上传证书；失败保留旧集合。
func (h *handler) reloadCertificates(r *http.Request) error {
	if h.CertMgr == nil {
		return errors.New("未配置 TLS")
	}
	uploaded, err := h.Service.UploadedCertificates(r.Context())
	if err != nil {
		return err
	}
	return h.CertMgr.ReloadAll(h.CertConf(), uploaded)
}

func (h *handler) adminUploadCert(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	var req struct {
		Name string `json:"name"`
		Cert string `json:"cert"`
		Key  string `json:"key"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	meta, err := h.Service.UploadCertificate(r.Context(), req.Name, []byte(req.Cert), []byte(req.Key))
	if err != nil {
		h.audit(r, sess.Username, "cert.upload", "cert", req.Name, "failure", nil)
		h.writeServiceError(w, err)
		return
	}
	if err := h.reloadCertificates(r); err != nil {
		h.audit(r, sess.Username, "cert.upload", "cert", req.Name, "failure", nil)
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "证书已保存但热加载失败："+err.Error())
		return
	}
	h.audit(r, sess.Username, "cert.upload", "cert", meta.Name, "success", map[string]any{"not_after": meta.NotAfter})
	writeJSON(w, http.StatusCreated, meta)
}

func (h *handler) adminDeleteCert(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	id := r.PathValue("id")
	if err := h.Service.DeleteCertificate(r.Context(), id); err != nil {
		h.audit(r, sess.Username, "cert.delete", "cert", id, "failure", nil)
		h.writeServiceError(w, err)
		return
	}
	if err := h.reloadCertificates(r); err != nil {
		h.audit(r, sess.Username, "cert.delete", "cert", id, "failure", nil)
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "证书已删除但热加载失败："+err.Error())
		return
	}
	h.audit(r, sess.Username, "cert.delete", "cert", id, "success", nil)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) adminReloadCerts(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	if h.CertMgr == nil {
		writeError(w, http.StatusNotFound, codeNotFound, "未配置 TLS")
		return
	}
	if err := h.reloadCertificates(r); err != nil {
		h.audit(r, sess.Username, "cert.reload", "cert", "", "failure", nil)
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "证书加载失败，已保留旧证书")
		return
	}
	h.audit(r, sess.Username, "cert.reload", "cert", "", "success", nil)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) adminOverview(w http.ResponseWriter, r *http.Request) {
	users, err := h.Service.Users(r.Context())
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	snap := h.Registry.Snapshot()
	onlineUsers := map[string]struct{}{}
	for _, s := range snap {
		onlineUsers[s.Username] = struct{}{}
	}
	allMappings, _ := h.Service.Mappings(r.Context(), "")
	onlineMappings := 0
	for _, m := range allMappings {
		if m.Online {
			onlineMappings++
		}
	}
	top, _ := h.Service.TrafficTop(r.Context(), 7, 5)
	certs := []any{}
	if h.CertMgr != nil {
		for _, c := range h.CertMgr.List() {
			certs = append(certs, c)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users_total":        len(users),
		"users_online":       len(onlineUsers),
		"connections_online": len(snap),
		"mappings_total":     len(allMappings),
		"mappings_online":    onlineMappings,
		"top_users":          top,
		"certs":              certs,
		"version":            h.Version,
		"build_time":         h.BuildTime,
		"refresh_seconds":    30,
	})
}

func (h *handler) adminBackups(w http.ResponseWriter, _ *http.Request) {
	dir := h.backupDir()
	pending := ""
	if data, err := os.ReadFile(filepath.Join(dir, "restore.pending")); err == nil {
		pending = strings.TrimSpace(string(data))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"backups": []any{}})
		return
	}
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, map[string]any{"name": e.Name(), "size": info.Size(), "created_at": info.ModTime()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": out, "pending_restore": pending})
}

func (h *handler) adminStageRestore(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	const maxRestoreSize = 512 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxRestoreSize)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "读取上传文件失败或文件过大")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "缺少备份文件")
		return
	}
	defer file.Close()
	dir := h.backupDir()
	if err = os.MkdirAll(dir, 0o700); err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "无法创建备份目录")
		return
	}
	tmp, err := os.CreateTemp(dir, ".restore-upload-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "无法保存上传文件")
		return
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err = io.Copy(tmp, file); err != nil {
		_ = tmp.Close()
		cleanup()
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "读取上传文件失败")
		return
	}
	if err = tmp.Close(); err != nil {
		cleanup()
		writeError(w, http.StatusInternalServerError, codeInternal, "保存上传文件失败")
		return
	}
	if err = h.Service.ValidateBackup(r.Context(), tmpName); err != nil {
		cleanup()
		h.audit(r, sess.Username, "backup.restore", "database", "upload", "failure", nil)
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "备份校验失败："+err.Error())
		return
	}
	name := "restore-" + time.Now().UTC().Format("20060102T150405.000000000Z") + ".db"
	if err = os.Rename(tmpName, filepath.Join(dir, name)); err != nil {
		cleanup()
		writeError(w, http.StatusInternalServerError, codeInternal, "保存备份文件失败")
		return
	}
	// 运行中的数据库不能安全地在进程内替换；写入待恢复标记，下次启动前应用。
	if err = os.WriteFile(filepath.Join(dir, "restore.pending"), []byte(name), 0o600); err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "写入待恢复标记失败")
		return
	}
	h.audit(r, sess.Username, "backup.restore", "database", name, "success", nil)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"name": name, "pending_restore": name,
		"message": "备份已校验并排队，重启服务后生效",
	})
}

func (h *handler) adminDownloadBackup(w http.ResponseWriter, r *http.Request, _ model.WebSession, _ model.User) {
	name := r.PathValue("name")
	if name == "" || name != filepath.Base(name) || !strings.HasSuffix(name, ".db") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeFile(w, r, filepath.Join(h.backupDir(), name))
}

func (h *handler) adminCreateBackup(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	dir := h.backupDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "无法创建备份目录")
		return
	}
	name := "puretun-" + time.Now().UTC().Format("20060102T150405Z") + ".db"
	path := filepath.Join(dir, name)
	if err := h.Service.Backup(r.Context(), path); err != nil {
		h.audit(r, sess.Username, "backup.create", "database", name, "failure", nil)
		writeError(w, http.StatusInternalServerError, codeInternal, "备份失败")
		return
	}
	h.audit(r, sess.Username, "backup.create", "database", name, "success", nil)
	writeJSON(w, http.StatusCreated, map[string]string{"name": name, "path": path})
}

func (h *handler) backupDir() string {
	dir := filepath.Dir(h.Service.DatabasePath())
	if dir == "." || dir == "" {
		dir = "."
	}
	return filepath.Join(dir, "backups")
}

func (h *handler) adminRateLimits(w http.ResponseWriter, _ *http.Request) {
	type ban struct {
		Source    string    `json:"source"`
		IP        string    `json:"ip"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	out := []ban{}
	if h.SSHLimiter != nil {
		for _, b := range h.SSHLimiter.Bans() {
			out = append(out, ban{Source: "ssh", IP: b.IP, ExpiresAt: b.ExpiresAt})
		}
	}
	for _, b := range h.limit.bans() {
		out = append(out, ban{Source: "web", IP: b.ip, ExpiresAt: b.expiresAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"bans": out})
}

func (h *handler) adminUnban(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	ip := r.PathValue("ip")
	if h.SSHLimiter != nil {
		h.SSHLimiter.Unban(ip)
	}
	h.limit.unban(ip)
	h.audit(r, sess.Username, "ratelimit.unban", "ip", ip, "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ip": ip})
}
