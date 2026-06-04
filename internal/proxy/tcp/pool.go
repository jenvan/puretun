// Package tcpproxy 管理 TCP 端口池与每个端口上的转发监听器。
//
// 设计约束：
//   - 端口池区间 [min, max]，自动排除 http_ports 集合（R-03）；
//     token 固定端口（FixedPort）允许落在 http_ports 内，由调用方显式传入，不走排除逻辑。
//   - 每个分配的端口拥有一个独立 Listener；外部连接到达时通过回调通知 sshd 建立 forwarded-tcpip 通道。
package tcpproxy

import (
	"context"
	"fmt"
	"math/rand"
	"net"
	"sync"
)

// OnConnect 每当外部连接到达时被调用，conn 由调用方负责关闭。
type OnConnect func(conn net.Conn)

// Pool 管理端口分配；零值不可用，经 New 构造。
type Pool struct {
	min       int
	max       int
	exclude   map[int]struct{}
	mu        sync.Mutex
	allocated map[int]context.CancelFunc // 已分配端口 → 其监听器的 cancel
}

// New 构造端口池。exclude 即 http_ports 集合。
func New(min, max int, exclude []int) *Pool {
	excl := make(map[int]struct{}, len(exclude))
	for _, p := range exclude {
		excl[p] = struct{}{}
	}
	return &Pool{min: min, max: max, exclude: excl, allocated: make(map[int]context.CancelFunc)}
}

// Allocate 在池内选取一个空闲端口并立即在 listenAddr（host 部分）上启动 TCP 监听器。
// 调用方需要先在某处构造好用于 OnConnect 的回调闭包；返回成功后再通过 Activate 启动 Accept 循环。
//
// fixedPort > 0 时直接使用该端口（由 token 固定端口策略调用），不受 exclude 约束。
func (p *Pool) Allocate(ctx context.Context, listenHost string, fixedPort int, cb OnConnect) (int, error) {
	p.mu.Lock()
	port, err := p.pickPort(fixedPort)
	if err != nil {
		p.mu.Unlock()
		return 0, err
	}
	addr := fmt.Sprintf("%s:%d", listenHost, port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		p.mu.Unlock()
		return 0, fmt.Errorf("tcpproxy: 监听 %s 失败: %w", addr, err)
	}
	lctx, cancel := context.WithCancel(ctx)
	p.allocated[port] = cancel
	p.mu.Unlock()

	// Listener 已就绪但尚未 Accept；调用方必须在确认资源全部初始化后再 go accept。
	go accept(lctx, ln, cb)
	return port, nil
}

// Release 停止指定端口的监听器并释放端口；幂等。
func (p *Pool) Release(port int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if cancel, ok := p.allocated[port]; ok {
		cancel()
		delete(p.allocated, port)
	}
}

// InUse 查询端口是否已被分配（供 Registry.PortInUse 之外的额外检查）。
func (p *Pool) InUse(port int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.allocated[port]
	return ok
}

// pickPort 在持有 mu 的情况下选端口（fixedPort>0 则直接验证，否则随机扫）。
func (p *Pool) pickPort(fixed int) (int, error) {
	if fixed > 0 {
		if _, used := p.allocated[fixed]; used {
			return 0, fmt.Errorf("tcpproxy: 端口 %d 已被占用", fixed)
		}
		return fixed, nil
	}
	span := p.max - p.min + 1
	start := rand.Intn(span)
	for i := 0; i < span; i++ {
		port := p.min + (start+i)%span
		if _, excl := p.exclude[port]; excl {
			continue
		}
		if _, used := p.allocated[port]; used {
			continue
		}
		return port, nil
	}
	return 0, fmt.Errorf("tcpproxy: 端口池已耗尽 [%d, %d]", p.min, p.max)
}

// accept 是每个端口监听器的运行循环；ctx 取消时关闭 ln。
func accept(ctx context.Context, ln net.Listener, cb OnConnect) {
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go cb(conn)
	}
}
