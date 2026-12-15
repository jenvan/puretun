package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Backup 通过 SQLite 生成含 WAL 中已提交内容的一致副本。目标不能已存在。
func Backup(ctx context.Context, db *sql.DB, dst string) error {
	tmp, cleanup, err := snapshot(ctx, db, dst)
	if err != nil {
		return err
	}
	defer cleanup()
	if err = os.Link(tmp, dst); err != nil {
		return fmt.Errorf("发布备份: %w", err)
	}
	return nil
}

func snapshot(ctx context.Context, db *sql.DB, dst string) (string, func(), error) {
	f, err := os.CreateTemp(filepath.Dir(dst), ".puretun-snapshot-*")
	if err != nil {
		return "", nil, err
	}
	name := f.Name()
	cleanup := func() { _ = os.Remove(name) }
	if err = f.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	if _, err = db.ExecContext(ctx, "VACUUM main INTO ?", name); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("生成 SQLite 快照: %w", err)
	}
	f, err = os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	if err = errors.Join(f.Sync(), f.Close()); err != nil {
		cleanup()
		return "", nil, err
	}
	return name, cleanup, nil
}

// Validate 只读校验备份完整性、外键、迁移记录和部署密钥，不改动数据库。
func Validate(ctx context.Context, src string, verify func(*sql.DB) error) error {
	source, err := openSQL(ctx, src, true)
	if err != nil {
		return err
	}
	defer source.Close()
	return checkBackup(ctx, source, verify)
}

// Restore 在持有离线锁时验证备份，再原子替换主文件。verify 可校验部署密钥。
func Restore(ctx context.Context, dst, src string, verify func(*sql.DB) error) error {
	dst, lock, err := acquire(dst)
	if err != nil {
		return err
	}
	defer lock.Close()
	src, err = filepath.Abs(src)
	if err != nil {
		return err
	}
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !srcInfo.Mode().IsRegular() {
		return errors.New("备份必须为普通文件")
	}
	if dstInfo, err := os.Stat(dst); err == nil && os.SameFile(dstInfo, srcInfo) {
		return errors.New("备份不能是目标文件")
	}
	source, err := openSQL(ctx, src, true)
	if err != nil {
		return err
	}
	defer source.Close()
	tmp, cleanup, err := snapshot(ctx, source, dst)
	if err != nil {
		return err
	}
	defer cleanup()
	check, err := openSQL(ctx, tmp, true)
	if err != nil {
		return err
	}
	err = checkBackup(ctx, check, verify)
	closeErr := check.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return err
	}
	if _, err = os.Lstat(dst + "-wal"); err == nil {
		current, err := openSQL(ctx, dst, false)
		if err != nil {
			return err
		}
		var busy, frames, done int
		err = current.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &done)
		if err = errors.Join(err, current.Close()); err != nil {
			return err
		}
		if busy != 0 {
			return errors.New("目标数据库无法清空 WAL")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err = os.Lstat(dst + suffix); err == nil {
			return fmt.Errorf("目标数据库仍存在 %s，拒绝覆盖", suffix)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.Rename(tmp, dst)
}

func checkBackup(ctx context.Context, db *sql.DB, verify func(*sql.DB) error) error {
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return errors.New("备份完整性检查失败")
	}
	bad, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	invalid := bad.Next()
	err = errors.Join(bad.Err(), bad.Close())
	if err != nil {
		return err
	}
	if invalid {
		return errors.New("备份存在外键错误")
	}
	list, err := manifest()
	if err != nil {
		return err
	}
	n, err := version(ctx, db, list)
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("备份不是 PureTun 安装数据库")
	}
	if verify != nil {
		return verify(db)
	}
	return nil
}
