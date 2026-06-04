package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var statsCmd = &cobra.Command{
	Use:   "stats",
	Short: "查看运行时统计",
	RunE: func(cmd *cobra.Command, args []string) error {
		var stats map[string]any
		if err := adminClient().Get("/api/stats", &stats); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(stats)
	},
}

var certCmd = &cobra.Command{
	Use:   "cert",
	Short: "证书管理",
}

var certReloadCmd = &cobra.Command{
	Use:   "reload",
	Short: "热加载证书（按当前配置文件中 tls.certs 列表）",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := adminClient().Post("/api/certs/reload", nil, nil); err != nil {
			return err
		}
		fmt.Println("certs reloaded")
		return nil
	},
}

func init() {
	certCmd.AddCommand(certReloadCmd)
	rootCmd.AddCommand(statsCmd, certCmd)
}
