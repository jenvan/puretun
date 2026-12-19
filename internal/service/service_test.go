package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/database"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/repository"
)

func setup(t *testing.T) (*database.Database, config.Layer, *Service) {
	t.Helper()
	ctx := t.Context()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base, err := config.Load(nil, t.TempDir(), "", func(key string) (string, bool) {
		if key == "APP_SECRET_KEY" {
			return auth.GenerateKey(), true
		}
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(ctx, db.DB, base)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Start(ctx, func(config.Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	return db, base, svc
}

func str(s string) *string { return &s }

func TestSettingsRevisionRecovery(t *testing.T) {
	db, base, svc := setup(t)
	ctx := t.Context()
	v, err := svc.UpdateSetting(ctx, 0, "session.default_duration", str("0"))
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "applied" || v.Revision != 1 || v.AppliedRevision != 1 || svc.DefaultSessionDuration() != 0 || v.Effective["session.default_duration"].Source != config.DB {
		t.Fatalf("热应用状态异常: %+v", v.State)
	}
	if _, err = svc.UpdateSetting(ctx, 0, "ratelimit.enabled", str("false")); !errors.Is(err, repository.ErrConflict) {
		t.Fatalf("未拒绝旧版本: %v", err)
	}
	for _, c := range []struct{ k, v string }{{"database_path", "bogus"}, {"app_secret_key", "secret"}, {"tcp_pool.range", "[99,1]"}, {"ratelimit.enabled", "false\n---\ntrue"}} {
		if _, err = svc.UpdateSetting(ctx, 1, c.k, str(c.v)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("未拒绝 %s: %v", c.k, err)
		}
	}
	v, err = svc.UpdateSetting(ctx, 1, "ratelimit.enabled", str("false"))
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "pending" || v.Effective["ratelimit.enabled"].Value != true || v.Desired["ratelimit.enabled"].Value != false {
		t.Fatalf("期望与生效值混用: %+v", v.State)
	}
	runtimeErr := errors.New("监听冲突")
	replacement, err := New(ctx, db.DB, base)
	if err != nil {
		t.Fatal(err)
	}
	if err = replacement.Start(ctx, func(config.Config) error { return runtimeErr }); !errors.Is(err, runtimeErr) {
		t.Fatal(err)
	}
	v, err = replacement.Inspect(ctx)
	if err != nil || v.Status != "failed" || v.Revision != 2 || v.AppliedRevision != 1 || v.Effective != nil {
		t.Fatalf("失败被标为已应用: %+v %v", v.State, err)
	}
	v, err = replacement.UpdateSetting(ctx, 2, "ratelimit.enabled", nil)
	if err != nil || v.Revision != 3 || v.Desired["ratelimit.enabled"].Source != config.Code {
		t.Fatalf("故障修复失败: %+v %v", v.State, err)
	}
	err = replacement.Start(ctx, func(c config.Config) error {
		if !c.RateLimit.Enabled || c.Session.DefaultDuration != 0 {
			t.Fatal("重启未重建期望状态")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	v, err = replacement.UpdateSetting(ctx, 3, "session.default_duration", nil)
	if err != nil || v.Status != "applied" || replacement.DefaultSessionDuration() != 2*time.Hour {
		t.Fatalf("删除覆盖未回退: %+v %v", v.State, err)
	}
}

func TestConcurrentSettingUpdate(t *testing.T) {
	_, _, svc := setup(t)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, duration := range []string{"10m", "20m"} {
		wg.Go(func() {
			_, err := svc.UpdateSetting(t.Context(), 0, "session.default_duration", &duration)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	var ok, conflict int
	for err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, repository.ErrConflict):
			conflict++
		default:
			t.Fatal(err)
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatalf("并发结果 %d/%d", ok, conflict)
	}
}

func TestEncryptedSettingsAndRotation(t *testing.T) {
	db, base, svc := setup(t)
	ctx := t.Context()
	const secret = "samples-notification-credential"
	v, err := svc.UpdateSetting(ctx, 0, "notification_credential", str(secret))
	if err != nil {
		t.Fatal(err)
	}
	jsonView, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Desired["notification_credential"].Configured || bytes.Contains(jsonView, []byte(secret)) || bytes.Contains(jsonView, []byte(base.Config.AppSecretKey)) {
		t.Fatal("配置视图泄露凭据")
	}
	var raw []byte
	var version int
	if err = db.QueryRowContext(ctx, "SELECT value,key_version FROM settings WHERE key='notification_credential'").Scan(&raw, &version); err != nil {
		t.Fatal(err)
	}
	if version != auth.KeyVersion || bytes.Contains(raw, []byte(secret)) {
		t.Fatal("数据库存储未加密")
	}
	next := auth.GenerateKey()
	if err = RotateKey(ctx, db.DB, auth.GenerateKey(), next); err == nil {
		t.Fatal("错误密钥可以轮换")
	}
	if err = RotateKey(ctx, db.DB, base.Config.AppSecretKey, next); err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db.DB, base); err == nil {
		t.Fatal("轮换后接受了旧密钥")
	}
	base.Config.AppSecretKey = next
	replacement, err := New(ctx, db.DB, base)
	if err != nil {
		t.Fatal(err)
	}
	if err = replacement.Start(ctx, func(c config.Config) error {
		if c.NotificationCredential != secret {
			t.Fatal("轮换后丢失凭据")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestNoOpenModeAndUserStorage(t *testing.T) {
	db, base, svc := setup(t)
	ctx := t.Context()
	password := "sample-long-password"
	if svc.Authenticate(ctx, "example", password) != nil {
		t.Fatal("空库放行 SSH")
	}
	if err := svc.CreateUser(ctx, model.User{Username: "example"}, password, true); err != nil {
		t.Fatal(err)
	}
	replacement, err := New(ctx, db.DB, base)
	if err != nil {
		t.Fatal(err)
	}
	if replacement.Authenticate(ctx, "example", password) == nil || replacement.Authenticate(ctx, "example", "wrong-long-password") != nil {
		t.Fatal("SQLite 用户鉴权异常")
	}
	u, err := replacement.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("argon2id")) {
		t.Fatal("返回了密码散列")
	}
	if err = replacement.DeleteUser(ctx, "example"); err != nil {
		t.Fatal(err)
	}
	if replacement.Authenticate(ctx, "example", password) != nil {
		t.Fatal("删除最后账号后重新进入开放模式")
	}
	if err = replacement.DeleteUser(context.Background(), "example"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("错误未区分：%v", err)
	}
}

func TestUnknownHostResponseHotUpdate(t *testing.T) {
	_, _, svc := setup(t)
	ctx := t.Context()
	if status, body := svc.UnknownHostResponse(); status != 404 || body != "404 page not found\n" {
		t.Fatalf("默认响应异常: %d %q", status, body)
	}
	v, err := svc.UpdateSetting(ctx, 0, "web.unknown_host_status", str("403"))
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "applied" || v.Revision != 1 {
		t.Fatalf("状态设置未热应用: %+v", v.State)
	}
	if status, body := svc.UnknownHostResponse(); status != 403 || body != "Forbidden\n" {
		t.Fatalf("状态热应用异常: %d %q", status, body)
	}
	v, err = svc.UpdateSetting(ctx, 1, "web.unknown_host_body", str("未配置该域名"))
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "applied" || v.Revision != 2 {
		t.Fatalf("正文设置未热应用: %+v", v.State)
	}
	if status, body := svc.UnknownHostResponse(); status != 403 || body != "未配置该域名\n" {
		t.Fatalf("正文热应用异常: %d %q", status, body)
	}
}
