package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Client 通过 Unix socket 向 admin Server 发送 JSON over HTTP 请求。
type Client struct {
	socketPath string
	http       *http.Client
}

// NewClient 构造 CLI 侧客户端。
func NewClient(socketPath string) *Client {
	return &Client{
		socketPath: socketPath,
		http: &http.Client{
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socketPath)
				},
			},
			Timeout: 10 * time.Second,
		},
	}
}

// Get 发送 GET 请求并把响应 body 解析到 dst（dst=nil 时忽略 body）。
func (c *Client) Get(path string, dst any) error {
	return c.do("GET", path, nil, dst)
}

// Post 发送 POST 请求，body 为 JSON 序列化的 payload，响应解析到 dst。
func (c *Client) Post(path string, payload any, dst any) error {
	return c.do("POST", path, payload, dst)
}

// Delete 发送 DELETE 请求。
func (c *Client) Delete(path string, dst any) error {
	return c.do("DELETE", path, nil, dst)
}

// Patch 发送 PATCH 请求。
func (c *Client) Patch(path string, payload any, dst any) error {
	return c.do("PATCH", path, payload, dst)
}

func (c *Client) do(method, path string, payload any, dst any) error {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, "http://puretun"+path, body)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("admin: 无法连接到 daemon（socket: %s）: %w", c.socketPath, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("admin: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if dst != nil {
		return json.NewDecoder(resp.Body).Decode(dst)
	}
	return nil
}
