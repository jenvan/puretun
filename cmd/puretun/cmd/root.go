package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var (
	Version   = "dev"
	BuildTime = "unknown"
)

var rootCmd = &cobra.Command{
	Use:   "puretun",
	Short: "PureTun - 零客户端 SSH 内网穿透服务",
}

var defaultConfig []byte

func Execute(template []byte) error {
	defaultConfig = template
	return rootCmd.Execute()
}

func init() {
	rootCmd.AddCommand(serveCmd)
	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(userCmd)
	rootCmd.AddCommand(mappingCmd)
	rootCmd.AddCommand(connectionCmd)
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "输出版本信息",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("puretun %s (built %s)\n", Version, BuildTime)
	},
}
