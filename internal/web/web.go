// Package web 提供根域前端静态资源、开发代理与 SPA 回退。
package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed all:dist all:fallback
var assets embed.FS

// Options 选择前端资源来源。优先级：DevURL > Dir > 工作目录 web/ > 内嵌。
type Options struct {
	DevURL  string
	Dir     string
	WorkDir string
	Logger  *slog.Logger
}

// Source 是已选定的前端资源处理器。
type Source struct {
	handler http.Handler
	kind    string
}

// Kind 返回选定的资源来源，供启动日志与发布检查使用。
func (s *Source) Kind() string { return s.kind }

// New 按优先级选定唯一前端资源来源；显式指定不可用时直接报错。
func New(opts Options) (*Source, error) {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if opts.DevURL != "" {
		u, err := url.Parse(opts.DevURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("web: --web-dev 需要合法的 http(s) URL: %q", opts.DevURL)
		}
		proxy := httputil.NewSingleHostReverseProxy(u)
		proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, err error) {
			logger.Warn("开发代理不可达", "target", u.String(), "err", err)
			http.Error(w, "开发代理不可达: "+err.Error(), http.StatusBadGateway)
		}
		logger.Info("Web 使用开发代理", "url", u.String())
		return &Source{handler: proxy, kind: "dev:" + u.String()}, nil
	}
	if opts.Dir != "" {
		h, err := dirHandler(opts.Dir)
		if err != nil {
			return nil, fmt.Errorf("web: --web-dir 不可用: %w", err)
		}
		logger.Info("Web 使用目录", "dir", opts.Dir)
		return &Source{handler: h, kind: "dir:" + opts.Dir}, nil
	}
	if opts.WorkDir != "" {
		dir := filepath.Join(opts.WorkDir, "web")
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			h, err := dirHandler(dir)
			if err != nil {
				return nil, fmt.Errorf("web: 工作目录 web/ 不可用: %w", err)
			}
			logger.Info("Web 使用工作目录", "dir", dir)
			return &Source{handler: h, kind: "workdir:" + dir}, nil
		}
	}
	if _, err := fs.Stat(assets, "dist/index.html"); err == nil {
		sub, err := fs.Sub(assets, "dist")
		if err != nil {
			return nil, err
		}
		logger.Info("Web 使用内嵌资源")
		return &Source{handler: embeddedHandler(sub), kind: "embed"}, nil
	}
	sub, err := fs.Sub(assets, "fallback")
	if err != nil {
		return nil, err
	}
	logger.Warn("Web 使用开发占位壳；正式发行前必须构建前端资源")
	return &Source{handler: embeddedHandler(sub), kind: "fallback"}, nil
}

func (s *Source) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

func dirHandler(dir string) (http.Handler, error) {
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, errors.New("不是目录")
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		return nil, errors.New("缺少 index.html")
	}
	return spaHandler(os.DirFS(dir)), nil
}

// spaHandler 为目录来源提供静态文件与前端导航回退。
func spaHandler(root fs.FS) http.Handler { return staticHandler(root, false) }

// embeddedHandler 为内嵌来源提供 gzip 协商、ETag 与导航回退。
func embeddedHandler(root fs.FS) http.Handler { return staticHandler(root, true) }

// isNavigation 只接管合法前端导航：GET/HEAD、接受 HTML、无扩展名且位于前台路径。
func isNavigation(r *http.Request, clean string) bool {
	if ext := path.Ext(clean); ext != "" {
		return false
	}
	if !strings.HasPrefix(r.Header.Get("Accept"), "text/html") {
		return false
	}
	if strings.HasPrefix(clean, "/api/") || strings.HasPrefix(clean, "/ws/") || strings.HasPrefix(clean, "/webhooks/") {
		return false
	}
	return true
}

func staticHandler(root fs.FS, compressed bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		clean := path.Clean("/" + r.URL.Path)
		name := strings.TrimPrefix(clean, "/")
		if name == "" {
			name = "index.html"
		}
		if fi, err := fs.Stat(root, name); err == nil && !fi.IsDir() {
			serveStatic(w, r, root, name, compressed)
			return
		}
		if isNavigation(r, clean) {
			serveStatic(w, r, root, "index.html", compressed)
			return
		}
		http.NotFound(w, r)
	})
}

var etagCache sync.Map // name -> string

// serveStatic 输出静态文件；内嵌来源优先发送预压缩 .gz 并区分表示的 ETag。
func serveStatic(w http.ResponseWriter, r *http.Request, root fs.FS, name string, compressed bool) {
	raw, err := fs.ReadFile(root, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	body, etag := raw, etagOf(name+":raw", raw)
	encoding := ""
	if compressed && r.URL.Query().Get("gz") != "0" && acceptsGzip(r) {
		if gz, gzErr := fs.ReadFile(root, name+".gz"); gzErr == nil {
			body, etag = gz, etagOf(name+":gzip", gz)
			encoding = "gzip"
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Vary", "Accept-Encoding")
		}
	}
	if inm := r.Header.Get("If-None-Match"); inm != "" && strings.Contains(inm, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", etag)
	if ct := mimeFor(name); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if name == "index.html" || name == "assets-manifest.json" || name == "sw.js" || name == "manifest.webmanifest" {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	if name == "sw.js" {
		w.Header().Set("Service-Worker-Allowed", "/")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	_ = encoding
}

func etagOf(key string, data []byte) string {
	if v, ok := etagCache.Load(key); ok {
		return v.(string)
	}
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	etagCache.Store(key, etag)
	return etag
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		if strings.TrimSpace(strings.SplitN(part, ";", 2)[0]) == "gzip" {
			return true
		}
	}
	return false
}

func mimeFor(name string) string {
	ext := path.Ext(name)
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	switch ext {
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json":
		return "application/json"
	case ".webmanifest":
		return "application/manifest+json; charset=utf-8"
	}
	return ""
}
