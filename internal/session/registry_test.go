package session

import (
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/model"
)

func newConn(id, username string) *ConnSession {
	c := NewConnSession(id, username, "1.2.3.4:5000", 0, nil)
	c.SetConnCloser(func() error { return nil })
	return c
}

func httpBinding(id, sub string) *TunnelBinding {
	b := NewBinding(id)
	b.Type = TunnelHTTP
	b.Protocol = model.ProtocolHTTP
	b.Subdomain = sub
	return b
}

func tcpBinding(id string, port int) *TunnelBinding {
	b := NewBinding(id)
	b.Type = TunnelTCP
	b.Protocol = model.ProtocolTCP
	b.Port = port
	return b
}

func TestUserMayHoldMultipleConnections(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(newConn("c1", "alice"), 2); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := r.Register(newConn("c2", "alice"), 2); err != nil {
		t.Fatalf("second: %v", err)
	}
	if n := r.ConnectionCount("alice"); n != 2 {
		t.Fatalf("连接数 = %d", n)
	}
	if err := r.Register(newConn("c3", "alice"), 2); err != ErrConnQuota {
		t.Fatalf("预期配额拒绝，实际 %v", err)
	}
	if n := r.CloseUser("alice"); n != 2 {
		t.Fatalf("CloseUser 关闭数量 = %d", n)
	}
}

func TestAddBindingDetectsResourceConflicts(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(newConn("c1", "alice"), 0); err != nil {
		t.Fatal(err)
	}
	if err := r.AddBinding("c1", httpBinding("b1", "abc")); err != nil {
		t.Fatalf("first http binding: %v", err)
	}
	if err := r.AddBinding("c1", httpBinding("b2", "abc")); err != ErrSubdomainInUse {
		t.Fatalf("预期 ErrSubdomainInUse，实际 %v", err)
	}
	if err := r.AddBinding("c1", tcpBinding("b3", 15000)); err != nil {
		t.Fatalf("first tcp binding: %v", err)
	}
	if err := r.AddBinding("c1", tcpBinding("b4", 15000)); err != ErrPortInUse {
		t.Fatalf("预期 ErrPortInUse，实际 %v", err)
	}
}

func TestMappingAcceptsSingleBinding(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(newConn("c1", "alice"), 0)
	_ = r.Register(newConn("c2", "bob"), 0)
	b1 := httpBinding("b1", "alpha")
	b1.MappingID = "mp-1"
	if err := r.AddBinding("c1", b1); err != nil {
		t.Fatal(err)
	}
	b2 := httpBinding("b2", "beta")
	b2.MappingID = "mp-1"
	if err := r.AddBinding("c2", b2); err != ErrMappingInUse {
		t.Fatalf("预期 ErrMappingInUse，实际 %v", err)
	}
}

func TestWebOnlyLogicalPortAllocated(t *testing.T) {
	r := NewRegistry()
	r.SetLogicalRange(61000, 61001)
	_ = r.Register(newConn("c1", "alice"), 0)
	b1 := NewBinding("b1")
	b1.Type, b1.Protocol = TunnelWebOnly, model.ProtocolSSH
	if err := r.AddBinding("c1", b1); err != nil {
		t.Fatal(err)
	}
	b2 := NewBinding("b2")
	b2.Type, b2.Protocol = TunnelWebOnly, model.ProtocolVNC
	if err := r.AddBinding("c1", b2); err != nil {
		t.Fatal(err)
	}
	b3 := NewBinding("b3")
	b3.Type, b3.Protocol = TunnelWebOnly, model.ProtocolVNC
	if err := r.AddBinding("c1", b3); err != ErrPortInUse {
		t.Fatalf("逻辑端口耗尽应报错，实际 %v", err)
	}
	if b1.LogicalPort < 61000 || b1.LogicalPort > 61001 || b1.LogicalPort == b2.LogicalPort {
		t.Fatalf("逻辑端口分配异常: %d %d", b1.LogicalPort, b2.LogicalPort)
	}
	if _, ok := r.LookupByLogicalPort(b1.LogicalPort); !ok {
		t.Fatalf("按逻辑端口查找失败")
	}
}

