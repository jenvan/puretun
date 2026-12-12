package cmd

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jenvan/puretun/internal/admin"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/util"
	"github.com/spf13/cobra"
)

var (
	adminSocket   string
	acctNote      string
	acctDur       string
	acctExpiry    string
	acctPassStdin bool

	acctMaxConns    int
	acctMaxMaps     int
	acctAllowTCP    bool
	acctAllowEgress bool

	keyName string
	keyFile string
)

func adminClient() *admin.Client { return admin.NewClient(adminSocket) }

var userCmd = &cobra.Command{
	Use:   "user",
	Short: "用户管理",
}

var userListCmd = &cobra.Command{
	Use:   "list",
	Short: "列出所有用户",
	RunE: func(cmd *cobra.Command, args []string) error {
		var users []model.User
		if err := adminClient().Get("/api/users", &users); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "USERNAME\tDURATION\tEXPIRY\tALLOWED_PORTS\tMAX_CONN\tMAX_MAP\tALLOW_TCP\tALLOW_EGRESS\tROLE\tNOTE")
		for _, a := range users {
			ports := "-"
			if len(a.AllowedPorts) > 0 {
				ss := make([]string, len(a.AllowedPorts))
				for i, p := range a.AllowedPorts {
					ss[i] = strconv.Itoa(p)
				}
				ports = strings.Join(ss, ",")
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				a.Username, a.Duration, a.Expiry, ports, quota(a.MaxConnections), quota(a.MaxMappings),
				boolQuota(a.AllowTCP), boolQuota(a.AllowEgress), a.Role, a.Note)
		}
		return tw.Flush()
	},
}

func quota(v *int) string {
	if v == nil {
		return "default"
	}
	return strconv.Itoa(*v)
}

func boolQuota(v *bool) string {
	if v == nil {
		return "default"
	}
	if *v {
		return "yes"
	}
	return "no"
}

var userAddCmd = &cobra.Command{
	Use:   "add <username>",
	Short: "新增或覆盖用户（同名则重置密码），打印明文密码（仅一次）",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		plain, err := generatePassword()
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
		u := model.User{
			Username: args[0],
			Note:     acctNote,
			Duration: dur,
			Expiry:   expiry,
		}
		if cmd.Flags().Changed("max-connections") {
			u.MaxConnections = &acctMaxConns
		}
		if cmd.Flags().Changed("max-mappings") {
			u.MaxMappings = &acctMaxMaps
		}
		if cmd.Flags().Changed("allow-tcp") {
			u.AllowTCP = &acctAllowTCP
		}
		if cmd.Flags().Changed("allow-egress") {
			u.AllowEgress = &acctAllowEgress
		}
		if err := adminClient().Post("/api/users", struct {
			model.User
			Password      string
			InheritExpiry bool
		}{u, plain, !cmd.Flags().Changed("expiry")}, nil); err != nil {
			return err
		}
		fmt.Printf("Username: %s\nPassword: %s\n（密码仅显示一次，请立即保存）\n", args[0], plain)
		return nil
	},
}

var userRevokeCmd = &cobra.Command{
	Use:   "revoke <username>",
	Short: "删除用户并关闭其在线的全部连接",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Delete("/api/users/"+args[0], nil)
	},
}

var userSetDurationCmd = &cobra.Command{
	Use:   "set-duration <username> <duration|0>",
	Short: "设置用户新连接时长（0 表示使用全局默认）",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Patch("/api/users/"+args[0], map[string]any{"duration": args[1]}, nil)
	},
}

var userSetPortCmd = &cobra.Command{
	Use:   "set-port <username> [port...]",
	Short: "设置用户允许的公网 TCP 端口（不传则清空）",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ports := []int{}
		for _, s := range args[1:] {
			p, err := strconv.Atoi(s)
			if err != nil || p < 0 || p > 65535 {
				return fmt.Errorf("无效端口: %s", s)
			}
			if p > 0 {
				ports = append(ports, p)
			}
		}
		return adminClient().Patch("/api/users/"+args[0], map[string]any{"allowed_ports": ports}, nil)
	},
}

var userSetExpiryCmd = &cobra.Command{
	Use:   "set-expiry <username> <duration|0>",
	Short: "设置用户有效期（0 表示永不过期）",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Patch("/api/users/"+args[0], map[string]any{"expiry": args[1]}, nil)
	},
}

var userSetQuotaCmd = &cobra.Command{
	Use:   "set-quota <username> [--max-connections N] [--max-mappings N] [--allow-tcp=bool] [--allow-egress=bool] [--reset]",
	Short: "设置用户配额；--reset 回退到全局默认值",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		patch := map[string]any{}
		if cmd.Flags().Changed("max-connections") {
			patch["max_connections"] = acctMaxConns
		}
		if cmd.Flags().Changed("max-mappings") {
			patch["max_mappings"] = acctMaxMaps
		}
		if cmd.Flags().Changed("allow-tcp") {
			patch["allow_tcp"] = acctAllowTCP
		}
		if cmd.Flags().Changed("allow-egress") {
			patch["allow_egress"] = acctAllowEgress
		}
		if reset, _ := cmd.Flags().GetBool("reset"); reset {
			patch["reset_quotas"] = true
		}
		if len(patch) == 0 {
			return fmt.Errorf("至少指定一个配额参数或 --reset")
		}
		return adminClient().Patch("/api/users/"+args[0], patch, nil)
	},
}

