package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/repository"
	"github.com/jenvan/puretun/internal/session"
)

func TestAuditRedaction(t *testing.T) {
	_, _, svc := setup(t)
	ctx := context.Background()
	if err := svc.Audit(ctx, AuditEvent{
		Actor: "root", Action: "test.action", TargetType: "user", TargetID: "alice", IP: "127.0.0.1",
		Detail: map[string]any{"password": "super-secret", "token": "tok-123", "note": "ok", "count": 2},
	}); err != nil {
		t.Fatal(err)
	}
	logs, total, err := svc.AuditLogs(ctx, repository.AuditFilter{})
	if err != nil || total != 1 || len(logs) != 1 {
		t.Fatalf("审计查询失败: %v %d", err, total)
	}
	detail := logs[0].Detail
	if strings.Contains(detail, "super-secret") || strings.Contains(detail, "tok-123") {
		t.Fatalf("敏感值未脱敏: %s", detail)
	}
	if !strings.Contains(detail, "[redacted]") || !strings.Contains(detail, "ok") || !strings.Contains(detail, `"count":2`) {
		t.Fatalf("脱敏后的明细不完整: %s", detail)
	}
}

func TestTrafficAggregation(t *testing.T) {
	_, _, svc := setup(t)
	rt := newFakeRuntime()
	svc.SetRuntime(rt)
	last := map[string]session.TrafficBinding{}
	rt.snapshots = []session.TrafficBinding{{BindingID: "b1", Username: "alice", MappingID: "mp-1", BytesIn: 100, BytesOut: 50}}
	svc.flushTraffic(last)

	var in, out int64
	if err := svc.store.DB.QueryRow("SELECT bytes_in,bytes_out FROM traffic_daily WHERE username='alice' AND mapping_id='mp-1'").Scan(&in, &out); err != nil {
		t.Fatal(err)
	}
	if in != 100 || out != 50 {
		t.Fatalf("首轮汇总异常: %d %d", in, out)
	}
	rt.snapshots[0].BytesIn, rt.snapshots[0].BytesOut = 150, 80
	svc.flushTraffic(last)
	if err := svc.store.DB.QueryRow("SELECT bytes_in,bytes_out FROM traffic_daily WHERE username='alice' AND mapping_id='mp-1'").Scan(&in, &out); err != nil {
		t.Fatal(err)
	}
	if in != 150 || out != 80 {
		t.Fatalf("增量汇总异常: %d %d", in, out)
	}
	// 绑定消失后不再产生新行。
	rt.snapshots = nil
	svc.flushTraffic(last)
	var rows int
	if err := svc.store.DB.QueryRow("SELECT COUNT(*) FROM traffic_daily").Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("流量行数异常: %v %d", err, rows)
	}
}

func TestRetentionCleanup(t *testing.T) {
	_, _, svc := setup(t)
	ctx := context.Background()
	old := time.Now().UTC().AddDate(0, 0, -400)
	if err := svc.store.InsertAudit(ctx, model.AuditLog{At: old, Actor: "old", Action: "x", TargetType: "user", Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.store.InsertConnectionHistory(ctx, model.ConnectionHistory{ID: "old", Username: "u", StartedAt: old, EndedAt: old, Reason: "disconnect"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.store.UpsertTraffic(ctx, old.Format("2006-01-02"), "u", "", 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := svc.store.CleanupRetention(ctx, time.Now().AddDate(0, 0, -90), time.Now().AddDate(0, 0, -30), time.Now().AddDate(0, 0, -365)); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"audit_logs", "connection_history", "traffic_daily"} {
		var n int
		if err := svc.store.DB.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s 未清理: %v %d", table, err, n)
		}
	}
}

func TestAllowEgress(t *testing.T) {
	_, _, svc := setup(t)
	user := model.User{Username: "alice"}
	if svc.AllowEgress(user) {
		t.Fatal("未显式授权时默认不允许出站代理")
	}
	yes := true
	user.AllowEgress = &yes
	if !svc.AllowEgress(user) {
		t.Fatal("显式授权未生效")
	}
	_ = errors.Is(nil, nil)
}
