package admin

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/jenvan/puretun/internal/model"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	"github.com/jenvan/puretun/internal/repository"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/util"
	"github.com/jenvan/puretun/internal/util/ratelimit"
)

// Deps 汇总 handler 需要的运行时依赖。
type Deps struct {
	Registry *session.Registry
	Service  *service.Service
	CertMgr  *httpproxy.CertManager // 可为 nil（无 HTTPS）
	CertConf func() []httpproxy.CertConfig
	// SSHLimiter 用于本机查看/解除 SSH 鉴权封禁。
	SSHLimiter interface {
		Bans() []ratelimit.Ban
		Unban(string) bool
	}
}

// audit 记录本机 CLI 操作；失败不影响业务返回。
func (d Deps) audit(r *http.Request, action, targetType, targetID string, detail map[string]any) {
	_ = d.Service.Audit(r.Context(), service.AuditEvent{
		Actor: "local-cli", Action: action, TargetType: targetType, TargetID: targetID,
		Outcome: "success", IP: "unix", Detail: detail,
	})
}

// NewHandler 注册所有 admin 路由到 mux 并返回。
func NewHandler(deps Deps) http.Handler {
	mux := http.NewServeMux()

	// --- Sessions ---
	mux.HandleFunc("GET /api/connections", func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(w, http.StatusOK, sessionList(deps.Registry))
	})
	mux.HandleFunc("GET /api/connections/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		for _, c := range deps.Registry.Snapshot() {
			if c.ID == id {
				respondJSON(w, http.StatusOK, buildSessionView(c))
				return
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	})
	mux.HandleFunc("DELETE /api/connections/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !deps.Registry.Kick(r.PathValue("id")) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		deps.audit(r, "connection.kick", "connection", r.PathValue("id"), nil)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/connections/{id}/extend", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Delta string }
		if !decodeJSON(w, r, &req) {
			return
		}
		d, err := util.ParseDuration(req.Delta)
		if err != nil {
			http.Error(w, "invalid delta: "+err.Error(), http.StatusBadRequest)
			return
		}
		expires, ok := deps.Registry.Extend(r.PathValue("id"), d)
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		respondJSON(w, http.StatusOK, map[string]any{"expires_at": expires})
	})
	mux.HandleFunc("POST /api/connections/{id}/reduce", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Delta string }
		if !decodeJSON(w, r, &req) {
			return
		}
		d, err := util.ParseDuration(req.Delta)
		if err != nil {
			http.Error(w, "invalid delta: "+err.Error(), http.StatusBadRequest)
			return
		}
		expires, ok := deps.Registry.Reduce(r.PathValue("id"), d)
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		respondJSON(w, http.StatusOK, map[string]any{"expires_at": expires})
	})

	// --- Users ---
	mux.HandleFunc("GET /api/users", func(w http.ResponseWriter, r *http.Request) {
		users, err := deps.Service.Users(r.Context())
		if writeError(w, err) {
			return
		}
		respondJSON(w, http.StatusOK, users)
	})
	mux.HandleFunc("POST /api/users", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			model.User
			Password      string
			InheritExpiry bool
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		req.Role = "user"
		if writeError(w, deps.Service.CreateUser(r.Context(), req.User, req.Password, req.InheritExpiry)) {
			return
		}
		deps.audit(r, "user.create", "user", req.Username, nil)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /api/users/{name}", func(w http.ResponseWriter, r *http.Request) {
		if writeError(w, deps.Service.DeleteUser(r.Context(), r.PathValue("name"))) {
			return
		}
		deps.audit(r, "user.delete", "user", r.PathValue("name"), nil)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PATCH /api/users/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		var patch struct {
			Duration       *string `json:"duration"`
			Enabled        *bool   `json:"enabled"`
			AllowedPorts   []int   `json:"allowed_ports"`
			Expiry         *string `json:"expiry"`
			Password       *string `json:"password"`
			MaxConnections *int    `json:"max_connections"`
			MaxMappings    *int    `json:"max_mappings"`
			AllowTCP       *bool   `json:"allow_tcp"`
			AllowEgress    *bool   `json:"allow_egress"`
			ResetQuotas    bool    `json:"reset_quotas"`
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
				u.MaxConnections, u.MaxMappings, u.AllowTCP = nil, nil, nil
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
			return nil
		}
		if writeError(w, deps.Service.EditUserAsAdmin(r.Context(), name, update, patch.Password)) {
			return
		}
		deps.audit(r, "user.update", "user", name, nil)
		w.WriteHeader(http.StatusNoContent)
	})

	// --- SSH keys ---
	mux.HandleFunc("GET /api/users/{name}/keys", func(w http.ResponseWriter, r *http.Request) {
		keys, err := deps.Service.SSHKeys(r.Context(), r.PathValue("name"))
		if writeError(w, err) {
			return
		}
		respondJSON(w, http.StatusOK, keys)
	})
	mux.HandleFunc("POST /api/users/{name}/keys", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name      string `json:"name"`
			PublicKey string `json:"public_key"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		key, err := deps.Service.AddSSHKey(r.Context(), r.PathValue("name"), req.Name, []byte(req.PublicKey))
		if writeError(w, err) {
			return
		}
		deps.audit(r, "key.add", "user", r.PathValue("name"), map[string]any{"key": req.Name})
		respondJSON(w, http.StatusCreated, key)
	})
	mux.HandleFunc("DELETE /api/users/{name}/keys/{key}", func(w http.ResponseWriter, r *http.Request) {
		if writeError(w, deps.Service.DeleteSSHKey(r.Context(), r.PathValue("name"), r.PathValue("key"))) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /api/users/{name}/totp/reset", func(w http.ResponseWriter, r *http.Request) {
		if writeError(w, deps.Service.ResetTOTP(r.Context(), r.PathValue("name"))) {
			return
		}
		deps.audit(r, "user.reset_totp", "user", r.PathValue("name"), nil)
		w.WriteHeader(http.StatusNoContent)
	})

	// --- Mappings ---
	mux.HandleFunc("GET /api/mappings", func(w http.ResponseWriter, r *http.Request) {
		list, err := deps.Service.Mappings(r.Context(), r.URL.Query().Get("username"))
		if writeError(w, err) {
			return
		}
		respondJSON(w, http.StatusOK, list)
	})
	mux.HandleFunc("POST /api/mappings", func(w http.ResponseWriter, r *http.Request) {
		var in service.MappingInput
		if !decodeJSON(w, r, &in) {
			return
		}
		m, err := deps.Service.CreateMapping(r.Context(), in)
		if writeError(w, err) {
			return
		}
		deps.audit(r, "mapping.create", "mapping", m.ID, map[string]any{"owner": m.Username, "protocol": m.Protocol})
		respondJSON(w, http.StatusCreated, m)
	})
	mux.HandleFunc("GET /api/mappings/{id}", func(w http.ResponseWriter, r *http.Request) {
		m, err := deps.Service.Mapping(r.Context(), r.PathValue("id"), r.URL.Query().Get("username"))
		if writeError(w, err) {
			return
		}
		respondJSON(w, http.StatusOK, service.MappingView{Mapping: m, Online: deps.Registry.MappingOnline(m.ID)})
	})
	mux.HandleFunc("PATCH /api/mappings/{id}", func(w http.ResponseWriter, r *http.Request) {
		var patch service.MappingPatch
		if !decodeJSON(w, r, &patch) {
			return
		}
		result, err := deps.Service.UpdateMapping(r.Context(), r.PathValue("id"), r.URL.Query().Get("username"), patch)
		if writeError(w, err) {
			return
		}
		deps.audit(r, "mapping.update", "mapping", r.PathValue("id"), nil)
		respondJSON(w, http.StatusOK, result)
	})
	mux.HandleFunc("POST /api/mappings/{id}/enable", func(w http.ResponseWriter, r *http.Request) {
		m, err := deps.Service.SetMappingEnabled(r.Context(), r.PathValue("id"), r.URL.Query().Get("username"), true)
		if writeError(w, err) {
			return
		}
		deps.audit(r, "mapping.enable", "mapping", m.ID, nil)
		respondJSON(w, http.StatusOK, m)
	})
	mux.HandleFunc("POST /api/mappings/{id}/disable", func(w http.ResponseWriter, r *http.Request) {
		m, err := deps.Service.SetMappingEnabled(r.Context(), r.PathValue("id"), r.URL.Query().Get("username"), false)
		if writeError(w, err) {
			return
		}
		deps.audit(r, "mapping.disable", "mapping", m.ID, nil)
		respondJSON(w, http.StatusOK, m)
	})
	mux.HandleFunc("DELETE /api/mappings/{id}", func(w http.ResponseWriter, r *http.Request) {
		if writeError(w, deps.Service.DeleteMapping(r.Context(), r.PathValue("id"), r.URL.Query().Get("username"))) {
			return
		}
		deps.audit(r, "mapping.delete", "mapping", r.PathValue("id"), nil)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/mappings/save-temp", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Username  string               `json:"username"`
			BindingID string               `json:"binding_id"`
			Mapping   service.MappingInput `json:"mapping"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		in := req.Mapping
		in.Username = req.Username
		m, err := deps.Service.SaveTempMapping(r.Context(), req.Username, req.BindingID, in)
		if writeError(w, err) {
			return
		}
		respondJSON(w, http.StatusCreated, m)
	})

	// --- 审计、历史、封禁与证书（本机管理） ---
	mux.HandleFunc("GET /api/audit", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		items, total, err := deps.Service.AuditLogs(r.Context(), repository.AuditFilter{
			Actor: r.URL.Query().Get("actor"), Action: r.URL.Query().Get("action"),
			Limit: limit, Offset: offset,
		})
		if writeError(w, err) {
			return
		}
		respondJSON(w, http.StatusOK, map[string]any{"audit": items, "total": total})
	})
	mux.HandleFunc("GET /api/history", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		items, total, err := deps.Service.ConnectionHistory(r.Context(), r.URL.Query().Get("username"), limit, offset)
		if writeError(w, err) {
			return
		}
		respondJSON(w, http.StatusOK, map[string]any{"history": items, "total": total})
	})
	mux.HandleFunc("GET /api/ratelimit", func(w http.ResponseWriter, _ *http.Request) {
		bans := []ratelimit.Ban{}
		if deps.SSHLimiter != nil {
			bans = deps.SSHLimiter.Bans()
		}
		respondJSON(w, http.StatusOK, map[string]any{"bans": bans})
	})
	mux.HandleFunc("DELETE /api/ratelimit/{ip}", func(w http.ResponseWriter, r *http.Request) {
		if deps.SSHLimiter != nil {
			deps.SSHLimiter.Unban(r.PathValue("ip"))
		}
		deps.audit(r, "ratelimit.unban", "ip", r.PathValue("ip"), nil)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/certs", func(w http.ResponseWriter, _ *http.Request) {
		if deps.CertMgr == nil {
			respondJSON(w, http.StatusOK, map[string]any{"certs": []any{}})
			return
		}
		respondJSON(w, http.StatusOK, map[string]any{"certs": deps.CertMgr.List()})
	})

	// --- 初始化令牌（仅 Unix socket，本地救援用） ---
	mux.HandleFunc("POST /api/setup/token", func(w http.ResponseWriter, r *http.Request) {
		token, expires, err := deps.Service.IssueSetupToken(r.Context())
		if writeError(w, err) {
			return
		}
		respondJSON(w, http.StatusOK, map[string]any{"token": token, "expires_at": expires})
	})

	// --- Settings ---
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		view, err := deps.Service.Settings(r.Context())
		if !writeError(w, err) {
			respondJSON(w, http.StatusOK, view)
		}
	})
	mux.HandleFunc("PATCH /api/settings/{key}", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Revision *int64
			Value    *string
			Unset    bool
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		if req.Revision == nil || req.Unset == (req.Value != nil) {
			writeError(w, service.ErrInvalid)
			return
		}
		view, err := deps.Service.UpdateSetting(r.Context(), *req.Revision, r.PathValue("key"), req.Value)
		if !writeError(w, err) {
			deps.audit(r, "settings.update", "setting", r.PathValue("key"), nil)
			respondJSON(w, http.StatusOK, view)
		}
	})

	mux.HandleFunc("POST /api/database/backup", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Path string }
		if !decodeJSON(w, r, &req) {
			return
		}
		if !filepath.IsAbs(req.Path) {
			writeError(w, service.ErrInvalid)
			return
		}
		if err := deps.Service.Backup(r.Context(), req.Path); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		deps.audit(r, "backup.create", "database", filepath.Base(req.Path), nil)
		w.WriteHeader(http.StatusNoContent)
	})

	// --- Stats ---
	mux.HandleFunc("GET /api/stats", func(w http.ResponseWriter, _ *http.Request) {
		sessions := deps.Registry.Snapshot()
		type userStat struct {
			Username string `json:"username"`
			BytesIn  int64  `json:"bytes_in"`
			BytesOut int64  `json:"bytes_out"`
		}
		stats := map[string]*userStat{}
		for _, s := range sessions {
			ts := stats[s.Username]
			if ts == nil {
				ts = &userStat{Username: s.Username}
				stats[s.Username] = ts
			}
			for _, b := range s.Bindings() {
				ts.BytesIn += b.BytesIn.Load()
				ts.BytesOut += b.BytesOut.Load()
			}
		}
		list := make([]*userStat, 0, len(stats))
		for _, v := range stats {
			list = append(list, v)
		}
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		bindings := 0
		for _, sess := range sessions {
			bindings += len(sess.Bindings())
		}
		respondJSON(w, http.StatusOK, map[string]any{
			"active_sessions": len(sessions),
			"active_bindings": bindings,
			"users":           list,
			"runtime": map[string]any{
				"goroutines":    runtime.NumGoroutine(),
				"heap_alloc_mb": float64(mem.HeapAlloc) / (1 << 20),
				"heap_sys_mb":   float64(mem.HeapSys) / (1 << 20),
				"sys_mb":        float64(mem.Sys) / (1 << 20),
				"num_gc":        mem.NumGC,
			},
		})
	})

	// --- Cert ---
	mux.HandleFunc("POST /api/certs/reload", func(w http.ResponseWriter, r *http.Request) {
		if deps.CertMgr == nil {
			http.Error(w, "TLS not configured", http.StatusNotFound)
			return
		}
		if err := deps.CertMgr.Reload(deps.CertConf()); err != nil {
			deps.audit(r, "cert.reload", "cert", "", nil)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		deps.audit(r, "cert.reload", "cert", "", nil)
		w.WriteHeader(http.StatusNoContent)
	})

	return mux
}

