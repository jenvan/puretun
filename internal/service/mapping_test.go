package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"sync"
	"testing"

	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/session"
	"golang.org/x/crypto/ssh"
)

type fakeRuntime struct {
	mu          sync.Mutex
	closedUsers []string
	terminated  []string
	enabled     map[string]bool
	adopted     map[string]model.Mapping
	bindings    map[string]session.BindingView
	snapshots   []session.TrafficBinding
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{enabled: map[string]bool{}, adopted: map[string]model.Mapping{}, bindings: map[string]session.BindingView{}}
}

func (f *fakeRuntime) CloseUserConnections(username string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closedUsers = append(f.closedUsers, username)
	return 1
}
func (f *fakeRuntime) SetMappingEnabled(id string, enabled bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enabled[id] = enabled
	return true
}
func (f *fakeRuntime) TerminateMapping(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.terminated = append(f.terminated, id)
	return true
}
func (f *fakeRuntime) UpdateMappingSubdomain(id, sub string) bool { return true }
func (f *fakeRuntime) AdoptMapping(id string, m model.Mapping) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adopted[id] = m
	return nil
}
func (f *fakeRuntime) BindingView(id string) (session.BindingView, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.bindings[id]
	return v, ok
}
func (f *fakeRuntime) MappingOnline(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.bindings["map:"+id]
	return ok
}
func (f *fakeRuntime) SetMappingAnonymous(id string, anonymous bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enabled["anon:"+id] = anonymous
	return true
}
func (f *fakeRuntime) BindingStats(id string) (bool, int64, int64)    { return false, 0, 0 }
func (f *fakeRuntime) OpenMappingChannel(id string) (net.Conn, error) { return nil, nil }
func (f *fakeRuntime) BindingsSnapshot() []session.TrafficBinding {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]session.TrafficBinding(nil), f.snapshots...)
}
func (f *fakeRuntime) MappingBinding(id string) (session.BindingView, bool) {
	v, ok := f.bindings[id]
	return v, ok
}

func intPtr(v int) *int { return &v }

func createUser(t *testing.T, svc *Service, name string, edit func(*model.User)) {
	t.Helper()
	u := model.User{Username: name}
	if edit != nil {
		edit(&u)
	}
	if err := svc.CreateUser(context.Background(), u, "sample-long-password", true); err != nil {
		t.Fatalf("create user %s: %v", name, err)
	}
}

func TestMappingQuotaAndSubdomainReservation(t *testing.T) {
	_, _, svc := setup(t)
	createUser(t, svc, "quota-user", func(u *model.User) { u.MaxMappings = intPtr(1) })
	ctx := context.Background()

	first, err := svc.CreateMapping(ctx, MappingInput{Username: "quota-user", Name: "web", Protocol: "http", TargetHost: "localhost", TargetPort: 3000})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	if len(first.Subdomain) != 7 {
		t.Fatalf("自动子域应为 7 位，实际 %q", first.Subdomain)
	}
	if _, err = svc.CreateMapping(ctx, MappingInput{Username: "quota-user", Name: "web2", Protocol: "http"}); !errors.Is(err, ErrQuota) {
		t.Fatalf("预期配额拒绝，实际 %v", err)
	}

	createUser(t, svc, "dup-user", func(u *model.User) { u.MaxMappings = intPtr(5) })
	if _, err = svc.CreateMapping(ctx, MappingInput{Username: "dup-user", Name: "a", Protocol: "http", Subdomain: first.Subdomain}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("重复子域应被拒绝，实际 %v", err)
	}
	for _, sub := range []string{"admin", "api", "UPPER", "-bad"} {
		if _, err = svc.CreateMapping(ctx, MappingInput{Username: "dup-user", Name: "x", Protocol: "http", Subdomain: sub}); err == nil {
			t.Fatalf("保留或非法子域 %q 应被拒绝", sub)
		}
	}
}

