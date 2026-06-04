package admin

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
)

// Server 在 Unix socket 上暴露 admin HTTP API。
type Server struct {
	socketPath string
	handler    http.Handler
	httpSrv    *http.Server
}

// NewServer 构造 Server；handler 是已注册所有路由的 http.Handler。
func NewServer(socketPath string, handler http.Handler) *Server {
	return &Server{
		socketPath: socketPath,
		handler:    handler,
		httpSrv:    &http.Server{Handler: handler},
	}
}

// Start 创建 Unix socket 监听器并开始服务，阻塞直到 ctx 取消。
func (s *Server) Start(ctx context.Context) error {
	_ = os.Remove(s.socketPath)
	if dir := filepath.Dir(s.socketPath); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	ln, err := net.Listen("unix", s.socketPath)
	if err != nil {
		return fmt.Errorf("admin: 监听 %s 失败: %w（提示：开发模式可用 --admin-socket=/tmp/puretun.sock 或修改 listen.admin_socket）", s.socketPath, err)
	}
	if err := os.Chmod(s.socketPath, 0o600); err != nil {
		_ = ln.Close()
		return fmt.Errorf("admin: chmod socket 失败: %w", err)
	}
	go func() {
		<-ctx.Done()
		_ = s.httpSrv.Shutdown(context.Background())
	}()
	if err := s.httpSrv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
