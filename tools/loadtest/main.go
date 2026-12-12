// Command loadtest 建立大量 SSH 反向 HTTP 隧道并采样服务端资源，用于 M15 验收。
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

type runtimeStats struct {
	Goroutines  int     `json:"goroutines"`
	HeapAllocMB float64 `json:"heap_alloc_mb"`
	SysMB       float64 `json:"sys_mb"`
}

type serverStats struct {
	ActiveSessions int          `json:"active_sessions"`
	ActiveBindings int          `json:"active_bindings"`
	Runtime        runtimeStats `json:"runtime"`
}

type sample struct {
	At         time.Time   `json:"at"`
	Stats      serverStats `json:"stats"`
	RSSBytes   int64       `json:"rss_bytes,omitempty"`
	CPUPercent float64     `json:"cpu_percent,omitempty"`
}

type report struct {
	StartedAt       time.Time   `json:"started_at"`
	Count           int         `json:"count"`
	RampPerSecond   int         `json:"ramp_per_second"`
	HoldSeconds     float64     `json:"hold_seconds"`
	Connected       int         `json:"connected"`
	Failed          int         `json:"failed"`
	ConnectP50Ms    float64     `json:"connect_p50_ms"`
	ConnectP95Ms    float64     `json:"connect_p95_ms"`
	ConnectMaxMs    float64     `json:"connect_max_ms"`
	Baseline        serverStats `json:"baseline"`
	Peak            []sample    `json:"peak"`
	AfterCleanup    serverStats `json:"after_cleanup"`
	CleanupOK       bool        `json:"cleanup_ok"`
	ServerPID       int         `json:"server_pid"`
	Errors          []string    `json:"errors,omitempty"`
	DurationSeconds float64     `json:"duration_seconds"`
}

