package cmd

import (
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/util/ratelimit"
	"github.com/spf13/cobra"
)

var (
	auditLimit  int
	auditActor  string
	auditAction string
	histLimit   int
	histUser    string
)

var auditCmd = &cobra.Command{Use: "audit", Short: "审计日志"}
var auditListCmd = &cobra.Command{
	Use:   "list",
	Short: "列出最近审计记录",
	RunE: func(cmd *cobra.Command, _ []string) error {
		path := fmt.Sprintf("/api/audit?limit=%d", auditLimit)
		if auditActor != "" {
			path += "&actor=" + auditActor
		}
		if auditAction != "" {
			path += "&action=" + auditAction
		}
		var resp struct {
			Audit []model.AuditLog `json:"audit"`
			Total int              `json:"total"`
		}
		if err := adminClient().Get(path, &resp); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "TIME\tACTOR\tACTION\tTARGET\tOUTCOME\tIP")
		for _, a := range resp.Audit {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s:%s\t%s\t%s\n",
				a.At.Local().Format(time.RFC3339), a.Actor, a.Action, a.TargetType, a.TargetID, a.Outcome, a.IP)
		}
		return tw.Flush()
	},
}

var historyCmd = &cobra.Command{Use: "history", Short: "连接历史"}
var historyListCmd = &cobra.Command{
	Use:   "list",
	Short: "列出已结束的连接",
	RunE: func(cmd *cobra.Command, _ []string) error {
		path := fmt.Sprintf("/api/history?limit=%d", histLimit)
		if histUser != "" {
			path += "&username=" + histUser
		}
		var resp struct {
			History []model.ConnectionHistory `json:"history"`
			Total   int                       `json:"total"`
		}
		if err := adminClient().Get(path, &resp); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "USERNAME\tREMOTE\tSTARTED\tENDED\tREASON\tBINDINGS\tIN\tOUT")
		for _, h := range resp.History {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%d\n",
				h.Username, h.RemoteAddr, h.StartedAt.Local().Format(time.RFC3339), h.EndedAt.Local().Format(time.RFC3339),
				h.Reason, h.Bindings, h.BytesIn, h.BytesOut)
		}
		return tw.Flush()
	},
}

var ratelimitCmd = &cobra.Command{Use: "ratelimit", Short: "鉴权频控封禁"}
var ratelimitListCmd = &cobra.Command{
	Use:   "list",
	Short: "列出当前封禁的来源",
	RunE: func(cmd *cobra.Command, _ []string) error {
		var resp struct {
			Bans []ratelimit.Ban `json:"bans"`
		}
		if err := adminClient().Get("/api/ratelimit", &resp); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "IP\tEXPIRES")
		for _, b := range resp.Bans {
			fmt.Fprintf(tw, "%s\t%s\n", b.IP, b.ExpiresAt.Local().Format(time.RFC3339))
		}
		return tw.Flush()
	},
}
var ratelimitUnbanCmd = &cobra.Command{
	Use:   "unban <ip>",
	Short: "解除指定来源的封禁",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := adminClient().Delete("/api/ratelimit/"+args[0], nil); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "已解除 %s 的封禁。\n", args[0])
		return nil
	},
}

var certListCmd = &cobra.Command{
	Use:   "list",
	Short: "列出证书与到期时间",
	RunE: func(cmd *cobra.Command, _ []string) error {
		var resp struct {
			Certs []struct {
				Subject   string    `json:"subject"`
				Issuer    string    `json:"issuer"`
				DNSNames  []string  `json:"dns_names"`
				NotBefore time.Time `json:"not_before"`
				NotAfter  time.Time `json:"not_after"`
			} `json:"certs"`
		}
		if err := adminClient().Get("/api/certs", &resp); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "SUBJECT\tNAMES\tNOT_AFTER")
		for _, c := range resp.Certs {
			fmt.Fprintf(tw, "%s\t%v\t%s\n", c.Subject, c.DNSNames, c.NotAfter.Local().Format(time.RFC3339))
		}
		return tw.Flush()
	},
}

func init() {
	auditListCmd.Flags().IntVar(&auditLimit, "limit", 100, "条数上限")
	auditListCmd.Flags().StringVar(&auditActor, "actor", "", "按操作者过滤")
	auditListCmd.Flags().StringVar(&auditAction, "action", "", "按动作过滤")
	historyListCmd.Flags().IntVar(&histLimit, "limit", 50, "条数上限")
	historyListCmd.Flags().StringVar(&histUser, "username", "", "按用户过滤")
	auditCmd.AddCommand(auditListCmd)
	historyCmd.AddCommand(historyListCmd)
	ratelimitCmd.AddCommand(ratelimitListCmd, ratelimitUnbanCmd)
	certCmd.AddCommand(certListCmd)
	rootCmd.AddCommand(auditCmd, historyCmd, ratelimitCmd)
}
