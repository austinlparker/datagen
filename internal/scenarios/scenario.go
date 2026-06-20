// Package scenarios defines the Scenario interface and the realistic
// application archetypes the generator can run. A Scenario produces one
// model.Trace per simulated request; the engine schedules those calls and the
// emit package turns them into OTLP. A small Builder makes constructing span
// trees with plausible waterfall timing ergonomic.
package scenarios

import (
	"math/rand/v2"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/austin/datagen/internal/apitypes"
	"github.com/austin/datagen/internal/model"
	"github.com/austin/datagen/internal/obssemconv"
)

// FaultView lets a scenario query the live fault registry without importing the
// engine (engine -> scenarios, never the reverse).
type FaultView interface {
	Active(name string) (intensity float64, on bool)
}

// Named faults the scenarios understand. The engine registers this catalog.
const (
	FaultLatencySpike = "latency-spike"
	FaultErrorBurst   = "error-burst"
	FaultBadVersion   = "bad-version-failure"
	FaultDBSlow       = "db-slow"
	FaultRateLimit    = "llm-rate-limit"
	FaultKafkaLag     = "kafka-consumer-lag"
	FaultMemoryLeak   = "memory-leak"
)

// FaultDef describes a fault for the registry / control surface.
type FaultDef struct {
	Name        string
	Description string
}

// FaultCatalog is the full set of faults the daemon exposes.
func FaultCatalog() []FaultDef {
	return []FaultDef{
		{FaultLatencySpike, "Multiply span latencies (intensity = extra multiplier)"},
		{FaultErrorBurst, "Raise error rates across all spans (intensity multiplies base rates)"},
		{FaultBadVersion, "Make the canary 'bad' service.version fail more (intensity = extra error prob)"},
		{FaultDBSlow, "Slow down database spans specifically (intensity = extra multiplier)"},
		{FaultRateLimit, "Inject 429 rate-limit errors into LLM calls (intensity = probability)"},
		{FaultKafkaLag, "Ramp Kafka consumer lag gauge (intensity = lag growth rate)"},
		{FaultMemoryLeak, "Ramp a service's memory-usage gauge (intensity = leak rate)"},
	}
}

// GenContext is everything a scenario needs to build one request's trace.
type GenContext struct {
	Now    time.Time
	Rand   *rand.Rand
	Knobs  apitypes.Knobs
	Faults FaultView
}

// Scenario is one application archetype.
type Scenario interface {
	Name() string
	Description() string
	// Generate builds exactly one request's trace. Returning nil skips the
	// request (e.g. a funnel step that didn't fire).
	Generate(gc GenContext) *model.Trace
}

// All returns the built-in scenarios.
func All() []Scenario {
	return []Scenario{NewNTier(), NewLLMAgent(), NewFanout(), NewGraphQL(), NewCIPipeline()}
}

// --- fault helpers on GenContext ---

func (gc GenContext) fault(name string) (float64, bool) {
	if gc.Faults == nil {
		return 0, false
	}
	return gc.Faults.Active(name)
}

// latencyMult is the global latency multiplier from the latency-spike fault.
func (gc GenContext) latencyMult() float64 {
	if intensity, on := gc.fault(FaultLatencySpike); on {
		return 1 + intensity
	}
	return 1
}

// ErrorMult scales a scenario's baseline error probabilities by the live
// ErrorIntensity knob and any active error-burst fault.
func (gc GenContext) ErrorMult() float64 {
	m := gc.Knobs.ErrorIntensity
	if m < 0 {
		m = 0
	}
	if intensity, on := gc.fault(FaultErrorBurst); on {
		m *= (1 + intensity)
	}
	return m
}

// Param returns a scenario tunable from the knobs (e.g. "width"), or def if unset.
func (gc GenContext) Param(key string, def float64) float64 {
	return gc.Knobs.Param(key, def)
}

// Width resolves the "width" param (fan-out size), falling back to a randomized
// default in [min, min+span) with an occasional heavy multiplier, clamped to cap.
func (gc GenContext) Width(min, span, heavyMul, cap int) int {
	w := int(gc.Param("width", 0))
	if w <= 0 {
		w = min + gc.Rand.IntN(span)
		if gc.Chance(0.06) {
			w *= heavyMul
		}
	}
	if w < 1 {
		w = 1
	}
	if w > cap {
		w = cap
	}
	return w
}

