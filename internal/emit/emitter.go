// Package emit turns the backend-agnostic model.Trace into real OTLP signals.
// A single tree walk emits spans (one Resource per simulated service), derives
// RED metrics with trace->metric exemplars, and emits span-correlated logs, so
// the three signals join in the backend exactly like a properly instrumented
// app. The Emitter interface isolates the still-pre-1.0 logs SDK (and a future
// direct-OTLP backfill mode) behind one seam.
package emit

import (
	"context"

	"go.opentelemetry.io/otel/attribute"

	"github.com/austin/datagen/internal/model"
)

// Counts reports how much telemetry one EmitTrace call produced, for stats.
type Counts struct {
	Spans   int
	Logs    int
	Metrics int
}

// Add accumulates counts.
func (c *Counts) Add(o Counts) {
	c.Spans += o.Spans
	c.Logs += o.Logs
	c.Metrics += o.Metrics
}

// Emitter consumes model.Traces and exports OTLP. Implementations must be safe
// for concurrent use by multiple scenario goroutines.
type Emitter interface {
	// EmitTrace exports a full trace (spans + derived metrics + correlated logs)
	// and returns what it produced.
	EmitTrace(ctx context.Context, t *model.Trace) Counts
	// RecordGauge records a synchronous gauge value (used by faults for queue
	// depth, memory ramps, consumer lag).
	RecordGauge(service, name string, value float64, attrs []attribute.KeyValue)
	// ForceFlush drains buffered telemetry (called on scenario stop / shutdown).
	ForceFlush(ctx context.Context) error
	// Shutdown flushes and tears down all providers.
	Shutdown(ctx context.Context) error
}
