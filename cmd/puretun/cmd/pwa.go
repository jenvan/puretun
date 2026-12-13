package cmd

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jenvan/puretun/internal/service"
)

// withManifestToken 在根域 HTML 中直接写入带票据的 manifest link。
// Chromium 在页面加载时即读取 link；只靠登录后的 JS 修改 link 可能错过安装/更新时机。
func withManifestToken(next http.Handler, svc *service.Service) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html") {
			next.ServeHTTP(w, r)
			return
		}
		rec := &htmlRecorder{header: make(http.Header)}
		next.ServeHTTP(rec, r)
		if rec.status != 0 && (rec.status < 200 || rec.status >= 300) {
			copyResponse(w, rec)
			return
		}
		if !strings.Contains(strings.ToLower(rec.header.Get("Content-Type")), "text/html") {
			copyResponse(w, rec)
			return
		}
		token := manifestTokenFromRequest(r, svc)
		body := rec.body.Bytes()
		if token != "" {
			body, err := injectManifestToken(body, rec.header.Get("Content-Encoding"), token)
			if err != nil {
				copyResponse(w, rec)
				return
			}
			rec.header.Del("ETag")
			rec.header.Set("Content-Length", strconv.Itoa(len(body)))
			rec.body.Reset()
			_, _ = rec.body.Write(body)
		}
		copyResponse(w, rec)
	})
}

func manifestTokenFromRequest(r *http.Request, svc *service.Service) string {
	name := "puretun_session"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		name = "__Host-puretun_session"
	}
	cookie, err := r.Cookie(name)
	if err != nil || cookie.Value == "" {
		return ""
	}
	_, user, err := svc.WebSession(r.Context(), cookie.Value)
	if err != nil {
		return ""
	}
	return svc.PWAManifestToken(user.Username)
}

// injectManifestToken 在压缩/未压缩的 HTML 中替换 manifest link，保持原编码。
func injectManifestToken(body []byte, encoding, token string) ([]byte, error) {
	plain := body
	if strings.EqualFold(encoding, "gzip") {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		plain, err = io.ReadAll(zr)
		_ = zr.Close()
		if err != nil {
			return nil, err
		}
	}
	out := bytes.Replace(plain, []byte(`href="/manifest.webmanifest"`), []byte(`href="/manifest.webmanifest?t=`+url.QueryEscape(token)+`"`), 1)
	if !strings.EqualFold(encoding, "gzip") {
		return out, nil
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(out); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// htmlRecorder 只用于在返回 HTML 前改写 manifest link。
type htmlRecorder struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (r *htmlRecorder) Header() http.Header { return r.header }
func (r *htmlRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}
func (r *htmlRecorder) Write(p []byte) (int, error) { return r.body.Write(p) }

func copyResponse(w http.ResponseWriter, r *htmlRecorder) {
	for k, values := range r.header {
		for _, value := range values {
			w.Header().Add(k, value)
		}
	}
	status := r.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if r.header.Get("Content-Length") != "" || r.body.Len() > 0 {
		_, _ = w.Write(r.body.Bytes())
	}
}
