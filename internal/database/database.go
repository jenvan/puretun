// Package database 管理 SQLite 打开、迁移、进程锁和一致性备份。
package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofrs/flock"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

var ErrLocked = errors.New("数据库已被占用（离线操作请先停止 PureTun）")

type Database struct {
	*sql.DB
	lock *flock.Flock
}

func acquire(path string) (string, *flock.Flock, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Dir(abs)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", nil, err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", nil, err
	}
	abs = filepath.Join(dir, filepath.Base(abs))
	if fi, err := os.Lstat(abs); err == nil && !fi.Mode().IsRegular() {
		return "", nil, errors.New("数据库必须是普通文件")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, err
	}
	lock := flock.New(abs+".lock", flock.SetPermissions(0600))
	ok, err := lock.TryLock()
	if err != nil {
		return "", nil, err
	}
	if !ok {
		_ = lock.Close()
		return "", nil, ErrLocked
	}
	return abs, lock, nil
}

func dsn(path string, readonly bool) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	q := u.Query()
	if readonly {
		q.Set("mode", "ro")
	} else {
		q.Set("mode", "rw")
	}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	u.RawQuery = q.Encode()
	return u.String()
}

func openSQL(ctx context.Context, path string, readonly bool) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn(path, readonly))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func Open(ctx context.Context, path string) (*Database, error) {
	abs, lock, err := acquire(path)
	if err != nil {
		return nil, err
	}
	db, err := openExistingOrCreate(ctx, abs)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	d := &Database{db, lock}
	if err = migrate(ctx, db); err != nil {
		_ = d.Close()
		return nil, fmt.Errorf("迁移数据库: %w", err)
	}
	return d, nil
}

func openExistingOrCreate(ctx context.Context, path string) (*sql.DB, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	db, err := openSQL(ctx, path, false)
	if err != nil {
		return nil, err
	}
	var mode string
	if err = db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode); err != nil || mode != "wal" {
		_ = db.Close()
		return nil, fmt.Errorf("无法启用 WAL (%s): %v", mode, err)
	}
	return db, nil
}

func (d *Database) Close() error { return errors.Join(d.DB.Close(), d.lock.Close()) }

type migration struct{ name, body, checksum string }

func manifest() ([]migration, error) {
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return nil, err
	}
	out := make([]migration, 0, len(entries))
	for i, e := range entries {
		if !strings.HasPrefix(e.Name(), fmt.Sprintf("%03d_", i+1)) || !strings.HasSuffix(e.Name(), ".sql") {
			return nil, fmt.Errorf("错误的迁移文件名 %s", e.Name())
		}
		raw, err := migrations.ReadFile("migrations/" + e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, migration{e.Name(), string(raw), fmt.Sprintf("%x", sha256.Sum256(raw))})
	}
	return out, nil
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func version(ctx context.Context, q queryer, list []migration) (int, error) {
	rows, err := q.QueryContext(ctx, "SELECT version,name,checksum FROM schema_migrations ORDER BY version")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var v int
		var name, checksum string
		if err = rows.Scan(&v, &name, &checksum); err != nil {
			return 0, err
		}
		if v != n+1 || n >= len(list) || name != list[n].name || checksum != list[n].checksum {
			return 0, errors.New("迁移记录缺失、已被改写或来自更新版本")
		}
		n++
	}
	return n, rows.Err()
}

func migrate(ctx context.Context, db *sql.DB) error {
	list, err := manifest()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, checksum TEXT NOT NULL, applied_at INTEGER NOT NULL DEFAULT (unixepoch())) STRICT`)
	if err != nil {
		return err
	}
	n, err := version(ctx, tx, list)
	if err != nil {
		return err
	}
	for i := n; i < len(list); i++ {
		m := list[i]
		if _, err = tx.ExecContext(ctx, m.body); err != nil {
			return fmt.Errorf("%s: %w", m.name, err)
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations(version,name,checksum) VALUES(?,?,?)", i+1, m.name, m.checksum); err != nil {
			return err
		}
	}
	return tx.Commit()
}
