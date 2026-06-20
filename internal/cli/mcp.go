package cli

import (
	"github.com/spf13/cobra"

	"github.com/austin/datagen/internal/mcpserver"
)

func newMCPCmd() *cobra.Command {
	var addr string
	var noSpawn bool
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "MCP stdio server: drive the daemon as tools from an AI agent",
		Long:  "mcp runs a Model Context Protocol server over stdio that proxies tool\ncalls to the daemon's control API, letting an AI agent (e.g. Claude Code)\nstart and stop scenarios, tune knobs, inject faults, and read stats.\n\nA background daemon is auto-started if one isn't already running, so this\nworks with no prior setup; it shares the same daemon as a running TUI.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := ensureDaemon(addr, !noSpawn); err != nil {
				return err
			}
			return mcpserver.Serve(cmd.Context(), addr)
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:7777", "daemon control API address")
	cmd.Flags().BoolVar(&noSpawn, "no-spawn", false, "do not auto-start a daemon if none is running")
	return cmd
}