func main() {
	var (
		addr      = flag.String("addr", "127.0.0.1:42222", "SSH 服务地址")
		user      = flag.String("user", "loadtest", "SSH 用户名")
		password  = flag.String("password", "", "SSH 密码；与 -key 二选一")
		keyPath   = flag.String("key", "", "SSH 私钥路径；与 -password 二选一")
		count     = flag.Int("count", 1000, "并发隧道数")
		ramp      = flag.Int("ramp", 100, "每秒新建连接数，0 表示不限")
		hold      = flag.Duration("hold", 15*time.Second, "全部建立后保持时长")
		socket    = flag.String("stats-socket", "/tmp/puretun.sock", "服务端 admin Unix socket")
		serverPID = flag.Int("server-pid", 0, "服务端进程 PID，用于采样 RSS")
		outPath   = flag.String("out", "", "报告 JSON 输出路径")
		timeout   = flag.Duration("timeout", 30*time.Second, "单连接超时")
	)
	flag.Parse()
	if *password == "" && *keyPath == "" {
		fatal("必须提供 -password 或 -key")
	}
	auth, err := authMethods(*password, *keyPath)
	if err != nil {
		fatal("解析认证: %v", err)
	}
	cfg := &ssh.ClientConfig{
		User:            *user,
		Auth:            auth,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         *timeout,
	}
	statsClient := unixClient(*socket)
	start := time.Now()
	rep := report{StartedAt: start, Count: *count, RampPerSecond: *ramp, HoldSeconds: hold.Seconds(), ServerPID: *serverPID}
	rep.Baseline = readStats(statsClient)

	var (
		mu        sync.Mutex
		latencies []float64
		clients   []*ssh.Client
		wg        sync.WaitGroup
		stopOnce  sync.Once
	)
	stop := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		stopOnce.Do(func() { close(stop) })
	}()

	// 采样循环：每 2 秒记录一次服务端资源，保留峰值。
	peakCh := make(chan sample, *count/10+10)
	sampleDone := make(chan struct{})
	go func() {
		defer close(sampleDone)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				st := readStats(statsClient)
				rssBytes, cpu := processUsage(*serverPID)
				s := sample{At: time.Now(), Stats: st, RSSBytes: rssBytes, CPUPercent: cpu}
				select {
				case peakCh <- s:
				default:
				}
			}
		}
	}()

	interval := time.Duration(0)
	if *ramp > 0 {
		interval = time.Second / time.Duration(*ramp)
	}
	for i := 0; i < *count; i++ {
		select {
		case <-stop:
			break
		default:
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			t0 := time.Now()
			client, err := ssh.Dial("tcp", *addr, cfg)
			if err != nil {
				mu.Lock()
				rep.Failed++
				if len(rep.Errors) < 10 {
					rep.Errors = append(rep.Errors, err.Error())
				}
				mu.Unlock()
				return
			}
			// 临时 HTTP 隧道：localhost:80 -> 客户端本地未实际监听（仅建立绑定）。
			ln, err := client.Listen("tcp", "http:0")
			if err != nil {
				_ = client.Close()
				mu.Lock()
				rep.Failed++
				if len(rep.Errors) < 10 {
					rep.Errors = append(rep.Errors, err.Error())
				}
				mu.Unlock()
				return
			}
			lat := float64(time.Since(t0).Microseconds()) / 1000
			mu.Lock()
			rep.Connected++
			latencies = append(latencies, lat)
			clients = append(clients, client)
			mu.Unlock()
			_ = ln
		}()
		if interval > 0 {
			time.Sleep(interval)
		}
	}
	wg.Wait()
	select {
	case <-time.After(*hold):
	case <-stop:
	}
	// 关闭全部连接，触发服务端清理。
	mu.Lock()
	for _, c := range clients {
		_ = c.Close()
	}
	mu.Unlock()
	time.Sleep(3 * time.Second)
	stopOnce.Do(func() { close(stop) })
	<-sampleDone
	close(peakCh)
	for s := range peakCh {
		rep.Peak = append(rep.Peak, s)
	}
	rep.AfterCleanup = readStats(statsClient)
	rep.CleanupOK = rep.AfterCleanup.ActiveSessions <= rep.Baseline.ActiveSessions
	rep.DurationSeconds = time.Since(start).Seconds()
	sort.Float64s(latencies)
	if len(latencies) > 0 {
		rep.ConnectP50Ms = pct(latencies, 50)
		rep.ConnectP95Ms = pct(latencies, 95)
		rep.ConnectMaxMs = latencies[len(latencies)-1]
	}
	raw, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(raw))
	if *outPath != "" {
		if err := os.WriteFile(*outPath, raw, 0o644); err != nil {
			fatal("写入报告: %v", err)
		}
	}
	if rep.Failed > 0 || !rep.CleanupOK {
		os.Exit(1)
	}
}

func authMethods(password, keyPath string) ([]ssh.AuthMethod, error) {
	var out []ssh.AuthMethod
	if keyPath != "" {
		raw, err := os.ReadFile(keyPath)
		if err != nil {
			return nil, err
		}
		signer, err := ssh.ParsePrivateKey(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, ssh.PublicKeys(signer))
	}
	if password != "" {
		out = append(out, ssh.Password(password))
	}
	return out, nil
}

func unixClient(socket string) *http.Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	return &http.Client{Transport: tr, Timeout: 5 * time.Second}
}

func readStats(c *http.Client) serverStats {
	resp, err := c.Get("http://puretun/api/stats")
	if err != nil {
		return serverStats{}
	}
	defer resp.Body.Close()
	var st serverStats
	_ = json.NewDecoder(resp.Body).Decode(&st)
	return st
}

// processUsage 通过 ps 采样 RSS（字节）与 CPU 百分比，兼容 macOS/Linux。
func processUsage(pid int) (int64, float64) {
	if pid <= 0 {
		return 0, 0
	}
	out, err := exec.Command("ps", "-o", "rss=,%cpu=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0, 0
	}
	fields := strings.Fields(string(out))
	if len(fields) < 2 {
		return 0, 0
	}
	kb, _ := strconv.ParseInt(fields[0], 10, 64)
	cpu, _ := strconv.ParseFloat(fields[1], 64)
	return kb * 1024, cpu
}

func pct(sorted []float64, p int) float64 {
	idx := (len(sorted) - 1) * p / 100
	return sorted[idx]
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "loadtest: "+format+"\n", args...)
	os.Exit(2)
}