func TestAddBindingMissingConn(t *testing.T) {
	r := NewRegistry()
	if err := r.AddBinding("ghost", httpBinding("b1", "x")); err != ErrSessionNotFound {
		t.Fatalf("预期 ErrSessionNotFound，实际 %v", err)
	}
}

func TestRegistryLookups(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(newConn("c1", "alice"), 0)
	_ = r.AddBinding("c1", httpBinding("b1", "alice"))
	_ = r.AddBinding("c1", tcpBinding("b2", 15432))
	if _, ok := r.LookupBySubdomain("alice"); !ok {
		t.Fatalf("bySubdomain 查询失败")
	}
	if _, ok := r.LookupByPort(15432); !ok {
		t.Fatalf("byPort 查询失败")
	}
	if !r.SubdomainInUse("alice") || !r.PortInUse(15432) {
		t.Fatalf("占用查询异常")
	}
}

func TestRemoveBindingClearsIndex(t *testing.T) {
	r := NewRegistry()
	c := newConn("c1", "alice")
	_ = r.Register(c, 0)
	_ = r.AddBinding("c1", httpBinding("b1", "alice"))

	if err := r.RemoveBinding("c1", "b1"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if r.SubdomainInUse("alice") || len(c.Bindings()) != 0 {
		t.Fatalf("索引未清理")
	}
}

func TestRemoveIsIdempotentAndKeepsNewBindings(t *testing.T) {
	r := NewRegistry()
	c1 := newConn("c1", "alice")
	_ = r.Register(c1, 0)
	_ = r.AddBinding("c1", httpBinding("b1", "alice"))

	closed := atomic.Int32{}
	c1.SetConnCloser(func() error { closed.Add(1); return nil })
	if !r.Remove("c1") {
		t.Fatalf("首次 Remove 应返回 true")
	}
	if r.Remove("c1") {
		t.Fatalf("重复 Remove 应返回 false")
	}
	if closed.Load() != 1 {
		t.Fatalf("connCloser 应只被调用一次，实际 %d", closed.Load())
	}

	// 旧连接的延迟清理不得删除新连接的绑定。
	c2 := newConn("c2", "alice")
	_ = r.Register(c2, 0)
	b := httpBinding("b2", "alice")
	if err := r.AddBinding("c2", b); err != nil {
		t.Fatalf("新绑定失败: %v", err)
	}
	r.Remove("c1")
	if _, ok := r.LookupBySubdomain("alice"); !ok {
		t.Fatalf("旧连接清理删除了新绑定")
	}
}

func TestDisableMappingClosesTrackedSessions(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(newConn("c1", "alice"), 0)
	b := httpBinding("b1", "alpha")
	b.MappingID = "mp-1"
	if err := r.AddBinding("c1", b); err != nil {
		t.Fatal(err)
	}
	conn := &fakeCloser{}
	b.Track(conn)
	if !r.SetMappingEnabled("mp-1", false) {
		t.Fatalf("未找到映射绑定")
	}
	if !conn.closed.Load() {
		t.Fatalf("停用未关闭业务连接")
	}
	if b.Enabled() {
		t.Fatalf("停用后绑定应拒绝新访问")
	}
	if _, ok := r.LookupByMapping("mp-1"); !ok {
		t.Fatalf("停用后绑定不应被移除")
	}
}

func TestTerminateMappingKeepsConnection(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(newConn("c1", "alice"), 0)
	b := tcpBinding("b1", 15001)
	b.MappingID = "mp-1"
	_ = r.AddBinding("c1", b)
	if !r.TerminateMapping("mp-1") {
		t.Fatalf("TerminateMapping 返回 false")
	}
	if r.Count() != 1 || r.PortInUse(15001) {
		t.Fatalf("终止映射不应关闭连接或保留端口")
	}
}

func TestUpdateMappingSubdomain(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(newConn("c1", "alice"), 0)
	b := httpBinding("b1", "old")
	b.MappingID = "mp-1"
	_ = r.AddBinding("c1", b)
	renamed := ""
	b.SetSubdomainRenamer(func(old, want string) { renamed = old + "->" + want })
	if !r.UpdateMappingSubdomain("mp-1", "new") {
		t.Fatalf("在线改子域失败")
	}
	if renamed != "old->new" || r.SubdomainInUse("old") || !r.SubdomainInUse("new") {
		t.Fatalf("子域索引或回调异常: %q", renamed)
	}
}

func TestAdoptMapping(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(newConn("c1", "alice"), 0)
	b := httpBinding("b1", "temp")
	_ = r.AddBinding("c1", b)
	m := model.Mapping{ID: "mp-9", Username: "alice", Protocol: model.ProtocolHTTP, Subdomain: "temp", Enabled: true}
	if err := r.AdoptMapping("b1", m); err != nil {
		t.Fatalf("在线保存临时映射失败: %v", err)
	}
	if _, ok := r.LookupByMapping("mp-9"); !ok {
		t.Fatalf("映射索引未建立")
	}
	if v, ok := r.BindingView("b1"); !ok || v.MappingID != "mp-9" || v.Username != "alice" {
		t.Fatalf("绑定视图异常: %+v", v)
	}
}

func TestExpiryFiresClose(t *testing.T) {
	r := NewRegistry()
	fired := make(chan struct{})
	c := NewConnSession("c1", "alice", "addr", 20*time.Millisecond, func() {
		r.Remove("c1")
		close(fired)
	})
	c.SetConnCloser(func() error { return nil })
	_ = r.Register(c, 0)

	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatalf("到期回调未触发")
	}
	if r.Count() != 0 {
		t.Fatalf("到期后未清理")
	}
}