// serverSpan builds an HTTP server span (status 200 by default).
func serverSpan(b *Builder, svc, method, route string, p50, p99 int) *SpanB {
	return b.Span(svc, method+" "+route, model.KindServer, p50, p99).Attr(
		attribute.String(obssemconv.HTTPRequestMethod, method),
		attribute.String(obssemconv.HTTPRoute, route),
		attribute.String(obssemconv.URLPath, route),
		attribute.String(obssemconv.ServerAddress, svc),
		attribute.Int(obssemconv.HTTPResponseStatusCode, 200),
	)
}

// dbClientSpan builds a Postgres client span (reports rows returned).
func dbClientSpan(b *Builder, svc, op, table string, rows, p50, p99 int) *SpanB {
	return b.Span(svc, op+" "+table, model.KindClient, p50, p99).Attr(
		attribute.String(obssemconv.DBSystemName, "postgresql"),
		attribute.String(obssemconv.DBNamespace, "app"),
		attribute.String(obssemconv.DBOperationName, op),
		attribute.String(obssemconv.DBCollectionName, table),
		attribute.String(obssemconv.DBQuerySummary, op+" "+table),
		attribute.Int(obssemconv.DBResponseRows, rows),
	)
}

// Chance returns true with probability p (clamped to [0,1]).
func (gc GenContext) Chance(p float64) bool {
	if p <= 0 {
		return false
	}
	if p >= 1 {
		return true
	}
	return gc.Rand.Float64() < p
}

// --- Builder ---

// Builder constructs a trace tree and lays out plausible waterfall timing.
type Builder struct {
	gc       GenContext
	scenario string
	detached []asyncFlow
}

// asyncFlow is a detached root emitted as a separate trace, starting `lag` after
// `after` ends.
type asyncFlow struct {
	root, after *SpanB
	lag         time.Duration
}

// NewBuilder returns a Builder bound to one request.
func NewBuilder(gc GenContext, scenario string) *Builder {
	return &Builder{gc: gc, scenario: scenario}
}

// SpanB is a span under construction.
type SpanB struct {
	m        *model.Span
	self     time.Duration
	children []*SpanB
	links    []*SpanB
	parallel bool
}

// Span creates a span whose self-time is sampled from a log-normal(p50,p99)
// distribution (milliseconds), scaled by any active latency-spike fault.
func (b *Builder) Span(service, name string, kind model.SpanKind, p50ms, p99ms int) *SpanB {
	d := model.Dist(p50ms, p99ms)
	if mlt := b.gc.latencyMult(); mlt > 1 {
		d.P50 = time.Duration(float64(d.P50) * mlt)
		d.P99 = time.Duration(float64(d.P99) * mlt)
		d.TailMax = time.Duration(float64(d.TailMax) * mlt)
	}
	return b.newSpanB(service, name, kind, d.Sample(b.gc.Rand))
}

// SpanFixed creates a span with an explicit self-time (e.g. an LLM call whose
// duration is derived from token counts), still scaled by latency-spike.
func (b *Builder) SpanFixed(service, name string, kind model.SpanKind, self time.Duration) *SpanB {
	if mlt := b.gc.latencyMult(); mlt > 1 {
		self = time.Duration(float64(self) * mlt)
	}
	return b.newSpanB(service, name, kind, self)
}

func (b *Builder) newSpanB(service, name string, kind model.SpanKind, self time.Duration) *SpanB {
	return &SpanB{
		m: &model.Span{
			Service: service,
			Name:    name,
			Kind:    kind,
			Status:  model.StatusOK,
			Attrs: []attribute.KeyValue{
				attribute.Bool(obssemconv.SyntheticMarker, true),
				attribute.String(obssemconv.ScenarioName, b.scenario),
			},
		},
		self: self,
	}
}

// Attr appends attributes.
func (s *SpanB) Attr(kv ...attribute.KeyValue) *SpanB {
	s.m.Attrs = append(s.m.Attrs, kv...)
	return s
}

// SetAttr sets an attribute, replacing any existing value for the same key
// (used for mutable fields like http.response.status_code).
func (s *SpanB) SetAttr(kv attribute.KeyValue) *SpanB {
	for i := range s.m.Attrs {
		if s.m.Attrs[i].Key == kv.Key {
			s.m.Attrs[i] = kv
			return s
		}
	}
	s.m.Attrs = append(s.m.Attrs, kv)
	return s
}

