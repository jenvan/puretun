package cmd

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/service"
	"github.com/spf13/cobra"
)

var (
	mapName        string
	mapProtocol    string
	mapTarget      string
	mapGroup       string
	mapSubdomain   string
	mapTCPMode     string
	mapTCPPort     int
	mapTCPAccess   string
	mapAnonymous   bool
	mapRewriteHost bool
	mapUsername    string
)

var mappingCmd = &cobra.Command{
	Use:   "mapping",
	Short: "持久映射管理",
}

var mappingListCmd = &cobra.Command{
	Use:   "list [username]",
	Short: "列出映射；省略用户名时列出全部",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "/api/mappings"
		if len(args) == 1 {
			path += "?username=" + args[0]
		}
		var list []service.MappingView
		if err := adminClient().Get(path, &list); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tUSER\tPROTOCOL\tNAME\tTARGET\tSUBDOMAIN\tPUBLIC_TCP\tACCESS\tREWRITE\tONLINE\tENABLED\tANON")
		for _, item := range list {
			m := item.Mapping
			public := "-"
			if m.TCPAccess == model.TCPAccessSSH {
				public = "-"
			} else if m.TCPPort != nil {
				public = fmt.Sprintf("fixed:%d", *m.TCPPort)
			} else if m.TCPMode != "" && m.TCPMode != model.TCPModeNone {
				public = m.TCPMode
			}
			online := "no"
			if item.Online {
				online = "yes"
			}
			rewrite := "preserve"
			if m.RewriteHost {
				rewrite = "target"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s:%d\t%s\t%s\t%s\t%s\t%s\t%v\t%v\n",
				m.ID, m.Username, m.Protocol, m.Name, m.TargetHost, m.TargetPort, m.Subdomain, public, m.TCPAccess, rewrite, online, m.Enabled, m.Anonymous)
		}
		return tw.Flush()
	},
}

var mappingAddCmd = &cobra.Command{
	Use:   "add <username> <name>",
	Short: "创建持久映射；HTTP 映射未指定子域时自动生成",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		in := service.MappingInput{
			Username: args[0], Name: args[1], Group: mapGroup, Protocol: mapProtocol,
			Anonymous: mapAnonymous, Subdomain: mapSubdomain, TCPMode: mapTCPMode, TCPPort: mapTCPPort, TCPAccess: mapTCPAccess,
			RewriteHost: mapRewriteHost,
		}
		host, port, err := splitTarget(mapTarget)
		if err != nil {
			return err
		}
		in.TargetHost, in.TargetPort = host, port
		var m model.Mapping
		if err := adminClient().Post("/api/mappings", in, &m); err != nil {
			return err
		}
		printMapping(m)
		return nil
	},
}

var mappingShowCmd = &cobra.Command{
	Use:   "show <id>",
	Short: "查看映射详情与在线状态",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var view service.MappingView
		if err := adminClient().Get("/api/mappings/"+args[0], &view); err != nil {
			return err
		}
		printMapping(view.Mapping)
		fmt.Printf("Online:   %v\n", view.Online)
		return nil
	},
}

