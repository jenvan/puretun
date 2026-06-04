package tcpproxy

import (
	"encoding/binary"
	"io"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
)

// Forward 把 extConn（外部来的连接）与 tunConn（SSH forwarded-tcpip 通道）双向拷贝，
// 支持 half-close：一端 EOF 后向另一端发 CloseWrite，然后等另一端 EOF。
// 拷贝完成（两端均 EOF）后关闭两个连接。BytesIn/BytesOut 通过回调累计。
func Forward(extConn, tunConn net.Conn, addIn, addOut func(int64)) {
	done := make(chan struct{}, 2)
	copy := func(dst, src net.Conn, add func(int64)) {
		defer func() { done <- struct{}{} }()
		n, _ := io.Copy(dst, src)
		if add != nil {
			add(n)
		}
		halfClose(dst)
	}
	go copy(tunConn, extConn, addOut) // ext → tun : bytes from external = BytesOut of binding
	go copy(extConn, tunConn, addIn)  // tun → ext : bytes from tunnel = BytesIn
	<-done
	<-done
	_ = extConn.Close()
	_ = tunConn.Close()
}

func halfClose(c net.Conn) {
	type closeWriter interface{ CloseWrite() error }
	if cw, ok := c.(closeWriter); ok {
		_ = cw.CloseWrite()
	}
}

// ForwardedTCPIPPayload 是 RFC 4254 §7.2 "forwarded-tcpip" 通道打开请求的序列化格式。
type ForwardedTCPIPPayload struct {
	ConnectedAddr string
	ConnectedPort uint32
	OriginAddr    string
	OriginPort    uint32
}

// Marshal 手工编码 payload，避免额外依赖。
func (p ForwardedTCPIPPayload) Marshal() []byte {
	buf := marshalString(nil, p.ConnectedAddr)
	buf = append(buf, 0, 0, 0, 0)
	binary.BigEndian.PutUint32(buf[len(buf)-4:], p.ConnectedPort)
	buf = marshalString(buf, p.OriginAddr)
	buf = append(buf, 0, 0, 0, 0)
	binary.BigEndian.PutUint32(buf[len(buf)-4:], p.OriginPort)
	return buf
}

func marshalString(b []byte, s string) []byte {
	l := make([]byte, 4)
	binary.BigEndian.PutUint32(l, uint32(len(s)))
	return append(append(b, l...), s...)
}

// ChannelConn 把 ssh.Channel 适配成 net.Conn，便于复用 Forward 与 httputil.ReverseProxy。
type ChannelConn struct {
	Channel ssh.Channel
	Local   net.Addr
	Remote  net.Addr
}

func (c *ChannelConn) Read(b []byte) (int, error)        { return c.Channel.Read(b) }
func (c *ChannelConn) Write(b []byte) (int, error)       { return c.Channel.Write(b) }
func (c *ChannelConn) Close() error                      { return c.Channel.Close() }
func (c *ChannelConn) CloseWrite() error                 { return c.Channel.CloseWrite() }
func (c *ChannelConn) LocalAddr() net.Addr               { return c.Local }
func (c *ChannelConn) RemoteAddr() net.Addr              { return c.Remote }
func (c *ChannelConn) SetDeadline(time.Time) error       { return nil }
func (c *ChannelConn) SetReadDeadline(time.Time) error   { return nil }
func (c *ChannelConn) SetWriteDeadline(time.Time) error  { return nil }

