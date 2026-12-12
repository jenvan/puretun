// Package web 提供根域前端静态资源、开发代理与 SPA 回退。
package web

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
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
		return &Source{handler: spaHandler(sub), kind: "embed"}, nil
	}
	sub, err := fs.Sub(assets, "fallback")
	if err != nil {
		return nil, err
	}
	logger.Warn("Web 使用开发占位壳；正式发行前必须构建前端资源")
	return &Source{handler: spaHandler(sub), kind: "fallback"}, nil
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

// spaHandler 提供静态文件与前端导航回退；缺失静态资源返回 404，不返回 index.html。
func spaHandler(root fs.FS) http.Handler {
	fileServer := http.FileServerFS(root)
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
			fileServer.ServeHTTP(w, r)
			return
		}
		if isNavigation(r, clean) {
			serveIndex(w, r, root)
			return
		}
		http.NotFound(w, r)
	})
}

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

func serveIndex(w http.ResponseWriter, r *http.Request, root fs.FS) {
	raw, err := fs.ReadFile(root, "index.html")
	if err != nil {
		http.Error(w, "前端资源缺失", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(raw)
	}
}
