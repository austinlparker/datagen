// Package apitypes is the shared control-plane contract: the JSON shapes the
// daemon serves and that the ctl CLI, the TUI, and the MCP server all consume.
// One source of truth so every client stays in lockstep.
package apitypes

import "time"

// Knobs are the live-adjustable parameters of a running scenario. Every field is
// safe to change at runtime; the engine picks up the new snapshot on its next
// tick without restarting the scenario.
type Knobs struct {
	// RPS is the baseline target requests/sec. The diurnal curve modulates
	// around this value when Diurnal is true.
	RPS float64 `json:"rps"`
	// SamplingRate is head sampling: the fraction (0..1) of generated traces
	// actually exported. 1.0 = export everything.
	SamplingRate float64 `json:"sampling_rate"`
	// ErrorIntensity scales every scenario's baseline error rates (1.0 =
	// normal, 0 = no injected errors, 3 = three times as many).
	ErrorIntensity float64 `json:"error_intensity"`
	// Diurnal applies the time-of-day traffic curve on top of RPS.
	Diurnal bool `json:"diurnal"`
	// Params carries scenario-specific tunables (e.g. "width" = fan-out size).
	// Absent keys fall back to each scenario's own default.
	Params map[string]float64 `json:"params,omitempty"`
}

// DefaultKnobs returns sane starting values for a freshly started scenario.
func DefaultKnobs() Knobs {
	return Knobs{RPS: 5, SamplingRate: 1.0, ErrorIntensity: 1.0, Diurnal: true}
}

// Param returns the named scenario param, or def if unset.
func (k Knobs) Param(key string, def float64) float64 {
	if k.Params != nil {
		if v, ok := k.Params[key]; ok {
			return v
		}
	}
	return def
}

// KnobsPatch is a partial knob update: only non-nil fields are applied, so a
// caller can nudge one dial (e.g. sampling_rate) without resending the rest.
type KnobsPatch struct {
	RPS            *float64           `json:"rps,omitempty"`
	SamplingRate   *float64           `json:"sampling_rate,omitempty"`
	ErrorIntensity *float64           `json:"error_intensity,omitempty"`
	Diurnal        *bool              `json:"diurnal,omitempty"`
	Params         map[string]float64 `json:"params,omitempty"` // merged key-by-key into existing params
}

// Apply returns a copy of k with the patch's non-nil fields overlaid. Params are
// merged key-by-key (not replaced) into a fresh map so callers never alias.
func (k Knobs) Apply(p KnobsPatch) Knobs {
	if p.RPS != nil {
		k.RPS = *p.RPS
	}
	if p.SamplingRate != nil {
		k.SamplingRate = *p.SamplingRate
	}
	if p.ErrorIntensity != nil {
		k.ErrorIntensity = *p.ErrorIntensity
	}
	if p.Diurnal != nil {
		k.Diurnal = *p.Diurnal
	}
	if len(p.Params) > 0 {
		merged := make(map[string]float64, len(k.Params)+len(p.Params))
		for key, v := range k.Params {
			merged[key] = v
		}
		for key, v := range p.Params {
			merged[key] = v
		}
		k.Params = merged
	}
	return k
}

// ScenarioInfo describes one scenario and its current state.
type ScenarioInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Running     bool   `json:"running"`
	Knobs       Knobs  `json:"knobs"`
}

// Fault is a named, live-toggleable failure mode. Intensity is a 0..N dial whose
// meaning is fault-specific (probability, added latency multiplier, ramp rate).
type Fault struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Enabled     bool    `json:"enabled"`
	Intensity   float64 `json:"intensity"`
}

// SetFaultRequest toggles or tunes a fault.
type SetFaultRequest struct {
	Enabled   *bool    `json:"enabled,omitempty"`
	Intensity *float64 `json:"intensity,omitempty"`
}

// StartRequest optionally overrides the default knobs when starting a scenario.
type StartRequest struct {
	Knobs *Knobs `json:"knobs,omitempty"`
}

// ScenarioStats is a rolling snapshot of one scenario's output.
type ScenarioStats struct {
	Name           string  `json:"name"`
	Running        bool    `json:"running"`
	TracesEmitted  uint64  `json:"traces_emitted"`
	SpansEmitted   uint64  `json:"spans_emitted"`
	LogsEmitted    uint64  `json:"logs_emitted"`
	MetricsEmitted uint64  `json:"metrics_emitted"`
	TracesDropped  uint64  `json:"traces_dropped"` // dropped by head sampling
	Errors         uint64  `json:"errors"`         // traces that ended in error
	CurrentRPS     float64 `json:"current_rps"`    // measured over the last window
	P50Ms          float64 `json:"p50_ms"`         // rolling end-to-end root latency
	P99Ms          float64 `json:"p99_ms"`
	ErrorRate      float64 `json:"error_rate"` // errors / traces over the last window
}

// Stats is the full daemon snapshot streamed over SSE and returned by GET /stats.
type Stats struct {
	Timestamp time.Time       `json:"timestamp"`
	Scenarios []ScenarioStats `json:"scenarios"`
	Totals    ScenarioStats   `json:"totals"`
}

// Status is the daemon's overall health and configuration.
type Status struct {
	Version       string    `json:"version"`
	StartedAt     time.Time `json:"started_at"`
	UptimeSeconds float64   `json:"uptime_seconds"`
	Endpoint      string    `json:"endpoint"`       // OTLP sink the daemon exports to
	Protocol      string    `json:"protocol"`       // http or grpc
	KeyMode       string    `json:"key_mode"`       // classic | environments | none
	MetricDataset string    `json:"metric_dataset"` // x-honeycomb-dataset for metrics
	ActiveCount   int       `json:"active_count"`
}

// APIError is the JSON body returned on any non-2xx control response.
type APIError struct {
	Error string `json:"error"`
}
