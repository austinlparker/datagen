package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/austin/datagen/internal/apitypes"
	"github.com/austin/datagen/internal/client"
)

// parseParams turns repeated "key=value" flags into a scenario params map.
func parseParams(pairs []string) (map[string]float64, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	m := make(map[string]float64, len(pairs))
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok {
			return nil, fmt.Errorf("invalid --param %q (want key=value)", p)
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return nil, fmt.Errorf("invalid --param %q: %v", p, err)
		}
		m[strings.TrimSpace(k)] = f
	}
	return m, nil
}

func newCtlCmd() *cobra.Command {
	var addr string
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "ctl",
		Short: "Control a running daemon (curl-equivalent CLI)",
	}
	cmd.PersistentFlags().StringVar(&addr, "addr", "127.0.0.1:7777", "daemon control API address")
	cmd.PersistentFlags().BoolVar(&jsonOut, "json", false, "emit raw JSON")

	newClient := func() *client.Client { return client.New(addr) }
	pr := func(v any) error {
		if jsonOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(v)
		}
		return nil // non-JSON rendering handled per-command
	}

	// status
	cmd.AddCommand(&cobra.Command{
		Use: "status", Short: "Show daemon status",
		RunE: func(_ *cobra.Command, _ []string) error {
			s, err := newClient().Status()
			if err != nil {
				return err
			}
			if jsonOut {
				return pr(s)
			}
			fmt.Printf("datagen %s | up %.0fs | OTLP %s/%s | key=%s | metrics=%s | active=%d\n",
				s.Version, s.UptimeSeconds, s.Endpoint, s.Protocol, s.KeyMode, s.MetricDataset, s.ActiveCount)
			return nil
		},
	})

	// scenarios
	cmd.AddCommand(&cobra.Command{
		Use: "scenarios", Short: "List scenarios", Aliases: []string{"ls"},
		RunE: func(_ *cobra.Command, _ []string) error {
			list, err := newClient().Scenarios()
			if err != nil {
				return err
			}
			if jsonOut {
				return pr(list)
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tRUNNING\tRPS\tSAMPLING\tERR×\tDESCRIPTION")
			for _, s := range list {
				fmt.Fprintf(tw, "%s\t%v\t%.0f\t%.2f\t%.1f\t%s\n",
					s.Name, s.Running, s.Knobs.RPS, s.Knobs.SamplingRate, s.Knobs.ErrorIntensity, s.Description)
			}
			return tw.Flush()
		},
	})

	// start
	startCmd := &cobra.Command{
		Use: "start <scenario>", Short: "Start a scenario", Args: cobra.ExactArgs(1),
	}
	var sRPS, sSampling, sError float64
	var sDiurnal bool
	var sParams []string
	startCmd.Flags().Float64Var(&sRPS, "rps", 5, "baseline requests/sec")
	startCmd.Flags().Float64Var(&sSampling, "sampling", 1.0, "head sampling rate 0..1")
	startCmd.Flags().Float64Var(&sError, "error", 1.0, "error intensity multiplier")
	startCmd.Flags().BoolVar(&sDiurnal, "diurnal", true, "apply time-of-day traffic curve")
	startCmd.Flags().StringArrayVar(&sParams, "param", nil, "scenario param key=value (repeatable), e.g. width=2000")
	startCmd.RunE = func(_ *cobra.Command, args []string) error {
		params, err := parseParams(sParams)
		if err != nil {
			return err
		}
		k := apitypes.Knobs{RPS: sRPS, SamplingRate: sSampling, ErrorIntensity: sError, Diurnal: sDiurnal, Params: params}
		info, err := newClient().Start(args[0], &k)
		if err != nil {
			return err
		}
		if jsonOut {
			return pr(info)
		}
		fmt.Printf("started %s (rps=%.0f sampling=%.2f err×=%.1f diurnal=%v)\n",
			info.Name, info.Knobs.RPS, info.Knobs.SamplingRate, info.Knobs.ErrorIntensity, info.Knobs.Diurnal)
		return nil
	}
	cmd.AddCommand(startCmd)

	// stop
	cmd.AddCommand(&cobra.Command{
		Use: "stop <scenario>", Short: "Stop a scenario", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			info, err := newClient().Stop(args[0])
			if err != nil {
				return err
			}
			if jsonOut {
				return pr(info)
			}
			fmt.Printf("stopped %s\n", info.Name)
			return nil
		},
	})

	// knobs
	knobsCmd := &cobra.Command{
		Use: "knobs <scenario>", Short: "Adjust a running scenario's knobs", Args: cobra.ExactArgs(1),
	}
	var kRPS, kSampling, kError float64
	var kDiurnal bool
	var kParams []string
	knobsCmd.Flags().Float64Var(&kRPS, "rps", 0, "baseline requests/sec")
	knobsCmd.Flags().Float64Var(&kSampling, "sampling", 0, "head sampling rate 0..1")
	knobsCmd.Flags().Float64Var(&kError, "error", 0, "error intensity multiplier")
	knobsCmd.Flags().BoolVar(&kDiurnal, "diurnal", true, "apply time-of-day traffic curve")
	knobsCmd.Flags().StringArrayVar(&kParams, "param", nil, "scenario param key=value (repeatable), e.g. width=2000")
	knobsCmd.RunE = func(c *cobra.Command, args []string) error {
		var p apitypes.KnobsPatch
		if c.Flags().Changed("rps") {
			p.RPS = &kRPS
		}
		if c.Flags().Changed("sampling") {
			p.SamplingRate = &kSampling
		}
		if c.Flags().Changed("error") {
			p.ErrorIntensity = &kError
		}
		if c.Flags().Changed("diurnal") {
			p.Diurnal = &kDiurnal
		}
		params, err := parseParams(kParams)
		if err != nil {
			return err
		}
		p.Params = params
		k, err := newClient().SetKnobs(args[0], p)
		if err != nil {
			return err
		}
		if jsonOut {
			return pr(k)
		}
		fmt.Printf("%s knobs: rps=%.0f sampling=%.2f err×=%.1f diurnal=%v\n",
			args[0], k.RPS, k.SamplingRate, k.ErrorIntensity, k.Diurnal)
		return nil
	}
	cmd.AddCommand(knobsCmd)

	// stats
	cmd.AddCommand(&cobra.Command{
		Use: "stats", Short: "Show current stats",
		RunE: func(_ *cobra.Command, _ []string) error {
			s, err := newClient().Stats()
			if err != nil {
				return err
			}
			if jsonOut {
				return pr(s)
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
			fmt.Fprintln(tw, "SCENARIO\tRPS\tTRACES\tSPANS\tLOGS\tMETRICS\tERR%\tP50ms\tP99ms\tDROPPED")
			for _, sc := range s.Scenarios {
				fmt.Fprintf(tw, "%s\t%.1f\t%d\t%d\t%d\t%d\t%.1f\t%.0f\t%.0f\t%d\n",
					sc.Name, sc.CurrentRPS, sc.TracesEmitted, sc.SpansEmitted, sc.LogsEmitted,
					sc.MetricsEmitted, sc.ErrorRate*100, sc.P50Ms, sc.P99Ms, sc.TracesDropped)
			}
			t := s.Totals
			fmt.Fprintf(tw, "%s\t%.1f\t%d\t%d\t%d\t%d\t%.1f\t-\t-\t%d\n",
				"TOTAL", t.CurrentRPS, t.TracesEmitted, t.SpansEmitted, t.LogsEmitted, t.MetricsEmitted, t.ErrorRate*100, t.TracesDropped)
			return tw.Flush()
		},
	})

	// shutdown
	cmd.AddCommand(&cobra.Command{
		Use: "shutdown", Short: "Stop the daemon",
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := newClient().Shutdown(); err != nil {
				return err
			}
			fmt.Println("daemon shutting down")
			return nil
		},
	})

	// faults
	cmd.AddCommand(&cobra.Command{
		Use: "faults", Short: "List faults",
		RunE: func(_ *cobra.Command, _ []string) error {
			list, err := newClient().Faults()
			if err != nil {
				return err
			}
			if jsonOut {
				return pr(list)
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tENABLED\tINTENSITY\tDESCRIPTION")
			for _, f := range list {
				fmt.Fprintf(tw, "%s\t%v\t%.2f\t%s\n", f.Name, f.Enabled, f.Intensity, f.Description)
			}
			return tw.Flush()
		},
	})

	// fault set
	faultCmd := &cobra.Command{
		Use: "fault <name>", Short: "Toggle/tune a fault", Args: cobra.ExactArgs(1),
	}
	var fOn, fOff bool
	var fIntensity float64
	faultCmd.Flags().BoolVar(&fOn, "on", false, "enable the fault")
	faultCmd.Flags().BoolVar(&fOff, "off", false, "disable the fault")
	faultCmd.Flags().Float64Var(&fIntensity, "intensity", 0, "set intensity")
	faultCmd.RunE = func(c *cobra.Command, args []string) error {
		var req apitypes.SetFaultRequest
		if fOn {
			on := true
			req.Enabled = &on
		}
		if fOff {
			off := false
			req.Enabled = &off
		}
		if c.Flags().Changed("intensity") {
			req.Intensity = &fIntensity
		}
		f, err := newClient().SetFault(args[0], req)
		if err != nil {
			return err
		}
		if jsonOut {
			return pr(f)
		}
		fmt.Printf("%s enabled=%v intensity=%.2f\n", f.Name, f.Enabled, f.Intensity)
		return nil
	}
	cmd.AddCommand(faultCmd)

	return cmd
}
