package cmd

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/database"
	"github.com/jenvan/puretun/internal/service"
)

// applyPendingRestore 在打开数据库前应用管理后台上传的备份。
// 在线替换 SQLite 主文件会有并发与锁风险，因此上传只排队，重启时离线恢复。
func applyPendingRestore(ctx context.Context, base config.Layer) error {
	dir := filepath.Dir(base.Config.DatabasePath)
	backupDir := filepath.Join(dir, "backups")
	marker := filepath.Join(backupDir, "restore.pending")
	data, err := os.ReadFile(marker)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取待恢复标记: %w", err)
	}
	name := strings.TrimSpace(string(data))
	if name == "" || name != filepath.Base(name) || !strings.HasSuffix(name, ".db") {
		return fmt.Errorf("待恢复备份文件名无效")
	}
	sealer, err := auth.NewSealer(base.Config.AppSecretKey)
	if err != nil {
		return err
	}
	src := filepath.Join(backupDir, name)
	if err := database.Restore(ctx, base.Config.DatabasePath, src, func(db *sql.DB) error {
		return service.VerifyKey(ctx, db, sealer)
	}); err != nil {
		return fmt.Errorf("应用待恢复备份 %s: %w", name, err)
	}
	if err := os.Remove(marker); err != nil {
		return fmt.Errorf("清除待恢复标记: %w", err)
	}
	return nil
}