func writeError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, service.ErrInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, service.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, service.ErrQuota), errors.Is(err, service.ErrMappingOnline), errors.Is(err, session.ErrMappingInUse):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, sql.ErrNoRows):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, repository.ErrConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, "业务存储操作失败", http.StatusInternalServerError)
	}
	return true
}

// sessionView 是对外暴露的 Session JSON 视图。
type sessionView struct {
	ID         string     `json:"id"`
	Username   string     `json:"username"`
	RemoteAddr string     `json:"remote_addr"`
	StartedAt  time.Time  `json:"started_at"`
	ExpiresAt  time.Time  `json:"expires_at,omitempty"`
	Bindings   []bindView `json:"bindings"`
}
type bindView struct {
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

func sessionList(r *session.Registry) []sessionView {
	snap := r.Snapshot()
	out := make([]sessionView, len(snap))
	for i, s := range snap {
		out[i] = buildSessionView(s)
	}
	return out
}

func buildSessionView(s *session.ConnSession) sessionView {
	binds := s.Bindings()
	bv := make([]bindView, len(binds))
	for i, b := range binds {
		bv[i] = bindView{
			ID: b.ID, MappingID: b.MappingID, Type: b.Type.String(), Protocol: b.Protocol,
			Subdomain: b.Subdomain, Port: b.Port, LogicalPort: b.LogicalPort, Enabled: b.Enabled(),
			BytesIn: b.BytesIn.Load(), BytesOut: b.BytesOut.Load(),
		}
	}
	return sessionView{
		ID: s.ID, Username: s.Username, RemoteAddr: s.RemoteAddr,
		StartedAt: s.StartedAt, ExpiresAt: s.ExpiresAt, Bindings: bv,
	}
}

func respondJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil || !errors.Is(dec.Decode(new(json.RawMessage)), io.EOF) {
		http.Error(w, "请求必须是单个有效 JSON 对象", http.StatusBadRequest)
		return false
	}
	return true
}