// Err marks the span as failed: status=Error, an error.type attribute, and an
// exception event. Callers propagate errors up by also calling Err on ancestors.
func (s *SpanB) Err(errType, msg string) *SpanB {
	s.m.Status = model.StatusError
	s.m.StatusMsg = msg
	s.m.Attrs = append(s.m.Attrs, attribute.String(obssemconv.ErrorType, errType))
	s.m.Events = append(s.m.Events, model.Event{
		Name: "exception",
		Attrs: []attribute.KeyValue{
			attribute.String(obssemconv.ExceptionType, errType),
			attribute.String(obssemconv.ExceptionMsg, msg),
			attribute.Bool(obssemconv.ExceptionEsc, true),
		},
	})
	return s
}

// Failed reports whether the span is in error (for ancestor propagation logic).
func (s *SpanB) Failed() bool { return s.m.Status == model.StatusError }

// Log attaches a structured log emitted within this span's context.
func (s *SpanB) Log(sev model.Severity, body string, attrs ...attribute.KeyValue) *SpanB {
	s.m.Logs = append(s.m.Logs, model.LogRecord{Severity: sev, Body: body, Attrs: attrs})
	return s
}

// Event attaches a span event.
func (s *SpanB) Event(name string, attrs ...attribute.KeyValue) *SpanB {
	s.m.Events = append(s.m.Events, model.Event{Name: name, Attrs: attrs})
	return s
}

// Parallel marks this span's children as running concurrently (overlapping)
// rather than sequentially.
func (s *SpanB) Parallel() *SpanB {
	s.parallel = true
	return s
}

// Child appends children.
func (s *SpanB) Child(children ...*SpanB) *SpanB {
	for _, c := range children {
		if c != nil {
			s.children = append(s.children, c)
		}
	}
	return s
}

// LinkTo adds an OTel span link from this span to target (resolved at emit time).
func (s *SpanB) LinkTo(target *SpanB) *SpanB {
	if target != nil {
		s.links = append(s.links, target)
	}
	return s
}

// Async registers root as a DETACHED trace (its own trace ID) that begins lag
// after `after` ends — the realistic shape for async work (e.g. a Kafka consumer
// running once the request has returned). Pair with root.LinkTo(after) for a
// navigable producer→consumer link.
func (b *Builder) Async(root, after *SpanB, lag time.Duration) {
	b.detached = append(b.detached, asyncFlow{root: root, after: after, lag: lag})
}

// Trace finalizes timing (main tree anchored at gc.Now, detached trees anchored
// after their producer) and returns the model.Trace.
func (b *Builder) Trace(root *SpanB) *model.Trace {
	root.place(b.gc.Now)
	t := &model.Trace{Root: root.m, Scenario: b.scenario}
	for _, af := range b.detached {
		af.root.place(af.after.m.End().Add(af.lag))
		t.Detached = append(t.Detached, af.root.m)
	}
	return t
}

func (s *SpanB) totalDur() time.Duration {
	if len(s.children) == 0 {
		return s.self
	}
	var cs time.Duration
	if s.parallel {
		for _, c := range s.children {
			if d := c.totalDur(); d > cs {
				cs = d
			}
		}
	} else {
		for _, c := range s.children {
			cs += c.totalDur()
		}
	}
	return s.self + cs
}

// place assigns absolute Start/Duration top-down so children nest inside the
// parent and (sequentially) follow one another, producing a realistic waterfall.
func (s *SpanB) place(start time.Time) {
	total := s.totalDur()
	s.m.Start = start
	s.m.Duration = total
	for i := range s.m.Events {
		if s.m.Events[i].Time.IsZero() {
			s.m.Events[i].Time = start.Add(total / 2)
		}
	}
	// Wire the model children so the emitter walks the full tree (the SpanB
	// children drive layout; model.Span.Children is what actually gets emitted).
	if len(s.children) > 0 {
		s.m.Children = make([]*model.Span, len(s.children))
		for i, c := range s.children {
			s.m.Children[i] = c.m
		}
	}
	if len(s.links) > 0 {
		s.m.Links = make([]*model.Span, len(s.links))
		for i, l := range s.links {
			s.m.Links[i] = l.m
		}
	}
	cursor := start.Add(s.self / 2) // half the self-time before children begin
	if s.parallel {
		for _, c := range s.children {
			c.place(cursor)
		}
	} else {
		for _, c := range s.children {
			c.place(cursor)
			cursor = cursor.Add(c.totalDur())
		}
	}
}
