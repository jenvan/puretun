package web

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDirSourceAndSPAFallback(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "index.html", "<html>app-shell</html>")
	writeFile(t, dir, "assets/app.js", "console.log('app')")
	src, err := New(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		method, path, accept string
		want                 int
		body                 string
	}{
		{"GET", "/", "text/html", 200, "app-shell"},
		{"GET", "/admin", "text/html", 200, "app-shell"},
		{"GET", "/settings", "text/html", 200, "app-shell"},
		{"GET", "/assets/app.js", "*/*", 200, "console.log"},
		{"GET", "/missing.js", "*/*", 404, ""},
		{"GET", "/api/nope", "text/html", 404, ""},
		{"POST", "/", "text/html", 405, ""},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Accept", tc.accept)
		rec := httptest.NewRecorder()
		src.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s %s 期望 %d，实际 %d", tc.method, tc.path, tc.want, rec.Code)
		}
		if tc.body != "" && !strings.Contains(rec.Body.String(), tc.body) {
			t.Fatalf("%s %s 内容不符: %s", tc.method, tc.path, rec.Body.String())
		}
	}
}

func TestExplicitDirMissingIndexFails(t *testing.T) {
	if _, err := New(Options{Dir: t.TempDir()}); err == nil {
		t.Fatal("缺少 index.html 的显式目录应报错")
	}
	if _, err := New(Options{Dir: filepath.Join(t.TempDir(), "ghost")}); err == nil {
		t.Fatal("不存在的显式目录应报错")
	}
}

func TestWorkDirSelection(t *testing.T) {
	wd := t.TempDir()
	if src, err := New(Options{WorkDir: wd}); err != nil || !(src.Kind() == "embed" || src.Kind() == "fallback") {
		t.Fatalf("无 web/ 时应回退到内嵌资源：%v %v", src, err)
	}
	writeFile(t, filepath.Join(wd, "web"), "index.html", "<html>workdir-shell</html>")
	src, err := New(Options{WorkDir: wd})
	if err != nil || !strings.HasPrefix(src.Kind(), "workdir:") {
		t.Fatalf("工作目录 web/ 未被选用: %v %v", src, err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	src.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "workdir-shell") {
		t.Fatalf("工作目录资源未生效")
	}
}

func TestDevProxyAndFallback(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "vite:"+r.URL.Path)
	}))
	defer upstream.Close()
	src, err := New(Options{DevURL: upstream.URL})
	if err != nil || !strings.HasPrefix(src.Kind(), "dev:") {
		t.Fatalf("开发代理未启用: %v %v", src, err)
	}
	rec := httptest.NewRecorder()
	src.ServeHTTP(rec, httptest.NewRequest("GET", "/src/main.ts", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "vite:/src/main.ts") {
		t.Fatalf("开发代理失败: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := New(Options{DevURL: "::bad::"}); err == nil {
		t.Fatal("非法开发代理 URL 应报错")
	}
	// 内嵌资源缺失时使用占位壳；直接校验占位处理器以固定该分支行为。
	fb, err := fs.Sub(assets, "fallback")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Accept", "text/html")
	rec = httptest.NewRecorder()
	spaHandler(fb).ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "开发构建占位") {
		t.Fatalf("占位壳未生效")
	}
	// 内嵌来源在有正式构建时为 embed，否则为 fallback。
	embedded, err := New(Options{})
	if err != nil || !(embedded.Kind() == "embed" || embedded.Kind() == "fallback") {
		t.Fatalf("内嵌来源异常: %v %v", embedded, err)
	}
}

func TestEmbeddedGzipETagAndMIME(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "index.html", "<html>index</html>")
	writeFile(t, dir, "manifest.webmanifest", "{}")
	writeFile(t, dir, "sw.js", "self.addEventListener('fetch',()=>{})")
	writeFile(t, dir, "assets/app.js", "console.log('raw')")
	writeFile(t, dir, "assets/app.js.gz", "gzip-data")
	handler := embeddedHandler(os.DirFS(dir))

	req := httptest.NewRequest("GET", "/assets/app.js", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Header().Get("Content-Encoding") != "gzip" || rec.Body.String() != "gzip-data" {
		t.Fatalf("gzip 协商失败: %d %q %q", rec.Code, rec.Header().Get("Content-Encoding"), rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") || rec.Header().Get("ETag") == "" {
		t.Fatalf("缺少 Vary/ETag: %v", rec.Header())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("JS MIME 异常: %q", ct)
	}
	for _, name := range []string{"/manifest.webmanifest", "/sw.js"} {
		req := httptest.NewRequest("GET", name, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s 读取失败: %d", name, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
			t.Fatalf("%s 缓存头异常: %q", name, cc)
		}
		if name == "/manifest.webmanifest" && !strings.Contains(rec.Header().Get("Content-Type"), "manifest+json") {
			t.Fatalf("manifest MIME 异常: %q", rec.Header().Get("Content-Type"))
		}
		if name == "/sw.js" && rec.Header().Get("Service-Worker-Allowed") != "/" {
			t.Fatalf("sw scope 头异常: %q", rec.Header().Get("Service-Worker-Allowed"))
		}
	}
	etag := rec.Header().Get("ETag")
	req2 := httptest.NewRequest("GET", "/assets/app.js", nil)
	req2.Header.Set("Accept-Encoding", "gzip")
	req2.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("ETag 未命中 304: %d", rec2.Code)
	}
	// 不接受 gzip 时返回原始内容。
	req3 := httptest.NewRequest("GET", "/assets/app.js", nil)
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)
	if rec3.Body.String() != "console.log('raw')" || rec3.Header().Get("Content-Encoding") != "" {
		t.Fatalf("未压缩表示异常: %q", rec3.Body.String())
	}
}
