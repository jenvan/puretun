package admin

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"time"

	"github.com/jenvan/puretun/internal/model"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	"github.com/jenvan/puretun/internal/repository"
	"github.com/jenvan/puretun/internal/service"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/util"
)

// Deps 汇总 handler 需要的运行时依赖。
type Deps struct {
	Registry *session.Registry
	Service  *service.Service
	CertMgr  *httpproxy.CertManager // 可为 nil（无 HTTPS）
	CertConf func() []httpproxy.CertConfig
}

// NewHandler 注册所有 admin 路由到 mux 并返回。
func NewHandler(deps Deps) http.Handler {
	mux := http.NewServeMux()

	// --- Sessions ---
	mux.HandleFunc("GET /api/sessions", func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(w, http.StatusOK, sessionList(deps.Registry))
	})
	mux.HandleFunc("GET /api/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		for _, c := range deps.Registry.Snapshot() {
			if c.ID == id {
				respondJSON(w, http.StatusOK, buildSessionView(c))
				return
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	})
	mux.HandleFunc("DELETE /api/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !deps.Registry.Kick(r.PathValue("id")) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/sessions/{id}/extend", func(w http.ResponseWriter, r *http.Request) {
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
	mux.HandleFunc("POST /api/sessions/{id}/reduce", func(w http.ResponseWriter, r *http.Request) {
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

	// 用户与设置均通过 service 操作数据库。
	mux.HandleFunc("GET /api/accounts", func(w http.ResponseWriter, r *http.Request) {
		users, err := deps.Service.Users(r.Context())
		if writeError(w, err) {
			return
		}
		respondJSON(w, http.StatusOK, users)
	})
	mux.HandleFunc("POST /api/accounts", func(w http.ResponseWriter, r *http.Request) {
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
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /api/accounts/{account}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("account")
		if writeError(w, deps.Service.DeleteUser(r.Context(), name)) {
			return
		}
		for _, session := range deps.Registry.Snapshot() {
			if session.Token == name {
				deps.Registry.Kick(session.ID)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PATCH /api/accounts/{account}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("account")
		var patch struct {
			Duration       *string `json:"duration"`
			Enabled        *bool   `json:"enabled"`
			FixedSubdomain *string `json:"fixed_subdomain"`
			AllowedPorts   []int   `json:"allowed_ports"`
			Expiry         *string `json:"expiry"`
			Password       *string `json:"password"`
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
			if patch.FixedSubdomain != nil {
				u.FixedSubdomain = *patch.FixedSubdomain
			}
			if patch.AllowedPorts != nil {
				u.AllowedPorts = patch.AllowedPorts
			}
			return nil
		}
		if writeError(w, deps.Service.EditUser(r.Context(), name, update, patch.Password)) {
			return
		}
		if deps.Service.ActiveUser(r.Context(), name) == nil {
			for _, s := range deps.Registry.Snapshot() {
				if s.Token == name {
					deps.Registry.Kick(s.ID)
				}
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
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
		w.WriteHeader(http.StatusNoContent)
	})

	// --- Stats ---
	mux.HandleFunc("GET /api/stats", func(w http.ResponseWriter, _ *http.Request) {
		sessions := deps.Registry.Snapshot()
		type tokenStat struct {
			Token    string `json:"token"`
			BytesIn  int64  `json:"bytes_in"`
			BytesOut int64  `json:"bytes_out"`
		}
		stats := map[string]*tokenStat{}
		for _, s := range sessions {
			ts := stats[s.Token]
			if ts == nil {
				ts = &tokenStat{Token: s.Token}
				stats[s.Token] = ts
			}
			for _, b := range s.Bindings() {
				ts.BytesIn += b.BytesIn.Load()
				ts.BytesOut += b.BytesOut.Load()
			}
		}
		list := make([]*tokenStat, 0, len(stats))
		for _, v := range stats {
			list = append(list, v)
		}
		respondJSON(w, http.StatusOK, map[string]any{
			"active_sessions": len(sessions),
			"tokens":          list,
		})
	})

	// --- Cert ---
	mux.HandleFunc("POST /api/certs/reload", func(w http.ResponseWriter, _ *http.Request) {
		if deps.CertMgr == nil {
			http.Error(w, "TLS not configured", http.StatusNotFound)
			return
		}
		if err := deps.CertMgr.Reload(deps.CertConf()); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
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
	Token      string     `json:"token"`
	RemoteAddr string     `json:"remote_addr"`
	StartedAt  time.Time  `json:"started_at"`
	ExpiresAt  time.Time  `json:"expires_at,omitempty"`
	Bindings   []bindView `json:"bindings"`
}
type bindView struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Subdomain string `json:"subdomain,omitempty"`
	Port      int    `json:"port,omitempty"`
	BytesIn   int64  `json:"bytes_in"`
	BytesOut  int64  `json:"bytes_out"`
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
			ID:        b.ID,
			Type:      b.Type.String(),
			Subdomain: b.Subdomain,
			Port:      b.Port,
			BytesIn:   b.BytesIn.Load(),
			BytesOut:  b.BytesOut.Load(),
		}
	}
	return sessionView{
		ID: s.ID, Token: s.Token, RemoteAddr: s.RemoteAddr,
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
