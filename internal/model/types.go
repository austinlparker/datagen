// Package model is the backend-agnostic telemetry model the generator builds
// per simulated request. Scenarios construct a *Trace; the emit package
// translates it into real OTLP spans (and the engine derives metrics/logs from
// it). Keeping this decoupled from the OTel SDK is what lets a future backfill
// mode reuse the exact same trees to write past-dated protobuf directly.
package model

import (
	"time"

	"go.opentelemetry.io/otel/attribute"
)

// SpanKind mirrors the OTel span kinds without importing the trace SDK here.
type SpanKind int

const (
	KindInternal SpanKind = iota
	KindServer
	KindClient
	KindProducer
	KindConsumer
)

// Status is a span's outcome.
type Status int

const (
	StatusUnset Status = iota
	StatusOK
	StatusError
)

// Severity maps to OTel log severity numbers.
type Severity int

const (
	SevDebug Severity = 5
	SevInfo  Severity = 9
	SevWarn  Severity = 13
	SevError Severity = 17
	SevFatal Severity = 21
)

func (s Severity) Text() string {
	switch s {
	case SevDebug:
		return "DEBUG"
	case SevInfo:
		return "INFO"
	case SevWarn:
		return "WARN"
	case SevError:
		return "ERROR"
	case SevFatal:
		return "FATAL"
	default:
		return "INFO"
	}
}

// Event is a span event (e.g. an exception or a cache-miss marker).
type Event struct {
	Name  string
	Time  time.Time
	Attrs []attribute.KeyValue
}

// LogRecord is a structured log emitted within a span's context (so the SDK
// stamps it with the span's trace_id/span_id automatically).
type LogRecord struct {
	Severity Severity
	Body     string
	Attrs    []attribute.KeyValue
}

// Span is one node in the trace tree. Service determines which simulated
// service's Resource (and therefore which backend dataset) the span belongs to.
type Span struct {
	Service   string
	Name      string
	Kind      SpanKind
	Start     time.Time
	Duration  time.Duration
	Status    Status
	StatusMsg string
	Attrs     []attribute.KeyValue
	Events    []Event
	Logs      []LogRecord
	Children  []*Span
	// Links references other spans (resolved to OTel span links at emit time).
	// Used to connect an async consumer to the producer that enqueued the work.
	Links []*Span
}

// End returns the span's end time.
func (s *Span) End() time.Time { return s.Start.Add(s.Duration) }

// Trace is a complete request's span tree. Detached holds additional root spans
// emitted as SEPARATE traces (new trace IDs) linked back into the main trace —
// the realistic shape for async work like a Kafka consumer that runs after the
// request returns.
type Trace struct {
	Root     *Span
	Detached []*Span
	Scenario string
}

// Walk visits every span depth-first, parent before children.
func (t *Trace) Walk(fn func(s *Span)) {
	if t == nil || t.Root == nil {
		return
	}
	var rec func(*Span)
	rec = func(s *Span) {
		fn(s)
		for _, c := range s.Children {
			rec(c)
		}
	}
	rec(t.Root)
}

// Shift moves every span (and event) in the trace — main tree and all detached
// trees — by d. The engine uses this to anchor a freshly built trace so the
// latest span ends at wall-clock now, keeping timestamps in the recent past.
func (t *Trace) Shift(d time.Duration) {
	shift := func(s *Span) {
		walkSpan(s, func(sp *Span) {
			sp.Start = sp.Start.Add(d)
			for i := range sp.Events {
				sp.Events[i].Time = sp.Events[i].Time.Add(d)
			}
		})
	}
	if t.Root != nil {
		shift(t.Root)
	}
	for _, d := range t.Detached {
		shift(d)
	}
}

// LatestEnd returns the latest end time across the main tree and all detached
// trees (a detached async consumer typically ends after the main root).
func (t *Trace) LatestEnd() time.Time {
	var latest time.Time
	consider := func(s *Span) {
		walkSpan(s, func(sp *Span) {
			if e := sp.End(); e.After(latest) {
				latest = e
			}
		})
	}
	if t.Root != nil {
		consider(t.Root)
	}
	for _, d := range t.Detached {
		consider(d)
	}
	return latest
}

func walkSpan(s *Span, fn func(*Span)) {
	if s == nil {
		return
	}
	fn(s)
	for _, c := range s.Children {
		walkSpan(c, fn)
	}
}

// SpanCount returns the number of spans in the trace.
func (t *Trace) SpanCount() int {
	n := 0
	t.Walk(func(*Span) { n++ })
	return n
}

// HasError reports whether any span in the trace ended in error.
func (t *Trace) HasError() bool {
	bad := false
	t.Walk(func(s *Span) {
		if s.Status == StatusError {
			bad = true
		}
	})
	return bad
}
