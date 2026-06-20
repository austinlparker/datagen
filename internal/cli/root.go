// Package cli wires the cobra command tree. Running `datagen` with no
// subcommand opens the control TUI (auto-starting a daemon if none is running);
// `datagen mcp` drives the same daemon from an AI agent; `datagen daemon` and
// `datagen ctl` are the explicit headless/scripting entry points.
package cli

import (
	"github.com/spf13/cobra"

	"github.com/austin/datagen/internal/tui"
)

// Version is the build version reported by the daemon and --version.
const Version = "0.1.0"

// NewRoot builds the root command. The root itself launches the TUI.
func NewRoot() *cobra.Command {
	var addr string
	var noSpawn bool

	root := &cobra.Command{
		Use:   "datagen",
		Short: "Realistic OpenTelemetry data generator for Honeycomb",
		Long: "datagen generates realistic OTLP traces, metrics, and logs for scenarios\n" +
			"(n-tier web app, GenAI agent) and ships them to a local Honeycomb instance.\n\n" +
			"Run `datagen` with no subcommand to open the control TUI; it auto-starts a\n" +
			"background daemon if one isn't already running. `datagen mcp` drives that same\n" +
			"daemon from an AI agent, so the TUI and the agent control one shared engine.",
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := ensureDaemon(addr, !noSpawn); err != nil {
				return err
			}
			return tui.Run(addr)
		},
	}
	root.Flags().StringVar(&addr, "addr", "127.0.0.1:7777", "daemon control API address")
	root.Flags().BoolVar(&noSpawn, "no-spawn", false, "do not auto-start a daemon if none is running")

	root.AddCommand(newDaemonCmd())
	root.AddCommand(newCtlCmd())
	root.AddCommand(newMCPCmd())
	return root
}
