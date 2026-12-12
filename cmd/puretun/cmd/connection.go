package cmd

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var connectionCmd = &cobra.Command{
	Use:   "connection",
	Short: "在线连接管理",
}

type connectionItem struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	RemoteAddr string `json:"remote_addr"`
	StartedAt  string `json:"started_at"`
	ExpiresAt  string `json:"expires_at"`
	Bindings   []struct {
		ID          string `json:"id"`
		MappingID   string `json:"mapping_id"`
		Type        string `json:"type"`
		Protocol    string `json:"protocol"`
		Subdomain   string `json:"subdomain"`
		Port        int    `json:"port"`
		LogicalPort int    `json:"logical_port"`
		Enabled     bool   `json:"enabled"`
		BytesIn     int64  `json:"bytes_in"`
		BytesOut    int64  `json:"bytes_out"`
	} `json:"bindings"`
}

var connectionListCmd = &cobra.Command{
	Use:   "list",
	Short: "列出在线连接",
	RunE: func(cmd *cobra.Command, args []string) error {
		var sessions []connectionItem
		if err := adminClient().Get("/api/connections", &sessions); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tUSERNAME\tREMOTE\tSTARTED\tEXPIRES\tBINDINGS")
		for _, s := range sessions {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\n",
				s.ID, s.Username, s.RemoteAddr, s.StartedAt, s.ExpiresAt, len(s.Bindings))
		}
		return tw.Flush()
	},
}

var connectionShowCmd = &cobra.Command{
	Use:   "show <id>",
	Short: "查看连接详情",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var s connectionItem
		if err := adminClient().Get("/api/connections/"+args[0], &s); err != nil {
			return err
		}
		fmt.Printf("ID: %s\nUsername: %s\nRemote: %s\nStarted: %s\nExpires: %s\n",
			s.ID, s.Username, s.RemoteAddr, s.StartedAt, s.ExpiresAt)
		for _, b := range s.Bindings {
			fmt.Printf("  - id=%s type=%s protocol=%s mapping=%s subdomain=%s port=%d logical=%d enabled=%v in=%d out=%d\n",
				b.ID, b.Type, b.Protocol, b.MappingID, b.Subdomain, b.Port, b.LogicalPort, b.Enabled, b.BytesIn, b.BytesOut)
		}
		return nil
	},
}

var connectionKickCmd = &cobra.Command{
	Use:   "kick <id>",
	Short: "强制断开连接",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Delete("/api/connections/"+args[0], nil)
	},
}

var connectionExtendCmd = &cobra.Command{
	Use:   "extend <id> <duration>",
	Short: "延长连接剩余时长",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Post("/api/connections/"+args[0]+"/extend",
			map[string]string{"Delta": args[1]}, nil)
	},
}

var connectionShrinkCmd = &cobra.Command{
	Use:   "shrink <id> <duration>",
	Short: "缩短连接剩余时长",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Post("/api/connections/"+args[0]+"/reduce",
			map[string]string{"Delta": args[1]}, nil)
	},
}

func init() {
	connectionCmd.AddCommand(connectionListCmd, connectionShowCmd, connectionKickCmd,
		connectionExtendCmd, connectionShrinkCmd)
}
