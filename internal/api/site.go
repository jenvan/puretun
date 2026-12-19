package api

import (
	"net/http"

	"github.com/jenvan/puretun/internal/config"
)

// siteInfo 提供未登录首页所需的公开站点配置；不含认证或业务数据。
func (h *handler) siteInfo(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cfg, err := h.Service.SettingsCached()
	if err != nil {
		cfg = config.Defaults()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"homepage_hosts": cfg.HomepageHostsList(),
	})
}
