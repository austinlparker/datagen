package cli

import (
	"log/slog"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/austin/datagen/internal/daemon"
	"github.com/austin/datagen/internal/emit"
)

func newDaemonCmd() *cobra.Command {
	cfg := daemon.Config{Emit: emit.DefaultConfig(), Version: Version}
	var metricInterval time.Duration

	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Run the headless generation daemon + control API",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg.Emit.MetricInterval = metricInterval
			log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
			return daemon.Run(cfg, log)
		},
	}

	f := cmd.Flags()
	f.StringVar(&cfg.Listen, "listen", "127.0.0.1:7777", "control API listen address")
	f.StringVar(&cfg.Emit.Endpoint, "endpoint", cfg.Emit.Endpoint, "OTLP endpoint (host:port, no scheme)")
	f.StringVar(&cfg.Emit.Protocol, "protocol", cfg.Emit.Protocol, "OTLP protocol: http")
	f.BoolVar(&cfg.Emit.Insecure, "insecure", cfg.Emit.Insecure, "plaintext OTLP (local shepherd)")
	f.StringVar(&cfg.Emit.APIKey, "api-key", os.Getenv("HONEYCOMB_API_KEY"), "Honeycomb ingest key (x-honeycomb-team); defaults to $HONEYCOMB_API_KEY")
	f.StringVar(&cfg.Emit.MetricDataset, "metric-dataset", cfg.Emit.MetricDataset, "x-honeycomb-dataset for metrics")
	f.StringVar(&cfg.Emit.Dataset, "dataset", "", "Classic-mode dataset for traces/logs (env mode routes by service.name)")
	f.StringVar(&cfg.Emit.Environment, "environment", cfg.Emit.Environment, "deployment.environment.name on all telemetry")
	f.StringVar(&cfg.Emit.Namespace, "namespace", cfg.Emit.Namespace, "service.namespace on all telemetry")
	f.StringVar(&cfg.Emit.KeyModeOverride, "key-mode", "", "override key mode: classic|environments (default: auto-detect by key length)")
	f.Uint64Var(&cfg.Seed, "seed", 1, "RNG seed for reproducible data")
	f.StringSliceVar(&cfg.Autostart, "autostart", nil, "scenarios to start immediately (comma-separated)")
	f.DurationVar(&metricInterval, "metric-interval", 10*time.Second, "metric export interval")

	return cmd
}
