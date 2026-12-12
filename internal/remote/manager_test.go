package remote

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/database"
	"github.com/jenvan/puretun/internal/service"
)

func TestManagerConcurrencyLimit(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base := config.Layer{Config: config.Defaults()}
	base.Config.AppSecretKey = auth.GenerateKey()
	base.Config.Remote.MaxSessions = 1
	svc, err := service.New(ctx, db.DB, base)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Start(ctx, func(config.Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	m := New(svc, nil)
	if !m.acquire("mp-1") {
		t.Fatal("首个会话应放行")
	}
	if m.acquire("mp-1") {
		t.Fatal("超过并发上限应拒绝")
	}
	if !m.acquire("mp-2") {
		t.Fatal("不同映射独立计数")
	}
	m.release("mp-1")
	if !m.acquire("mp-1") {
		t.Fatal("释放后应可再次放行")
	}
}