func TestZeroDurationNeverExpires(t *testing.T) {
	c := NewConnSession("c1", "alice", "addr", 0, func() {
		t.Fatalf("duration=0 不应触发到期")
	})
	if !c.ExpiresAt.IsZero() {
		t.Fatalf("ExpiresAt 应为零值")
	}
	time.Sleep(20 * time.Millisecond)
}

type fakeCloser struct{ closed atomic.Bool }

func (f *fakeCloser) Close() error { f.closed.Store(true); return nil }

var _ io.Closer = (*fakeCloser)(nil)

func TestAnonymousConnectionsClosedWhenPrivate(t *testing.T) {
	b := httpBinding("b1", "alpha")
	owner, anon := &fakeCloser{}, &fakeCloser{}
	b.Track(owner)
	b.TrackAnonymous(anon)
	b.CloseAnonymous()
	if !anon.closed.Load() {
		t.Fatalf("匿名连接应被关闭")
	}
	if owner.closed.Load() {
		t.Fatalf("所有者连接不应被匿名撤销影响")
	}
	b.SetEnabled(false)
	if !owner.closed.Load() {
		t.Fatalf("停用映射应关闭所有业务连接")
	}
}

func TestCloseHookRecordsReasonAndTraffic(t *testing.T) {
	r := NewRegistry()
	var gotReason string
	var gotBindings int
	var gotIn, gotOut int64
	r.SetCloseHook(func(_ *ConnSession, reason string, bindings int, in, out int64) {
		gotReason, gotBindings, gotIn, gotOut = reason, bindings, in, out
	})
	c := newConn("c1", "alice")
	_ = r.Register(c, 0)
	b := httpBinding("b1", "alpha")
	_ = r.AddBinding("c1", b)
	b.BytesIn.Add(11)
	b.BytesOut.Add(7)
	if !r.RemoveWithReason("c1", "kicked") {
		t.Fatal("RemoveWithReason 应成功")
	}
	if gotReason != "kicked" || gotBindings != 1 || gotIn != 11 || gotOut != 7 {
		t.Fatalf("关闭钩子数据异常: %q %d %d %d", gotReason, gotBindings, gotIn, gotOut)
	}
}
