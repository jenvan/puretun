package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/config"
)

func TestSiteInfoHomepageHosts(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	c := newClient(t, srv.URL)
	resp, body := c.do(http.MethodGet, "/api/site", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("site: %d %s", resp.StatusCode, body)
	}
	var info struct {
		HomepageHosts []string `json:"homepage_hosts"`
	}
	if err := json.Unmarshal(body, &info); err != nil || len(info.HomepageHosts) != 1 || info.HomepageHosts[0] != "puretun.cn" {
		t.Fatalf("默认首页域名错误: %s", body)
	}
	value := "Example.COM, www.example.com.,example.com"
	if _, err := svc.UpdateSetting(t.Context(), 0, "web.homepage_hosts", &value); err != nil {
		t.Fatalf("更新首页域名: %v", err)
	}
	resp, body = c.do(http.MethodGet, "/api/site", nil, nil)
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &info) != nil ||
		len(info.HomepageHosts) != 2 || info.HomepageHosts[0] != "example.com" || info.HomepageHosts[1] != "www.example.com" {
		t.Fatalf("首页域名未热更新: %d %s", resp.StatusCode, body)
	}
}