func TestMappingTCPAuthorizationAndPortChecks(t *testing.T) {
	_, _, svc := setup(t)
	ctx := context.Background()
	createUser(t, svc, "tcp-user", func(u *model.User) {
		u.AllowedPorts = []int{15000}
		u.AllowTCP = boolPtr(true)
	})
	createUser(t, svc, "no-tcp", func(u *model.User) { u.AllowTCP = boolPtr(false) })

	m, err := svc.CreateMapping(ctx, MappingInput{Username: "tcp-user", Name: "db", Protocol: "tcp", TCPMode: "fixed", TCPPort: 15000})
	if err != nil {
		t.Fatalf("固定端口映射失败: %v", err)
	}
	if m.TCPPort == nil || *m.TCPPort != 15000 {
		t.Fatalf("固定端口未预约: %+v", m)
	}
	if _, err = svc.CreateMapping(ctx, MappingInput{Username: "tcp-user", Name: "db2", Protocol: "tcp", TCPMode: "fixed", TCPPort: 15000}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("重复固定端口应被拒绝，实际 %v", err)
	}
	if _, err = svc.CreateMapping(ctx, MappingInput{Username: "tcp-user", Name: "db3", Protocol: "tcp", TCPMode: "fixed", TCPPort: 15001}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("未授权端口应被拒绝，实际 %v", err)
	}
	if _, err = svc.CreateMapping(ctx, MappingInput{Username: "no-tcp", Name: "raw", Protocol: "tcp", TCPMode: "auto"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("未开启原生 TCP 应被拒绝，实际 %v", err)
	}
	// 固定端口与 HTTP 监听冲突。
	if _, err = svc.CreateMapping(ctx, MappingInput{Username: "tcp-user", Name: "http-port", Protocol: "tcp", TCPMode: "fixed", TCPPort: 80}); err == nil {
		t.Fatalf("与服务监听冲突的固定端口应被拒绝")
	}
}

func TestMappingUpdateRestartHints(t *testing.T) {
	_, _, svc := setup(t)
	ctx := context.Background()
	createUser(t, svc, "upd", func(u *model.User) { u.AllowTCP = boolPtr(true) })
	m, err := svc.CreateMapping(ctx, MappingInput{Username: "upd", Name: "svc", Protocol: "ssh", TargetHost: "127.0.0.1", TargetPort: 22})
	if err != nil {
		t.Fatal(err)
	}
	name := "renamed"
	result, err := svc.UpdateMapping(ctx, m.ID, "upd", MappingPatch{Name: &name})
	if err != nil || result.RestartRequired || result.Mapping.Name != "renamed" {
		t.Fatalf("改名结果异常: %+v %v", result, err)
	}
	proto := "vnc"
	result, err = svc.UpdateMapping(ctx, m.ID, "upd", MappingPatch{Protocol: &proto})
	if err != nil || !result.RestartRequired {
		t.Fatalf("协议变化应提示重建命令: %+v %v", result, err)
	}
	port := 5900
	result, err = svc.UpdateMapping(ctx, m.ID, "upd", MappingPatch{TargetPort: &port})
	if err != nil || !result.RestartRequired {
		t.Fatalf("目标变化应提示重建命令: %+v %v", result, err)
	}
	// 所有权校验。
	if _, err = svc.UpdateMapping(ctx, m.ID, "other", MappingPatch{Name: &name}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("跨用户更新应被拒绝，实际 %v", err)
	}
}

func TestSSHKeyAuth(t *testing.T) {
	_, _, svc := setup(t)
	ctx := context.Background()
	createUser(t, svc, "keyuser", nil)
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ssh.NewPublicKey(pub)
	line := ssh.MarshalAuthorizedKey(key)
	if _, err = svc.AddSSHKey(ctx, "keyuser", "laptop", line); err != nil {
		t.Fatalf("add key: %v", err)
	}
	if _, err = svc.AddSSHKey(ctx, "keyuser", "laptop", line); !errors.Is(err, ErrInvalid) {
		t.Fatalf("重复公钥应被拒绝，实际 %v", err)
	}
	if u := svc.AuthenticateKey(ctx, "keyuser", ssh.FingerprintSHA256(key)); u == nil {
		t.Fatalf("公钥认证应通过")
	}
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	other, _ := ssh.NewPublicKey(otherPub)
	if u := svc.AuthenticateKey(ctx, "keyuser", ssh.FingerprintSHA256(other)); u != nil {
		t.Fatalf("未登记公钥不应通过")
	}
	if err = svc.DeleteSSHKey(ctx, "keyuser", "laptop"); err != nil {
		t.Fatalf("delete key: %v", err)
	}
	if u := svc.AuthenticateKey(ctx, "keyuser", ssh.FingerprintSHA256(key)); u != nil {
		t.Fatalf("删除后公钥不应通过")
	}
}

func TestMappingRuntimeHooksAndUserDisable(t *testing.T) {
	_, _, svc := setup(t)
	rt := newFakeRuntime()
	svc.SetRuntime(rt)
	ctx := context.Background()
	createUser(t, svc, "hook-user", nil)
	m, err := svc.CreateMapping(ctx, MappingInput{Username: "hook-user", Name: "web", Protocol: "http"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.SetMappingEnabled(ctx, m.ID, "hook-user", false); err != nil {
		t.Fatal(err)
	}
	if rt.enabled[m.ID] {
		t.Fatalf("停用未同步运行时")
	}
	// 匿名开关需同步给运行时，以便关闭既有匿名业务流。
	anonymous := true
	if _, err = svc.UpdateMapping(ctx, m.ID, "hook-user", MappingPatch{Anonymous: &anonymous}); err != nil {
		t.Fatal(err)
	}
	if !rt.enabled["anon:"+m.ID] {
		t.Fatalf("匿名开关未同步运行时")
	}
	if err = svc.DeleteMapping(ctx, m.ID, "hook-user"); err != nil {
		t.Fatal(err)
	}
	if len(rt.terminated) != 1 || rt.terminated[0] != m.ID {
		t.Fatalf("删除映射未终止运行时绑定: %v", rt.terminated)
	}
	disabled := false
	if err = svc.EditUser(ctx, "hook-user", func(u *model.User) error { u.Enabled = &disabled; return nil }, nil); err != nil {
		t.Fatal(err)
	}
	if len(rt.closedUsers) != 1 || rt.closedUsers[0] != "hook-user" {
		t.Fatalf("禁用用户未关闭连接: %v", rt.closedUsers)
	}
}

func TestSaveTempMapping(t *testing.T) {
	_, _, svc := setup(t)
	rt := newFakeRuntime()
	svc.SetRuntime(rt)
	ctx := context.Background()
	createUser(t, svc, "temp-user", nil)
	rt.bindings["b1"] = session.BindingView{
		ID: "b1", Username: "temp-user", Type: "http", Protocol: "http", Subdomain: "temp123",
	}
	m, err := svc.SaveTempMapping(ctx, "temp-user", "b1", MappingInput{Name: "saved", TargetHost: "localhost", TargetPort: 8080})
	if err != nil {
		t.Fatalf("在线保存失败: %v", err)
	}
	if m.Subdomain != "temp123" || m.Protocol != "http" {
		t.Fatalf("保存结果不符: %+v", m)
	}
	if adopted, ok := rt.adopted["b1"]; !ok || adopted.ID != m.ID {
		t.Fatalf("未接管临时绑定: %+v", rt.adopted)
	}
	// 已归属映射的绑定不可再次保存。
	if _, err = svc.SaveTempMapping(ctx, "temp-user", "b1", MappingInput{Name: "again"}); err == nil {
		t.Fatalf("重复保存应失败")
	}
}

func boolPtr(v bool) *bool { return &v }

func TestMappingSSHAccessAndKeys(t *testing.T) {
	_, _, svc := setup(t)
	ctx := context.Background()
	createUser(t, svc, "access-user", func(u *model.User) { u.AllowTCP = boolPtr(true) })
	createUser(t, svc, "access-other", func(u *model.User) { u.AllowTCP = boolPtr(true) })

	m, err := svc.CreateMapping(ctx, MappingInput{Username: "access-user", Name: "db", Protocol: "tcp", TargetHost: "db", TargetPort: 3306, TCPAccess: model.TCPAccessSSH})
	if err != nil {
		t.Fatalf("create ssh mapping: %v", err)
	}
	if m.TCPAccess != model.TCPAccessSSH || m.TCPMode != model.TCPModeAuto || m.TCPPort != nil {
		t.Fatalf("SSH 访问映射规范化错误: %+v", m)
	}

	pub1, _, _ := ed25519.GenerateKey(rand.Reader)
	key1, _ := ssh.NewPublicKey(pub1)
	line1 := ssh.MarshalAuthorizedKey(key1)
	k, err := svc.AddMappingKey(ctx, m.ID, "access-user", "laptop", line1)
	if err != nil || k.ID == 0 || k.MappingID != m.ID {
		t.Fatalf("add mapping key: %+v %v", k, err)
	}
	if _, err = svc.AddMappingKey(ctx, m.ID, "access-user", "laptop2", line1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("重复 fingerprint 应被拒绝，实际 %v", err)
	}
	if _, err = svc.AddMappingKey(ctx, m.ID, "access-other", "stolen", line1); !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrForbidden) {
		t.Fatalf("跨用户添加访问密钥应被拒绝，实际 %v", err)
	}
	if _, err := svc.MappingKeys(ctx, m.ID, "access-other"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("跨用户列出访问密钥应被拒绝，实际 %v", err)
	}
	if got := svc.AuthenticateMappingKey(ctx, "access-user", ssh.FingerprintSHA256(key1)); got == nil || got.ID != m.ID {
		t.Fatalf("映射密钥认证未通过")
	}
	if svc.AuthenticateMappingKey(ctx, "access-other", ssh.FingerprintSHA256(key1)) != nil {
		t.Fatalf("映射密钥不能被其他账号使用")
	}
	// 映射公钥不能同时登记为账号公钥，防止被当成完整账号身份。
	if _, err = svc.AddSSHKey(ctx, "access-user", "samekey", line1); err == nil {
		t.Fatalf("映射公钥重复登记为账号公钥应被拒绝")
	}

	pub2, _, _ := ed25519.GenerateKey(rand.Reader)
	key2, _ := ssh.NewPublicKey(pub2)
	if _, err = svc.AddMappingKey(ctx, m.ID, "access-user", "phone", ssh.MarshalAuthorizedKey(key2)); err != nil {
		t.Fatalf("add second mapping key: %v", err)
	}
	if keys, err := svc.MappingKeys(ctx, m.ID, "access-user"); err != nil || len(keys) != 2 {
		t.Fatalf("mapping keys list: %d %v", len(keys), err)
	}
	if err = svc.DeleteMappingKey(ctx, m.ID, "access-user", k.ID); err != nil {
		t.Fatalf("delete mapping key: %v", err)
	}
	if svc.AuthenticateMappingKey(ctx, "access-user", ssh.FingerprintSHA256(key1)) != nil {
		t.Fatalf("撤销后的映射密钥仍通过认证")
	}
	if _, err = svc.MappingKeys(ctx, m.ID, "access-other"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("跨用户查询应被拒绝: %v", err)
	}
}

func TestMappingAccessModeSwitchRequiresRestart(t *testing.T) {
	_, _, svc := setup(t)
	rt := newFakeRuntime()
	svc.SetRuntime(rt)
	ctx := context.Background()
	createUser(t, svc, "switch-user", func(u *model.User) { u.AllowTCP = boolPtr(true) })
	m, err := svc.CreateMapping(ctx, MappingInput{Username: "switch-user", Name: "db", Protocol: "tcp", TargetHost: "db", TargetPort: 3306, TCPAccess: model.TCPAccessDirect, TCPMode: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if m.TCPAccess != model.TCPAccessDirect {
		t.Fatalf("初始访问方式错误: %+v", m)
	}
	mode := model.TCPAccessSSH
	res, err := svc.UpdateMapping(ctx, m.ID, "switch-user", MappingPatch{TCPAccess: &mode})
	if err != nil {
		t.Fatalf("切换 SSH 访问失败: %v", err)
	}
	if !res.RestartRequired || res.Mapping.TCPAccess != model.TCPAccessSSH || res.Mapping.TCPPort != nil || res.Mapping.TCPMode != model.TCPModeAuto {
		t.Fatalf("切换访问方式结果错误: %+v", res)
	}
	if len(rt.terminated) == 0 {
		t.Fatalf("访问方式变化应终止旧绑定并提示重建")
	}
}

func TestMappingRewriteHost(t *testing.T) {
	_, _, svc := setup(t)
	createUser(t, svc, "rewrite-user", nil)
	ctx := context.Background()
	m, err := svc.CreateMapping(ctx, MappingInput{
		Username: "rewrite-user", Name: "dsh", Protocol: "http", Subdomain: "dsh",
		TargetHost: "127.0.0.1", TargetPort: 3080, RewriteHost: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !m.RewriteHost {
		t.Fatal("Host 改写未保存")
	}
	if _, err = svc.CreateMapping(ctx, MappingInput{
		Username: "rewrite-user", Name: "missing-target", Protocol: "http", Subdomain: "dsh2", RewriteHost: true,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("启用 Host 改写但缺少目标应被拒绝: %v", err)
	}
	tcp, err := svc.CreateMapping(ctx, MappingInput{
		Username: "rewrite-user", Name: "tcp", Protocol: "tcp", TargetHost: "127.0.0.1", TargetPort: 3080, RewriteHost: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if tcp.RewriteHost {
		t.Fatal("非 HTTP 映射不应保留 Host 改写")
	}
	off := false
	res, err := svc.UpdateMapping(ctx, m.ID, "rewrite-user", MappingPatch{RewriteHost: &off})
	if err != nil || res.Mapping.RewriteHost || res.RestartRequired {
		t.Fatalf("Host 改写应可热关闭: %+v %v", res, err)
	}
}
