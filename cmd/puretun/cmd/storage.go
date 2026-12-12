package cmd

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/database"
	"github.com/jenvan/puretun/internal/service"
	"github.com/spf13/cobra"
)

var offline bool
var offlineConfig string

var settingsCmd = &cobra.Command{Use: "settings", Short: "查看或管理业务配置及生效状态"}
var showSettings = &cobra.Command{Use: "show", Short: "查看有效值、来源、期望值和版本", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
	var out service.SettingsView
	if err := adminClient().Get("/api/settings", &out); err != nil {
		return err
	}
	return printSettings(cmd, out)
}}

func editSettings(unset bool) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		rev, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil || rev < 0 {
			return errors.New("revision 必须为非负整数")
		}
		var value *string
		if !unset {
			raw, err := readBounded(cmd.InOrStdin(), 64<<10)
			if err != nil {
				return err
			}
			v := string(raw)
			value = &v
		}
		var out service.SettingsView
		if offline {
			base, err := startup(offlineConfig)
			if err != nil {
				return err
			}
			db, err := database.Open(cmd.Context(), base.Config.DatabasePath)
			if err != nil {
				return err
			}
			defer db.Close()
			svc, err := service.New(cmd.Context(), db.DB, base)
			if err != nil {
				return err
			}
			out, err = svc.UpdateSetting(cmd.Context(), rev, args[0], value)
			if err != nil {
				return err
			}
		} else {
			path := "/api/settings/" + url.PathEscape(args[0])
			err = adminClient().Patch(path, map[string]any{"revision": rev, "value": value, "unset": unset}, &out)
			if err != nil {
				return err
			}
		}
		return printSettings(cmd, out)
	}
}

var repairSettings = &cobra.Command{Use: "inspect", Short: "离线查看数据库配置版本（服务必须停止）", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
	base, err := startup(offlineConfig)
	if err != nil {
		return err
	}
	db, err := database.Open(cmd.Context(), base.Config.DatabasePath)
	if err != nil {
		return err
	}
	defer db.Close()
	svc, err := service.New(cmd.Context(), db.DB, base)
	if err != nil {
		return err
	}
	out, err := svc.Inspect(cmd.Context())
	if err != nil {
		return err
	}
	return printSettings(cmd, out)
}}

func printSettings(cmd *cobra.Command, view service.SettingsView) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(view)
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("标准输入超过大小限制")
	}
	return b, nil
}

var databaseCmd = &cobra.Command{Use: "db", Short: "备份、恢复数据库及轮换加密密钥"}
var backupCmd = &cobra.Command{Use: "backup <path>", Short: "在线生成一致性备份（目标文件不得存在）", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
	path, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	return adminClient().Post("/api/database/backup", map[string]string{"path": path}, nil)
}}
var restoreCmd = &cobra.Command{Use: "restore <path>", Short: "校验备份和密钥后离线恢复（覆盖启动配置指定的数据库）", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
	base, err := startup(offlineConfig)
	if err != nil {
		return err
	}
	sealer, err := auth.NewSealer(base.Config.AppSecretKey)
	if err != nil {
		return err
	}
	return database.Restore(cmd.Context(), base.Config.DatabasePath, args[0], func(db *sql.DB) error { return service.VerifyKey(cmd.Context(), db, sealer) })
}}
var rotateCmd = &cobra.Command{Use: "rotate-key", Short: "从标准输入读取新 APP_SECRET_KEY 并离线重加密", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
	base, err := startup(offlineConfig)
	if err != nil {
		return err
	}
	raw, err := readBounded(cmd.InOrStdin(), 128)
	if err != nil {
		return err
	}
	defer clear(raw)
	next := strings.TrimSpace(string(raw))
	if next == base.Config.AppSecretKey {
		return errors.New("新密钥必须与旧密钥不同")
	}
	db, err := database.Open(cmd.Context(), base.Config.DatabasePath)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = service.RotateKey(cmd.Context(), db.DB, base.Config.AppSecretKey, next); err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), "密钥已轮换；请配置新的 APP_SECRET_KEY 后启动服务。旧备份继续使用对应旧密钥。")
	return nil
}}

func init() {
	set := &cobra.Command{Use: "set <key> <revision>", Short: "从标准输入读取一个 YAML 值并暂存", Args: cobra.ExactArgs(2), RunE: editSettings(false)}
	unset := &cobra.Command{Use: "unset <key> <revision>", Short: "删除数据库覆盖，回退到下层配置", Args: cobra.ExactArgs(2), RunE: editSettings(true)}
	for _, cmd := range []*cobra.Command{set, unset} {
		cmd.Flags().BoolVar(&offline, "offline", false, "停服后直接修正数据库")
	}
	for _, cmd := range []*cobra.Command{set, unset, repairSettings, restoreCmd, rotateCmd} {
		cmd.Flags().StringVarP(&offlineConfig, "config", "c", "", "显式启动配置文件（仅离线操作）")
	}
	settingsCmd.AddCommand(showSettings, repairSettings, set, unset)
	databaseCmd.AddCommand(backupCmd, restoreCmd, rotateCmd)
	rootCmd.AddCommand(settingsCmd, databaseCmd, &cobra.Command{Use: "generate-key", Short: "生成部署所需的 APP_SECRET_KEY", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { fmt.Fprintln(cmd.OutOrStdout(), auth.GenerateKey()) }})
}