var mappingUpdateCmd = &cobra.Command{
	Use:   "update <id>",
	Short: "更新映射；协议或公网端口变化会关闭在线绑定并提示重建命令",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		patch := service.MappingPatch{}
		if cmd.Flags().Changed("name") {
			patch.Name = &mapName
		}
		if cmd.Flags().Changed("group") {
			patch.Group = &mapGroup
		}
		if cmd.Flags().Changed("anonymous") {
			patch.Anonymous = &mapAnonymous
		}
		if cmd.Flags().Changed("target") {
			host, port, err := splitTarget(mapTarget)
			if err != nil {
				return err
			}
			patch.TargetHost, patch.TargetPort = &host, &port
		}
		if cmd.Flags().Changed("protocol") {
			patch.Protocol = &mapProtocol
		}
		if cmd.Flags().Changed("subdomain") {
			patch.Subdomain = &mapSubdomain
		}
		if cmd.Flags().Changed("tcp-mode") {
			patch.TCPMode = &mapTCPMode
		}
		if cmd.Flags().Changed("tcp-port") {
			port := mapTCPPort
			patch.TCPPort = &port
		}
		if cmd.Flags().Changed("tcp-access") {
			patch.TCPAccess = &mapTCPAccess
		}
		if cmd.Flags().Changed("rewrite-host") {
			patch.RewriteHost = &mapRewriteHost
		}
		if cmd.Flags().Changed("enabled") {
			enabled, _ := cmd.Flags().GetBool("enabled")
			patch.Enabled = &enabled
		}
		var result service.MappingUpdate
		if err := adminClient().Patch("/api/mappings/"+args[0], patch, &result); err != nil {
			return err
		}
		printMapping(result.Mapping)
		if result.RestartRequired {
			fmt.Fprintf(os.Stderr, "\n提示：%s\n", result.Reason)
			fmt.Fprintf(os.Stderr, "命令：ssh -T -p <ssh端口> -R %s:0:%s:%d <用户名>@<根域>\n",
				result.Mapping.ID, result.Mapping.TargetHost, result.Mapping.TargetPort)
		}
		return nil
	},
}

var mappingEnableCmd = &cobra.Command{
	Use:   "enable <id>",
	Short: "启用映射（有在线绑定即恢复访问）",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var m model.Mapping
		if err := adminClient().Post("/api/mappings/"+args[0]+"/enable", nil, &m); err != nil {
			return err
		}
		printMapping(m)
		return nil
	},
}

var mappingDisableCmd = &cobra.Command{
	Use:   "disable <id>",
	Short: "停用映射（保留隧道连接与绑定，终止现有业务流）",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var m model.Mapping
		if err := adminClient().Post("/api/mappings/"+args[0]+"/disable", nil, &m); err != nil {
			return err
		}
		printMapping(m)
		return nil
	},
}

var mappingRemoveCmd = &cobra.Command{
	Use:   "remove <id>",
	Short: "删除映射并释放子域/端口预约",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return adminClient().Delete("/api/mappings/"+args[0], nil)
	},
}

var mappingSaveCmd = &cobra.Command{
	Use:   "save <conn-id> <binding-id> --username <username>",
	Short: "把在线临时隧道保存为持久映射",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		if mapUsername == "" {
			return fmt.Errorf("--username 必填")
		}
		in := service.MappingInput{Name: mapName, Group: mapGroup}
		host, port, err := splitTarget(mapTarget)
		if err != nil {
			return err
		}
		in.TargetHost, in.TargetPort = host, port
		var m model.Mapping
		if err := adminClient().Post("/api/mappings/save-temp", map[string]any{
			"username": mapUsername, "binding_id": args[1], "mapping": in,
		}, &m); err != nil {
			return err
		}
		printMapping(m)
		return nil
	},
}

