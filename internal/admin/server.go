package admin

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"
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
	ln, err := s.Listen()
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln)
}

// Listen 先预留管理套接字，拒绝覆盖常规文件或正运行的服务。
func (s *Server) Listen() (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(s.socketPath), 0700); err != nil {
		return nil, err
	}
	if f, err := os.Lstat(s.socketPath); err == nil {
		if f.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("admin: 套接字路径已被其他文件占用")
		}
		c, err := net.DialTimeout("unix", s.socketPath, 250*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return nil, errors.New("admin: 管理套接字已经在使用")
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, err
		}
		if err = os.Remove(s.socketPath); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	// net.Listen 创建 socket 时受进程 umask 影响；临时收紧，避免 chmod 前
	// 出现其他本地用户可连接的权限窗口。
	oldMask := syscall.Umask(0o177)
	ln, err := net.Listen("unix", s.socketPath)
	syscall.Umask(oldMask)
	if err != nil {
		return nil, fmt.Errorf("admin: 监听 %s 失败: %w", s.socketPath, err)
	}
	if err := os.Chmod(s.socketPath, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("admin: chmod socket 失败: %w", err)
	}
	return ln, nil
}

func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	stop := context.AfterFunc(ctx, func() { _ = s.httpSrv.Close() })
	defer stop()
	if err := s.httpSrv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
