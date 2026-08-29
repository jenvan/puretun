package admin

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/jenvan/puretun/internal/config"
	httpproxy "github.com/jenvan/puretun/internal/proxy/http"
	"github.com/jenvan/puretun/internal/session"
	"github.com/jenvan/puretun/internal/util"
)

// Deps 汇总 handler 需要的运行时依赖。
type Deps struct {
	Registry   *session.Registry
	ConfigPath string // YAML 配置文件路径（token CRUD 原子写）
	GetConfig  func() *config.Config
	SaveConfig func(*config.Config) error
	CertMgr    *httpproxy.CertManager // 可为 nil（无 HTTPS）
	CertConf   func() []httpproxy.CertConfig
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

	// --- Tokens ---
	mux.HandleFunc("GET /api/accounts", func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(w, http.StatusOK, deps.GetConfig().Accounts)
	})
	mux.HandleFunc("POST /api/accounts", func(w http.ResponseWriter, r *http.Request) {
		var t config.AccountEntry
		if !decodeJSON(w, r, &t) {
			return
		}
		if t.ValueHash == "" {
			http.Error(w, "value_hash required", http.StatusBadRequest)
			return
		}
		if t.CreatedAt.IsZero() {
			t.CreatedAt = time.Now()
		}
		withConfig(w, deps, func(cfg *config.Config) {
			if t.Expiry == 0 {
				t.Expiry = cfg.AccountDefaults.DefaultExpiry
			}
			for i := range cfg.Accounts {
				if cfg.Accounts[i].Account == t.Account {
					cfg.Accounts[i] = t // 同名覆盖（重置密码）
					return
				}
			}
			cfg.Accounts = append(cfg.Accounts, t)
		})
	})
	mux.HandleFunc("DELETE /api/accounts/{account}", func(w http.ResponseWriter, r *http.Request) {
		account := r.PathValue("account")
		withConfig(w, deps, func(cfg *config.Config) {
			accounts := cfg.Accounts[:0]
			for _, t := range cfg.Accounts {
				if t.Account != account {
					accounts = append(accounts, t)
				}
			}
			cfg.Accounts = accounts
		})
		for _, s := range deps.Registry.Snapshot() {
			if s.Token == account {
				deps.Registry.Kick(s.ID)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PATCH /api/accounts/{account}", func(w http.ResponseWriter, r *http.Request) {
		account := r.PathValue("account")
		var patch struct {
			Duration       *string `json:"duration"`
			Enabled        *bool   `json:"enabled"`
			FixedSubdomain *string `json:"fixed_subdomain"`
			AllowedPorts   []int   `json:"allowed_ports"`
			Expiry         *string `json:"expiry"`
			ValueHash      *string `json:"value_hash"`
		}
		if !decodeJSON(w, r, &patch) {
			return
		}
		withConfig(w, deps, func(cfg *config.Config) {
			for i := range cfg.Accounts {
				if cfg.Accounts[i].Account != account {
					continue
				}
				if patch.Duration != nil {
					d, err := util.ParseDuration(*patch.Duration)
					if err == nil {
						cfg.Accounts[i].Duration = d
					}
				}
				if patch.Enabled != nil {
					cfg.Accounts[i].Enabled = patch.Enabled
				}
				if patch.FixedSubdomain != nil {
					cfg.Accounts[i].FixedSubdomain = *patch.FixedSubdomain
				}
				if patch.AllowedPorts != nil {
					cfg.Accounts[i].AllowedPorts = patch.AllowedPorts
				}
				if patch.Expiry != nil {
					d, err := util.ParseDuration(*patch.Expiry)
					if err != nil && *patch.Expiry != "0" {
						http.Error(w, "invalid expiry duration", http.StatusBadRequest)
						return
					}
					cfg.Accounts[i].Expiry = d
				}
				if patch.ValueHash != nil {
					if *patch.ValueHash == "" {
						http.Error(w, "value_hash required", http.StatusBadRequest)
						return
					}
					cfg.Accounts[i].ValueHash = *patch.ValueHash
				}
				return
			}
			http.Error(w, "not found", http.StatusNotFound)
		})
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

// withConfig 读取当前 config、应用 mutator、保存，失败时返回 500。
func withConfig(w http.ResponseWriter, deps Deps, mutate func(*config.Config)) {
	cfg := deps.GetConfig()
	mutate(cfg)
	if err := deps.SaveConfig(cfg); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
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
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}