var userSetPasswordCmd = &cobra.Command{
	Use:   "set-password <username>",
	Short: "重置用户密码（默认生成并输出一次，或从标准输入读取）",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var plain string
		if acctPassStdin {
			raw, err := readBounded(cmd.InOrStdin(), 1026)
			if err != nil {
				return err
			}
			defer clear(raw)
			plain = strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
		} else {
			var err error
			plain, err = generatePassword()
			if err != nil {
				return err
			}
		}
		if err := adminClient().Patch("/api/users/"+args[0], map[string]any{"password": plain}, nil); err != nil {
			return err
		}
		if acctPassStdin {
			fmt.Fprintln(cmd.OutOrStdout(), "密码已重置。")
		} else {
			fmt.Fprintf(cmd.OutOrStdout(), "Username: %s\nPassword: %s\n（密码仅显示一次，请立即保存）\n", args[0], plain)
		}
		return nil
	},
}

var userResetTOTPCmd = &cobra.Command{
	Use:   "reset-totp <username>",
	Short: "本机救援：清除用户的 TOTP 与恢复码",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := adminClient().Post("/api/users/"+args[0]+"/totp/reset", nil, nil); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "已清除 %s 的两步验证配置。\n", args[0])
		return nil
	},
}

var userKeyCmd = &cobra.Command{
	Use:   "key",
	Short: "用户 SSH 公钥管理",
}

var userKeyListCmd = &cobra.Command{
	Use:   "list <username>",
	Short: "列出用户的具名公钥",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var keys []model.SSHKey
		if err := adminClient().Get("/api/users/"+args[0]+"/keys", &keys); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tALGORITHM\tFINGERPRINT\tENABLED\tCREATED")
		for _, k := range keys {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%v\t%s\n", k.Name, k.Algorithm, k.Fingerprint, k.Enabled, k.CreatedAt.Format(time.RFC3339))
		}
		return tw.Flush()
	},
}

var userKeyAddCmd = &cobra.Command{
	Use:   "add <username> --name <name> [--key-file <path>]",
	Short: "登记一把具名公钥；--key-file 省略时从标准输入读取 authorized_keys 行",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if keyName == "" {
			return fmt.Errorf("--name 必填")
		}
		var raw []byte
		var err error
		if keyFile != "" && keyFile != "-" {
			raw, err = os.ReadFile(keyFile)
		} else {
			raw, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), 64<<10))
		}
		if err != nil {
			return err
		}
		var key model.SSHKey
		if err := adminClient().Post("/api/users/"+args[0]+"/keys", map[string]string{
			"name": keyName, "public_key": strings.TrimSpace(string(raw)),
		}, &key); err != nil {
			return err
		}
		fmt.Printf("Key: %s\nFingerprint: %s\n", key.Name, key.Fingerprint)
		return nil
	},
}

var userKeyRemoveCmd = &cobra.Command{
	Use:   "remove <username> <name>",
	Short: "删除用户的一把具名公钥",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Delete("/api/users/"+args[0]+"/keys/"+args[1], nil)
	},
}

func generatePassword() (string, error) {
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
	userAddCmd.Flags().StringVar(&acctNote, "note", "", "备注")
	userAddCmd.Flags().StringVar(&acctDur, "duration", "0", "连接时长，0 表示使用全局默认")
	userAddCmd.Flags().StringVar(&acctExpiry, "expiry", "0", "有效期，0 表示永不过期")
	userAddCmd.Flags().IntVar(&acctMaxConns, "max-connections", 0, "并发连接配额，省略继承全局默认")
	userAddCmd.Flags().IntVar(&acctMaxMaps, "max-mappings", 0, "映射数量配额，省略继承全局默认")
	userAddCmd.Flags().BoolVar(&acctAllowTCP, "allow-tcp", true, "是否允许原生公网 TCP 暴露，省略继承全局默认")
	userAddCmd.Flags().BoolVar(&acctAllowEgress, "allow-egress", false, "是否允许 ssh -D 出站代理")
	userSetQuotaCmd.Flags().IntVar(&acctMaxConns, "max-connections", 0, "并发连接配额")
	userSetQuotaCmd.Flags().IntVar(&acctMaxMaps, "max-mappings", 0, "映射数量配额")
	userSetQuotaCmd.Flags().BoolVar(&acctAllowTCP, "allow-tcp", true, "是否允许原生公网 TCP 暴露")
	userSetQuotaCmd.Flags().BoolVar(&acctAllowEgress, "allow-egress", true, "是否允许 ssh -D 出站代理")
	userSetQuotaCmd.Flags().Bool("reset", false, "清空配额覆盖，回退到全局默认")
	userSetPasswordCmd.Flags().BoolVar(&acctPassStdin, "password-stdin", false, "从标准输入接收新密码")
	userKeyAddCmd.Flags().StringVar(&keyName, "name", "", "公钥名称")
	userKeyAddCmd.Flags().StringVar(&keyFile, "key-file", "-", "authorized_keys 行所在文件，- 表示标准输入")

	userKeyCmd.AddCommand(userKeyListCmd, userKeyAddCmd, userKeyRemoveCmd)
	userCmd.AddCommand(userListCmd, userAddCmd, userRevokeCmd,
		userSetDurationCmd, userSetPortCmd, userSetExpiryCmd, userSetQuotaCmd,
		userSetPasswordCmd, userResetTOTPCmd, userKeyCmd)
}