func splitTarget(s string) (string, int, error) {
	if s == "" {
		return "", 0, nil
	}
	host, portStr, err := net.SplitHostPort(s)
	if err != nil {
		return "", 0, fmt.Errorf("目标须为 host:port: %w", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("目标端口无效: %s", portStr)
	}
	return host, port, nil
}

func printMapping(m model.Mapping) {
	public := "-"
	if m.TCPAccess == model.TCPAccessSSH {
		public = "-"
	} else if m.TCPPort != nil {
		public = fmt.Sprintf("fixed:%d", *m.TCPPort)
	} else if m.TCPMode != model.TCPModeNone {
		public = m.TCPMode
	}
	target := "-"
	if m.TargetHost != "" || m.TargetPort != 0 {
		target = fmt.Sprintf("%s:%d", m.TargetHost, m.TargetPort)
	}
	rewrite := "preserve"
	if m.RewriteHost {
		rewrite = "target"
	}
	fmt.Printf("ID:        %s\nUsername:  %s\nName:      %s\nGroup:     %s\nProtocol:  %s\nTarget:    %s\nSubdomain: %s\nPublicTCP: %s\nTCPAccess: %s\nRewrite:   %s\nEnabled:   %v\nAnonymous: %v\nRevision:  %d\n",
		m.ID, m.Username, m.Name, m.Group, m.Protocol, target, m.Subdomain, public, m.TCPAccess, rewrite, m.Enabled, m.Anonymous, m.Revision)
}

func init() {
	mappingAddCmd.Flags().StringVar(&mapProtocol, "protocol", "http", "协议：http|tcp|ssh|vnc|rdp")
	mappingAddCmd.Flags().StringVar(&mapTarget, "target", "", "声明的客户端内网目标 host:port")
	mappingAddCmd.Flags().StringVar(&mapGroup, "group", "", "分组")
	mappingAddCmd.Flags().StringVar(&mapSubdomain, "subdomain", "", "HTTP 固定子域，省略自动生成")
	mappingAddCmd.Flags().StringVar(&mapTCPMode, "tcp-mode", "", "公网 TCP：none|auto|fixed")
	mappingAddCmd.Flags().IntVar(&mapTCPPort, "tcp-port", 0, "固定公网端口（tcp-mode=fixed）")
	mappingAddCmd.Flags().StringVar(&mapTCPAccess, "tcp-access", "direct", "TCP 访问方式：direct 公网直连|ssh 仅 SSH 本地转发")
	mappingAddCmd.Flags().BoolVar(&mapAnonymous, "anonymous", false, "HTTP 允许匿名访问")
	mappingAddCmd.Flags().BoolVar(&mapRewriteHost, "rewrite-host", false, "转发到目标时使用目标主机:端口作为 Host 和 Origin")

	mappingUpdateCmd.Flags().StringVar(&mapName, "name", "", "映射名称")
	mappingUpdateCmd.Flags().StringVar(&mapGroup, "group", "", "分组")
	mappingUpdateCmd.Flags().StringVar(&mapTarget, "target", "", "声明的客户端内网目标 host:port")
	mappingUpdateCmd.Flags().StringVar(&mapProtocol, "protocol", "", "协议：http|tcp|ssh|vnc|rdp")
	mappingUpdateCmd.Flags().StringVar(&mapSubdomain, "subdomain", "", "HTTP 固定子域")
	mappingUpdateCmd.Flags().StringVar(&mapTCPMode, "tcp-mode", "", "公网 TCP：none|auto|fixed")
	mappingUpdateCmd.Flags().IntVar(&mapTCPPort, "tcp-port", 0, "固定公网端口，0 表示取消预约")
	mappingUpdateCmd.Flags().StringVar(&mapTCPAccess, "tcp-access", "", "TCP 访问方式：direct 公网直连|ssh 仅 SSH 本地转发")
	mappingUpdateCmd.Flags().BoolVar(&mapAnonymous, "anonymous", false, "HTTP 允许匿名访问")
	mappingUpdateCmd.Flags().BoolVar(&mapRewriteHost, "rewrite-host", false, "转发到目标时使用目标主机:端口作为 Host 和 Origin")
	mappingUpdateCmd.Flags().Bool("enabled", true, "映射开关")

	mappingSaveCmd.Flags().StringVar(&mapUsername, "username", "", "绑定所属用户")
	mappingSaveCmd.Flags().StringVar(&mapName, "name", "", "保存后的映射名称")
	mappingSaveCmd.Flags().StringVar(&mapTarget, "target", "", "声明的客户端内网目标 host:port")
	mappingSaveCmd.Flags().StringVar(&mapGroup, "group", "", "分组")

	mappingCmd.AddCommand(mappingListCmd, mappingAddCmd, mappingShowCmd, mappingUpdateCmd,
		mappingEnableCmd, mappingDisableCmd, mappingRemoveCmd, mappingSaveCmd)
}
