// Package httpproxy 实现 HTTP/HTTPS L7 反向代理：
//
//   - Router 维护 subdomain → DialFunc 路由表；
//   - ReverseProxy 使用 httputil.ReverseProxy，自定义 Transport.DialContext 走 SSH forwarded-tcpip；
//   - Host 归一化：去掉端口、转小写，仅取二级域名标签。
//   - WebSocket / SSE / HTTP/2 over TLS 由 ReverseProxy 自动透传。
//   - TLS 在服务端终止（443）；客户端只需提供本地明文 HTTP 服务。
package httpproxy
