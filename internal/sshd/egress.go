package sshd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"time"
)

// resolveAddrs 解析主机名；测试可注入。
type resolveAddrs func(ctx context.Context, host string) ([]netip.Addr, error)

// dialAddr 以固定 IP 拨号；测试可注入。
type dialAddr func(ctx context.Context, network, address string) (net.Conn, error)

var errEgressDenied = errors.New("egress: 目标地址被拒绝")

func addrDenied(a netip.Addr, prefixes []netip.Prefix) bool {
	if a.Zone() != "" {
		return true // 带 scope/zone 的 IPv6 地址不能用于绕过 CIDR 校验
	}
	a = a.Unmap()
	for _, p := range prefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// resolveAllowed 解析目标并过滤被拒绝的候选 IP；域名需要至少一个可用解析结果。
func resolveAllowed(ctx context.Context, host string, deny []netip.Prefix, resolve resolveAddrs) ([]netip.Addr, bool, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if addrDenied(ip, deny) {
			return nil, true, errEgressDenied
		}
		return []netip.Addr{ip}, true, nil
	}
	addrs, err := resolve(ctx, host)
	if err != nil {
		return nil, false, fmt.Errorf("egress: 解析 %s 失败: %w", host, err)
	}
	seen := map[netip.Addr]struct{}{}
	allowed := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		a = a.Unmap()
		if !a.IsValid() {
			continue
		}
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a] = struct{}{}
		if addrDenied(a, deny) {
			continue
		}
		allowed = append(allowed, a)
	}
	if len(allowed) == 0 {
		return nil, false, errEgressDenied
	}
	return allowed, false, nil
}

// dialEgress 解析全部候选 IP 后固定到已检查地址拨号；失败重试时重新解析并复查 deny 列表。
func dialEgress(ctx context.Context, host string, port int, timeout time.Duration, deny []netip.Prefix, attempts int) (net.Conn, error) {
	resolve := func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
	dialer := &net.Dialer{Timeout: timeout}
	return dialEgressWith(ctx, host, port, deny, attempts, resolve, dialer.DialContext)
}

func dialEgressWith(ctx context.Context, host string, port int, deny []netip.Prefix, attempts int, resolve resolveAddrs, dial dialAddr) (net.Conn, error) {
	if attempts < 1 {
		attempts = 1
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("egress: 端口 %d 非法", port)
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		addrs, literal, err := resolveAllowed(ctx, host, deny, resolve)
		if err != nil {
			return nil, err
		}
		for _, addr := range addrs {
			conn, err := dial(ctx, "tcp", net.JoinHostPort(addr.String(), strconv.Itoa(port)))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if literal {
			break // 字面 IP 无需重新解析
		}
	}
	if lastErr == nil {
		lastErr = errEgressDenied
	}
	return nil, lastErr
}
