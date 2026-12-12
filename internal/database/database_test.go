package database

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupRestoreAndLock(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	backup := filepath.Join(dir, "backup.sqlite")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err = db.ExecContext(ctx, "INSERT INTO install_key VALUES(1,?)", []byte("verifier")); err != nil {
		t.Fatal(err)
	}
	var journal string
	var fk, timeout int
	if err = db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journal); err != nil || journal != "wal" {
		t.Fatal(journal, err)
	}
	if err = db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatal(fk, err)
	}
	if err = db.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatal(timeout, err)
	}
	if _, err = Open(ctx, path); !errors.Is(err, ErrLocked) {
		t.Fatalf("未锁库: %v", err)
	}
	if err = Backup(ctx, db.DB, backup); err != nil {
		t.Fatal(err)
	}
	if err = Backup(ctx, db.DB, backup); !errors.Is(err, os.ErrExist) {
		t.Fatalf("允许覆盖备份: %v", err)
	}
	if err = Restore(ctx, path, backup, nil); !errors.Is(err, ErrLocked) {
		t.Fatalf("允许在线恢复: %v", err)
	}
	if _, err = db.ExecContext(ctx, "UPDATE install_key SET verifier=? WHERE id=1", []byte("changed")); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = Restore(ctx, path, backup, func(*sql.DB) error { return errors.New("wrong key") }); err == nil {
		t.Fatal("错误密钥能恢复")
	}
	read := func() string {
		d, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		var result string
		if err = d.QueryRowContext(ctx, "SELECT verifier FROM install_key").Scan(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	if read() != "changed" {
		t.Fatal("失败恢复污染目标库")
	}
	if err = os.WriteFile(path, []byte("损坏的主库"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = Restore(ctx, path, backup, nil); err != nil {
		t.Fatal(err)
	}
	if read() != "verifier" {
		t.Fatal("快照遗漏 WAL 中的已提交内容")
	}
}

func TestMigrationFailureStopsWrites(t *testing.T) {
	ctx := t.Context()
	p := filepath.Join(t.TempDir(), "db.sqlite")
	db, err := Open(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "UPDATE schema_migrations SET checksum='changed'"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(ctx, p); err == nil {
		t.Fatal("接受了修改后的迁移记录")
	}
	conn, err := openSQL(ctx, p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var checksum string
	if err = conn.QueryRowContext(ctx, "SELECT checksum FROM schema_migrations").Scan(&checksum); err != nil || checksum != "changed" {
		t.Fatal("失败迁移不应改数据", checksum, err)
	}
}
