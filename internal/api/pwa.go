package api

import (
	"encoding/json"
	"net"
	"net/http"
	"sort"

	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/model"
)

type pwaIcon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose,omitempty"`
}

type pwaScopeExtension struct {
	Type   string `json:"type"`
	Origin string `json:"origin"`
}

type pwaTabStrip struct {
	HomeTab struct {
		ScopePatterns []map[string]string `json:"scope_patterns"`
	} `json:"home_tab"`
	NewTabButton struct {
		URL string `json:"url"`
	} `json:"new_tab_button"`
}

type pwaManifest struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	ShortName       string              `json:"short_name"`
	StartURL        string              `json:"start_url"`
	Scope           string              `json:"scope"`
	Display         string              `json:"display"`
	DisplayOverride []string            `json:"display_override,omitempty"`
	TabStrip        *pwaTabStrip        `json:"tab_strip,omitempty"`
	ThemeColor      string              `json:"theme_color"`
	BackgroundColor string              `json:"background_color"`
	Icons           []pwaIcon           `json:"icons"`
	ScopeExtensions []pwaScopeExtension `json:"scope_extensions,omitempty"`
}

// pwaManifestHandler 返回根域 manifest。Chromium 取 manifest 不带 cookie，
// 因此只有带有效票据时才返回当前用户 HTTP 子域的 scope_extensions；
// 无票据/过期票据仍返回合法 manifest，只是没有扩展。
func (h *handler) pwaManifestHandler(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.Service.SettingsCached()
	if err != nil {
		cfg = configDefaultsForManifest()
	}
	scheme := "https"
	if !secureRequest(r) {
		scheme = "http"
	}
	port := ""
	if _, p, err := net.SplitHostPort(r.Host); err == nil && p != "80" && p != "443" {
		port = ":" + p
	}
	manifest := pwaManifest{
		ID:              "/",
		Name:            "PureTun 内网穿透",
		ShortName:       "PureTun",
		StartURL:        "/",
		Scope:           "/",
		Display:         "standalone",
		DisplayOverride: []string{"tabbed"},
		ThemeColor:      "#111318",
		BackgroundColor: "#111318",
		Icons: []pwaIcon{
			{Src: "/icons/bolt-192.png", Sizes: "192x192", Type: "image/png", Purpose: "any"},
			{Src: "/icons/bolt-512.png", Sizes: "512x512", Type: "image/png", Purpose: "any"},
			{Src: "/icons/bolt-maskable-512.png", Sizes: "512x512", Type: "image/png", Purpose: "maskable"},
		},
	}
	tab := &pwaTabStrip{}
	tab.HomeTab.ScopePatterns = []map[string]string{{"pathname": "/"}, {"pathname": "/index.html"}}
	tab.NewTabButton.URL = "/mappings"
	manifest.TabStrip = tab

	if username, ok := h.Service.PWAManifestUsername(r.URL.Query().Get("t")); ok {
		if user := h.Service.ActiveUser(r.Context(), username); user != nil {
			mappings, err := h.Service.Mappings(r.Context(), username)
			if err == nil {
				origins := make([]string, 0, len(mappings))
				for _, view := range mappings {
					if view.Protocol != model.ProtocolHTTP || !view.Enabled || view.Subdomain == "" {
						continue
					}
					origins = append(origins, scheme+"://"+view.Subdomain+"."+cfg.Domain.Root+port+"/")
				}
				sort.Strings(origins)
				if len(origins) > 10 {
					origins = origins[:10]
				}
				for _, origin := range origins {
					manifest.ScopeExtensions = append(manifest.ScopeExtensions, pwaScopeExtension{Type: "origin", Origin: origin})
				}
			}
		}
	}

	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if err := json.NewEncoder(w).Encode(manifest); err != nil {
		h.Logger.Warn("manifest 输出失败", "error", err)
	}
}

// configDefaultsForManifest 避免在设置读取失败时直接 panic；正常启动时不会走到。
func configDefaultsForManifest() (cfg config.Config) {
	return config.Defaults()
}
