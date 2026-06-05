package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jenvan/puretun/internal/config"
	"github.com/spf13/cobra"
)

var initCmd = &cobra.Command{
	Use:   "init [path]",
	Short: "在指定路径生成默认配置文件（已存在则改名备份）",
	Long: `生成默认配置文件到指定路径（默认 configs/puretun.yaml）。
若目标文件已存在，会自动备份为 <path>.bak.<timestamp>。`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "configs/puretun.yaml"
		if len(args) == 1 {
			path = args[0]
		}
		// 已存在则备份改名
		if _, err := os.Stat(path); err == nil {
			backup := fmt.Sprintf("%s.bak.%s", path, time.Now().Format("20060102-150405"))
			if err := os.Rename(path, backup); err != nil {
				return fmt.Errorf("备份旧配置失败: %w", err)
			}
			fmt.Printf("已备份旧配置: %s\n", backup)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("检查 %s 失败: %w", path, err)
		}

		// 创建父目录
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0755); err != nil {
				return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
			}
		}

		// 生成默认配置（ApplyDefaults 填充全部默认值）
		cfg := &config.Config{}
		cfg.ApplyDefaults()
		if err := config.Save(path, cfg); err != nil {
			return err
		}
		fmt.Printf("已生成默认配置: %s\n", path)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(initCmd)
}
