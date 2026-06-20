package emit

import "time"

// Config describes the OTLP sink and Honeycomb routing. Defaults target the
// local shepherd ingest running under Tilt.
type Config struct {
	Endpoint string // host:port, no scheme (e.g. "localhost:8082")
	Protocol string // "http" or "grpc"
	Insecure bool   // plaintext (true for local shepherd)
	APIKey   string // x-honeycomb-team

	// MetricDataset is the x-honeycomb-dataset for metrics. Metrics MUST carry a
	// dataset or they land in "unknown_metrics" and become non-queryable.
	MetricDataset string
	// Dataset is only used in Classic mode, where traces and logs also require a
	// dataset header (in Environments mode they route by service.name).
	Dataset string

	Environment string // deployment.environment.name on every Resource
	Namespace   string // service.namespace on every Resource

	KeyModeOverride string        // "", "classic", or "environments"
	MetricInterval  time.Duration // PeriodicReader export interval
}

// DefaultConfig points at the local shepherd OTLP/HTTP ingest.
func DefaultConfig() Config {
	return Config{
		Endpoint:       "localhost:8082",
		Protocol:       "http",
		Insecure:       true,
		MetricDataset:  "datagen-metrics",
		Environment:    "datagen-dev",
		Namespace:      "datagen",
		MetricInterval: 10 * time.Second,
	}
}

// KeyMode reports how Honeycomb will interpret the ingest key. Classic keys are
// 32 chars and require a dataset header on every signal; Environment keys route
// traces/logs by service.name and only need a dataset on metrics.
func (c Config) KeyMode() string {
	if c.KeyModeOverride != "" {
		return c.KeyModeOverride
	}
	switch len(c.APIKey) {
	case 0:
		return "none"
	case 32:
		return "classic"
	default:
		return "environments"
	}
}

func (c Config) baseHeaders() map[string]string {
	h := map[string]string{}
	if c.APIKey != "" {
		h["x-honeycomb-team"] = c.APIKey
	}
	return h
}

// traceHeaders / logHeaders add a dataset only in Classic mode.
func (c Config) traceHeaders() map[string]string {
	h := c.baseHeaders()
	if c.KeyMode() == "classic" && c.Dataset != "" {
		h["x-honeycomb-dataset"] = c.Dataset
	}
	return h
}

func (c Config) logHeaders() map[string]string { return c.traceHeaders() }

// metricHeaders always carry a dataset. An explicitly-configured MetricDataset
// is authoritative; the trace/log Dataset is only a fallback so Classic mode
// still gets some dataset header when MetricDataset was left blank.
func (c Config) metricHeaders() map[string]string {
	h := c.baseHeaders()
	ds := c.MetricDataset
	if ds == "" && c.KeyMode() == "classic" {
		ds = c.Dataset
	}
	if ds != "" {
		h["x-honeycomb-dataset"] = ds
	}
	return h
}
