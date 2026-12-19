package service

import (
	"context"
	"encoding/base32"
	"errors"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/model"
)

func TestLastAdminProtection(t *testing.T) {
	_, _, svc := setup(t)
	ctx := context.Background()
	admin := model.User{Username: "root", Role: "admin"}
	if err := svc.CreateUser(ctx, admin, "root-long-password-1", false); err != nil {
		t.Fatal(err)
	}
	disabled := false
	if err := svc.EditUser(ctx, "root", func(u *model.User) error { u.Enabled = &disabled; return nil }, nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("停用最后管理员应被拒绝: %v", err)
	}
	if err := svc.DeleteUser(ctx, "root"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("删除最后管理员应被拒绝: %v", err)
	}
	// 增加第二个管理员后可停用第一个。
	if err := svc.CreateUser(ctx, model.User{Username: "root2", Role: "admin"}, "root2-long-password-1", false); err != nil {
		t.Fatal(err)
	}
	if err := svc.EditUser(ctx, "root", func(u *model.User) error { u.Enabled = &disabled; return nil }, nil); err != nil {
		t.Fatalf("非最后管理员应可停用: %v", err)
	}
	// root 已停用，root2 是唯一有效管理员；不能用“管理员总数”绕过最后有效管理员保护。
	if err := svc.EditUser(ctx, "root2", func(u *model.User) error { u.Enabled = &disabled; return nil }, nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("停用最后有效管理员应被拒绝: %v", err)
	}
}

func TestCreateUserDoesNotUpsertExisting(t *testing.T) {
	_, _, svc := setup(t)
	ctx := context.Background()
	if err := svc.CreateUser(ctx, model.User{Username: "root", Role: "admin"}, "root-long-password-1", false); err != nil {
		t.Fatal(err)
	}
	if err := svc.CreateUser(ctx, model.User{Username: "root"}, "attacker-long-password-2", false); err == nil {
		t.Fatal("重复创建用户不应覆盖既有账号")
	}
	if svc.Authenticate(ctx, "root", "root-long-password-1") == nil {
		t.Fatal("重复创建覆盖了既有管理员密码")
	}
}

func TestResetTOTP(t *testing.T) {
	_, _, svc := setup(t)
	ctx := context.Background()
	createUser(t, svc, "alice", nil)
	secretB32, _, err := svc.BeginTOTPSetup(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secretB32)
	if err != nil {
		t.Fatal(err)
	}
	code := auth.TOTPCodeAt(raw, auth.TOTPStep(time.Now()))
	if _, err = svc.EnableTOTP(ctx, "alice", code); err != nil {
		t.Fatal(err)
	}
	if err = svc.VerifySecondFactor(ctx, "alice", code); err == nil {
		t.Fatal("启用 TOTP 的验证码不应再次通过登录/再认证")
	}
	if err = svc.ResetTOTP(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	u, err := svc.store.User(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if u.TOTPEnabled || len(u.TOTPSecret) != 0 {
		t.Fatalf("救援后 TOTP 未清除: %+v", u)
	}
	if n, _ := svc.RecoveryCodeCount(ctx, "alice"); n != 0 {
		t.Fatalf("救援后恢复码未清除: %d", n)
	}
}

func TestRotateKeyReencryptsTOTP(t *testing.T) {
	db, base, svc := setup(t)
	ctx := t.Context()
	if err := svc.CreateUser(ctx, model.User{Username: "alice"}, "alice-long-password-1", false); err != nil {
		t.Fatal(err)
	}
	secretB32, _, err := svc.BeginTOTPSetup(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secretB32)
	if err != nil {
		t.Fatal(err)
	}
	step := auth.TOTPStep(time.Now())
	if _, err := svc.EnableTOTP(ctx, "alice", auth.TOTPCodeAt(raw, step)); err != nil {
		t.Fatal(err)
	}
	next := auth.GenerateKey()
	if err := RotateKey(ctx, db.DB, base.Config.AppSecretKey, next); err != nil {
		t.Fatalf("轮换密钥失败: %v", err)
	}
	base.Config.AppSecretKey = next
	replacement, err := New(ctx, db.DB, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := replacement.VerifySecondFactor(ctx, "alice", auth.TOTPCodeAt(raw, step+1)); err != nil {
		t.Fatalf("轮换后 TOTP 种子未正确重加密: %v", err)
	}
}
