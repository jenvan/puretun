package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/service"
)

func TestPWAManifestScopeExtensionsForCurrentUser(t *testing.T) {
	srv, svc, _, _ := newTestAPI(t, config.RateLimit{Enabled: true, Window: time.Minute, MaxAttempts: 10, BanDuration: time.Minute})
	createUser(t, svc, "alice")
	ctx := t.Context()
	disabled := false
	for _, in := range []service.MappingInput{
		{Username: "alice", Name: "web", Protocol: "http", TargetHost: "localhost", TargetPort: 3000, Subdomain: "alice-web"},
		{Username: "alice", Name: "off", Protocol: "http", TargetHost: "localhost", TargetPort: 3001, Subdomain: "alice-off", Enabled: &disabled},
		{Username: "alice", Name: "ssh", Protocol: "ssh", TargetHost: "localhost", TargetPort: 22},
	} {
		if _, err := svc.CreateMapping(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	token := svc.PWAManifestToken("alice")
	resp, err := http.Get(srv.URL + "/manifest.webmanifest?t=" + url.QueryEscape(token))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/manifest+json; charset=utf-8" {
		t.Fatalf("manifest 响应异常: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var got struct {
		Description     string   `json:"description"`
		DisplayOverride []string `json:"display_override"`
		LaunchHandler   *struct {
			ClientMode string `json:"client_mode"`
		} `json:"launch_handler"`
		Shortcuts []struct {
			URL string `json:"url"`
		} `json:"shortcuts"`
		ScopeExtensions []struct {
			Type   string `json:"type"`
			Origin string `json:"origin"`
		} `json:"scope_extensions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.DisplayOverride) == 0 || got.DisplayOverride[0] != "tabbed" {
		t.Fatalf("未启用 tabbed: %#v", got.DisplayOverride)
	}
	if got.Description == "" || got.LaunchHandler == nil || got.LaunchHandler.ClientMode != "navigate-existing" || len(got.Shortcuts) != 2 {
		t.Fatalf("动态 manifest 基础字段与静态模板不一致: %+v", got)
	}
	origin, _ := url.Parse(srv.URL)
	wantOrigin := "http://alice-web." + config.Defaults().Domain.Root + ":" + origin.Port() + "/"
	if len(got.ScopeExtensions) != 1 || got.ScopeExtensions[0].Origin != wantOrigin {
		t.Fatalf("scope_extensions 异常: %#v", got.ScopeExtensions)
	}

	// 无票据仍应返回合法 manifest，但不泄露任何 HTTP 子域。
	resp2, err := http.Get(srv.URL + "/manifest.webmanifest")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var public struct {
		ScopeExtensions []any `json:"scope_extensions"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&public); err != nil {
		t.Fatal(err)
	}
	if len(public.ScopeExtensions) != 0 {
		t.Fatalf("匿名 manifest 不应包含 scope_extensions: %#v", public.ScopeExtensions)
	}
}
