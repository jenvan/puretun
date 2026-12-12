package cmd

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
)

var setupTokenCmd = &cobra.Command{
	Use:   "setup-token",
	Short: "签发一次性管理员初始化令牌（仅未完成初始化的实例）",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		var out struct {
			Token     string    `json:"token"`
			ExpiresAt time.Time `json:"expires_at"`
		}
		if err := adminClient().Post("/api/setup/token", nil, &out); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "初始化令牌: %s\n有效期至: %s\n", out.Token, out.ExpiresAt.Local().Format(time.RFC3339))
		return nil
	},
}

func init() { rootCmd.AddCommand(setupTokenCmd) }
