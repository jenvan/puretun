package cmd

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jenvan/puretun/internal/admin"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/util"
	"github.com/spf13/cobra"
)

var (
	adminSocket string
	acctNote    string
	acctDur     string
	acctSubdom  string
	acctExpiry  string
	acctNewPass string
)

func adminClient() *admin.Client { return admin.NewClient(adminSocket) }

// TokenHash 计算存储 hash（sha256 hex）。
func TokenHash(plain string) string {
	h := sha256.Sum256([]byte(plain))
	return fmt.Sprintf("%x", h)
}

var accountCmd = &cobra.Command{
	Use:   "account",
	Short: "账号管理",
}

var accountListCmd = &cobra.Command{
	Use:   "list",
	Short: "列出所有账号",
	RunE: func(cmd *cobra.Command, args []string) error {
		var accounts []config.AccountEntry
		if err := adminClient().Get("/api/accounts", &accounts); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ACCOUNT\tDURATION\tEXPIRY\tFIXED_SUB\tALLOWED_PORTS\tNOTE")
		for _, a := range accounts {
			ports := "-"
			if len(a.AllowedPorts) > 0 {
				ss := make([]string, len(a.AllowedPorts))
				for i, p := range a.AllowedPorts {
					ss[i] = strconv.Itoa(p)
				}
				ports = strings.Join(ss, ",")
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
				a.Account, a.Duration, a.Expiry, a.FixedSubdomain, ports, a.Note)
		}
		return tw.Flush()
	},
}

var accountAddCmd = &cobra.Command{
	Use:   "add <account>",
	Short: "新增或覆盖账号（同名则重置密码），打印明文密码（仅一次）",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		plain, err := generateToken()
		if err != nil {
			return err
		}
		dur, err := parseTokenDuration(acctDur)
		if err != nil {
			return err
		}
		expiry, err := parseTokenDuration(acctExpiry)
		if err != nil {
			return fmt.Errorf("invalid expiry: %w", err)
		}
		a := config.AccountEntry{
			Account:        args[0],
			ValueHash:      TokenHash(plain),
			Note:           acctNote,
			Duration:       dur,
			FixedSubdomain: acctSubdom,
			Expiry:         expiry,
			CreatedAt:      time.Now(),
		}
		if err := adminClient().Post("/api/accounts", a, nil); err != nil {
			return err
		}
		fmt.Printf("Account:  %s\nPassword: %s\n（密码仅显示一次，请立即保存）\n", args[0], plain)
		return nil
	},
}

var accountRevokeCmd = &cobra.Command{
	Use:   "revoke <account>",
	Short: "删除账号",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Delete("/api/accounts/"+args[0], nil)
	},
}

var accountSetDurationCmd = &cobra.Command{
	Use:   "set-duration <account> <duration|0>",
	Short: "设置账号时长",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Patch("/api/accounts/"+args[0],
			map[string]any{"duration": args[1]}, nil)
	},
}

var accountSetSubdomainCmd = &cobra.Command{
	Use:   "set-subdomain <account> <subdomain>",
	Short: "设置账号固定子域",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Patch("/api/accounts/"+args[0],
			map[string]any{"fixed_subdomain": args[1]}, nil)
	},
}

var accountSetPortCmd = &cobra.Command{
	Use:   "set-port <account> [port...]",
	Short: "设置账号允许的 TCP 端口列表（不传则清空，允许全局池随机）",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var ports []int
		for _, s := range args[1:] {
			p, err := strconv.Atoi(s)
			if err != nil || p < 0 || p > 65535 {
				return fmt.Errorf("无效端口: %s", s)
			}
			if p > 0 { // 0 表示清空列表
				ports = append(ports, p)
			}
		}
		return adminClient().Patch("/api/accounts/"+args[0],
			map[string]any{"allowed_ports": ports}, nil)
	},
}

var accountSetExpiryCmd = &cobra.Command{
	Use:   "set-expiry <account> <duration|0>",
	Short: "设置账号有效期（0 表示永不过期）",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Patch("/api/accounts/"+args[0],
			map[string]any{"expiry": args[1]}, nil)
	},
}

var accountSetPasswordCmd = &cobra.Command{
	Use:   "set-password <account>",
	Short: "重置账号密码（--password 指定明文，未指定则自动生成并打印一次）",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		plain := acctNewPass
		if plain == "" {
			var err error
			plain, err = generateToken()
			if err != nil {
				return err
			}
		}
		if err := adminClient().Patch("/api/accounts/"+args[0],
			map[string]any{"value_hash": TokenHash(plain)}, nil); err != nil {
			return err
		}
		fmt.Printf("Account:  %s\nPassword: %s\n（密码仅显示一次，请立即保存）\n", args[0], plain)
		return nil
	},
}

func generateToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// parseTokenDuration 兜底 "d"/"D"（天）→ "h"，兼容 Go 1.25+ 收紧 ParseDuration 后不再识别 "d" 单位的行为。
func parseTokenDuration(s string) (time.Duration, error) {
	return util.ParseDuration(s)
}

func init() {
	rootCmd.PersistentFlags().StringVar(&adminSocket, "socket",
		"/tmp/puretun.sock", "admin Unix socket 路径")
	accountAddCmd.Flags().StringVar(&acctNote, "note", "", "备注")
	accountAddCmd.Flags().StringVar(&acctDur, "duration", "0", "时长，0 表示不过期")
	accountAddCmd.Flags().StringVar(&acctSubdom, "subdomain", "", "固定子域")
	accountAddCmd.Flags().StringVar(&acctExpiry, "expiry", "0", "有效期，0 表示永不过期")
	accountSetPasswordCmd.Flags().StringVar(&acctNewPass, "password", "", "新密码明文（空则自动生成）")

	accountCmd.AddCommand(accountListCmd, accountAddCmd, accountRevokeCmd,
		accountSetDurationCmd, accountSetSubdomainCmd, accountSetPortCmd, accountSetExpiryCmd,
		accountSetPasswordCmd)
}
