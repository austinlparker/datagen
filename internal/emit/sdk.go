package emit

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/metric"

	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"

	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/austin/datagen/internal/model"
	"github.com/austin/datagen/internal/obssemconv"
)

// SDKEmitter exports telemetry through the official OpenTelemetry SDK. Each
// simulated service gets its own trace + log providers (one Resource each, so
// it routes to its own dataset and the trace view shows real service hops);
// metrics share one MeterProvider with service.name carried per data point.
type SDKEmitter struct {
	cfg  Config
	host string

	mp    *sdkmetric.MeterProvider
	meter metric.Meter

	// Trace-derived RED instruments (created once, shared).
	serverDur  metric.Float64Histogram
	clientDur  metric.Float64Histogram
	dbDur      metric.Float64Histogram
	genaiDur   metric.Float64Histogram
	tokenUsage metric.Int64Histogram
	calls      metric.Int64Counter
	errCount   metric.Int64Counter

	gaugesMu sync.Mutex
	gauges   map[string]metric.Float64Gauge

	mu   sync.RWMutex
	svcs map[string]*svc
}

type svc struct {
	tp     *sdktrace.TracerProvider
	lp     *sdklog.LoggerProvider
	tracer trace.Tracer
	logger otellog.Logger
}

// New builds an SDKEmitter and its shared metric pipeline.
func New(ctx context.Context, cfg Config) (*SDKEmitter, error) {
	if cfg.Protocol != "" && cfg.Protocol != "http" {
		return nil, fmt.Errorf("emit: protocol %q not supported yet (use http)", cfg.Protocol)
	}
	if cfg.MetricInterval <= 0 {
		cfg.MetricInterval = 10 * time.Second
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "datagen-host"
	}
	// Coalesce export errors (e.g. repeated 401s) into a throttled summary.
	otel.SetErrorHandler(newThrottledHandler())

	metricExp, err := otlpmetrichttp.New(ctx, metricHTTPOpts(cfg)...)
	if err != nil {
		return nil, fmt.Errorf("emit: metric exporter: %w", err)
	}
	// Metric Resource deliberately omits service.name so the per-data-point
	// service.name attribute is the single source of that dimension (no clash).
	metricRes := resource.NewWithAttributes(obssemconv.SchemaURL,
		attribute.String(obssemconv.ServiceNamespace, cfg.Namespace),
		attribute.String(obssemconv.DeploymentEnvironment, cfg.Environment),
		attribute.String(obssemconv.TelemetrySDKName, "datagen"),
		attribute.String(obssemconv.TelemetrySDKLanguage, "go"),
		attribute.String(obssemconv.HostName, host),
	)
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(metricRes),
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metricExp,
			sdkmetric.WithInterval(cfg.MetricInterval))),
	)
	meter := mp.Meter("github.com/austin/datagen")

	e := &SDKEmitter{
		cfg:    cfg,
		host:   host,
		mp:     mp,
		meter:  meter,
		gauges: map[string]metric.Float64Gauge{},
		svcs:   map[string]*svc{},
	}
	if err := e.initInstruments(); err != nil {
		return nil, err
	}
	return e, nil
}

func (e *SDKEmitter) initInstruments() error {
	secBuckets := metric.WithExplicitBucketBoundaries(obssemconv.HTTPDurationBucketsSec...)
	tokBuckets := metric.WithExplicitBucketBoundaries(obssemconv.TokenUsageBuckets...)
	var err error
	if e.serverDur, err = e.meter.Float64Histogram(obssemconv.MetricHTTPServerDuration, metric.WithUnit("s"), secBuckets); err != nil {
		return err
	}
	if e.clientDur, err = e.meter.Float64Histogram(obssemconv.MetricHTTPClientDuration, metric.WithUnit("s"), secBuckets); err != nil {
		return err
	}
	if e.dbDur, err = e.meter.Float64Histogram(obssemconv.MetricDBClientDuration, metric.WithUnit("s"), secBuckets); err != nil {
		return err
	}
	if e.genaiDur, err = e.meter.Float64Histogram(obssemconv.MetricGenAIOpDuration, metric.WithUnit("s"), secBuckets); err != nil {
		return err
	}
	if e.tokenUsage, err = e.meter.Int64Histogram(obssemconv.MetricGenAITokenUsage, metric.WithUnit("{token}"), tokBuckets); err != nil {
		return err
	}
	if e.calls, err = e.meter.Int64Counter("datagen.requests", metric.WithUnit("{request}")); err != nil {
		return err
	}
	if e.errCount, err = e.meter.Int64Counter("datagen.errors", metric.WithUnit("{error}")); err != nil {
		return err
	}
	return nil
}

// getSvc lazily builds the trace + log providers for a simulated service.
func (e *SDKEmitter) getSvc(name string) (*svc, error) {
	e.mu.RLock()
	s := e.svcs[name]
	e.mu.RUnlock()
	if s != nil {
		return s, nil
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if s = e.svcs[name]; s != nil {
		return s, nil
	}

	ctx := context.Background()
	res := resource.NewWithAttributes(obssemconv.SchemaURL,
		attribute.String(obssemconv.ServiceName, name),
		attribute.String(obssemconv.ServiceNamespace, e.cfg.Namespace),
		attribute.String(obssemconv.DeploymentEnvironment, e.cfg.Environment),
		attribute.String(obssemconv.TelemetrySDKName, "datagen"),
		attribute.String(obssemconv.TelemetrySDKLanguage, "go"),
		attribute.String(obssemconv.HostName, e.host),
	)

	traceExp, err := otlptracehttp.New(ctx, traceHTTPOpts(e.cfg)...)
	if err != nil {
		return nil, fmt.Errorf("emit: trace exporter for %s: %w", name, err)
	}
	logExp, err := otlploghttp.New(ctx, logHTTPOpts(e.cfg)...)
	if err != nil {
		return nil, fmt.Errorf("emit: log exporter for %s: %w", name, err)
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.AlwaysSample()), // head sampling happens in the engine
		sdktrace.WithBatcher(traceExp,
			sdktrace.WithMaxQueueSize(8192),
			sdktrace.WithMaxExportBatchSize(1024),
			sdktrace.WithBatchTimeout(time.Second),
		),
	)
	lp := sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(sdklog.NewBatchProcessor(logExp,
			sdklog.WithMaxQueueSize(8192),
			sdklog.WithExportMaxBatchSize(1024),
			sdklog.WithExportInterval(time.Second),
		)),
	)

	s = &svc{
		tp:     tp,
		lp:     lp,
		tracer: tp.Tracer("github.com/austin/datagen"),
		logger: lp.Logger("github.com/austin/datagen"),
	}
	e.svcs[name] = s
	return s, nil
}

// EmitTrace exports a whole trace: spans, derived RED metrics, correlated logs.
// Detached async flows (e.g. a Kafka consumer) are emitted as separate traces
// after the main tree so their span links resolve against already-emitted spans.
func (e *SDKEmitter) EmitTrace(ctx context.Context, t *model.Trace) Counts {
	var c Counts
	if t == nil || t.Root == nil {
		return c
	}
	ctxs := map[*model.Span]trace.SpanContext{}
	e.emitSpan(ctx, t.Root, &c, ctxs)
	for _, d := range t.Detached {
		e.emitSpan(ctx, d, &c, ctxs)
	}
	return c
}

func (e *SDKEmitter) emitSpan(ctx context.Context, s *model.Span, c *Counts, ctxs map[*model.Span]trace.SpanContext) {
	sv, err := e.getSvc(s.Service)
	if err != nil {
		return
	}
	opts := []trace.SpanStartOption{
		trace.WithSpanKind(mapKind(s.Kind)),
		trace.WithTimestamp(s.Start),
		trace.WithAttributes(s.Attrs...),
	}
	if len(s.Links) > 0 {
		links := make([]trace.Link, 0, len(s.Links))
		for _, l := range s.Links {
			if sc, ok := ctxs[l]; ok {
				links = append(links, trace.Link{SpanContext: sc})
			}
		}
		if len(links) > 0 {
			opts = append(opts, trace.WithLinks(links...))
		}
	}
	sctx, span := sv.tracer.Start(ctx, s.Name, opts...)
	ctxs[s] = span.SpanContext()

	for _, ev := range s.Events {
		span.AddEvent(ev.Name, trace.WithTimestamp(ev.Time), trace.WithAttributes(ev.Attrs...))
	}
	switch s.Status {
	case model.StatusError:
		span.SetStatus(codes.Error, s.StatusMsg)
	case model.StatusOK:
		span.SetStatus(codes.Ok, "")
	}
	c.Spans++

	e.recordSpanMetrics(sctx, s, c)
	for _, lr := range s.Logs {
		e.emitLog(sctx, sv, s, lr)
		c.Logs++
	}

	for _, child := range s.Children {
		e.emitSpan(sctx, child, c, ctxs)
	}
	span.End(trace.WithTimestamp(s.End()))
}

// recordSpanMetrics projects RED metrics from a span using the live span context
// so exemplars carry trace_id/span_id. Attribute sets are kept deliberately
// bounded to respect metric cardinality limits.
func (e *SDKEmitter) recordSpanMetrics(ctx context.Context, s *model.Span, c *Counts) {
	durSec := s.Duration.Seconds()
	isErr := s.Status == model.StatusError

	base := []attribute.KeyValue{attribute.String(obssemconv.ServiceName, s.Service)}
	if isErr {
		base = append(base, attribute.String(obssemconv.ErrorType, s.StrAttr(obssemconv.ErrorType, "error")))
	}

	switch {
	case s.HasAttr(obssemconv.HTTPRequestMethod) && s.Kind == model.KindServer:
		attrs := concat(base, s.Pick(obssemconv.HTTPRequestMethod, obssemconv.HTTPRoute, obssemconv.HTTPResponseStatusCode))
		e.serverDur.Record(ctx, durSec, metric.WithAttributes(attrs...))
		e.calls.Add(ctx, 1, metric.WithAttributes(attrs...))
		c.Metrics += 2
		if isErr {
			e.errCount.Add(ctx, 1, metric.WithAttributes(attrs...))
			c.Metrics++
		}
	case s.HasAttr(obssemconv.HTTPRequestMethod) && s.Kind == model.KindClient:
		attrs := concat(base, s.Pick(obssemconv.HTTPRequestMethod, obssemconv.ServerAddress, obssemconv.HTTPResponseStatusCode))
		e.clientDur.Record(ctx, durSec, metric.WithAttributes(attrs...))
		c.Metrics++
	case s.HasAttr(obssemconv.DBSystemName):
		attrs := concat(base, s.Pick(obssemconv.DBSystemName, obssemconv.DBOperationName, obssemconv.DBNamespace))
		e.dbDur.Record(ctx, durSec, metric.WithAttributes(attrs...))
		c.Metrics++
	case s.HasAttr(obssemconv.GenAIOperationName):
		attrs := concat(base, s.Pick(obssemconv.GenAIOperationName, obssemconv.GenAIRequestModel, obssemconv.GenAIProviderName))
		e.genaiDur.Record(ctx, durSec, metric.WithAttributes(attrs...))
		c.Metrics++
		if in, ok := s.IntAttr(obssemconv.GenAIUsageInputTokens); ok {
			e.tokenUsage.Record(ctx, in, metric.WithAttributes(concat(attrs, []attribute.KeyValue{attribute.String("gen_ai.token.type", "input")})...))
			c.Metrics++
		}
		if out, ok := s.IntAttr(obssemconv.GenAIUsageOutputTokens); ok {
			e.tokenUsage.Record(ctx, out, metric.WithAttributes(concat(attrs, []attribute.KeyValue{attribute.String("gen_ai.token.type", "output")})...))
			c.Metrics++
		}
	}
}

func (e *SDKEmitter) emitLog(ctx context.Context, sv *svc, s *model.Span, lr model.LogRecord) {
	var rec otellog.Record
	rec.SetTimestamp(s.Start)
	rec.SetSeverity(otellog.Severity(lr.Severity))
	rec.SetSeverityText(lr.Severity.Text())
	rec.SetBody(otellog.StringValue(lr.Body))
	if len(lr.Attrs) > 0 {
		kvs := make([]otellog.KeyValue, 0, len(lr.Attrs))
		for _, a := range lr.Attrs {
			kvs = append(kvs, toLogKV(a))
		}
		rec.AddAttributes(kvs...)
	}
	sv.logger.Emit(ctx, rec)
}

// RecordGauge records a synchronous gauge (queue depth, memory, consumer lag).
func (e *SDKEmitter) RecordGauge(service, name string, value float64, attrs []attribute.KeyValue) {
	g := e.gauge(name)
	all := concat([]attribute.KeyValue{attribute.String(obssemconv.ServiceName, service)}, attrs)
	g.Record(context.Background(), value, metric.WithAttributes(all...))
}

func (e *SDKEmitter) gauge(name string) metric.Float64Gauge {
	e.gaugesMu.Lock()
	defer e.gaugesMu.Unlock()
	if g, ok := e.gauges[name]; ok {
		return g
	}
	g, _ := e.meter.Float64Gauge(name)
	e.gauges[name] = g
	return g
}

// ForceFlush drains all buffered telemetry.
func (e *SDKEmitter) ForceFlush(ctx context.Context) error {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var firstErr error
	for _, s := range e.svcs {
		if err := s.tp.ForceFlush(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
		if err := s.lp.ForceFlush(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := e.mp.ForceFlush(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// Shutdown flushes and tears down every provider.
func (e *SDKEmitter) Shutdown(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	var firstErr error
	for _, s := range e.svcs {
		if err := s.tp.Shutdown(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
		if err := s.lp.Shutdown(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := e.mp.Shutdown(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func mapKind(k model.SpanKind) trace.SpanKind {
	switch k {
	case model.KindServer:
		return trace.SpanKindServer
	case model.KindClient:
		return trace.SpanKindClient
	case model.KindProducer:
		return trace.SpanKindProducer
	case model.KindConsumer:
		return trace.SpanKindConsumer
	default:
		return trace.SpanKindInternal
	}
}

func toLogKV(kv attribute.KeyValue) otellog.KeyValue {
	k := string(kv.Key)
	switch kv.Value.Type() {
	case attribute.STRING:
		return otellog.String(k, kv.Value.AsString())
	case attribute.INT64:
		return otellog.Int64(k, kv.Value.AsInt64())
	case attribute.FLOAT64:
		return otellog.Float64(k, kv.Value.AsFloat64())
	case attribute.BOOL:
		return otellog.Bool(k, kv.Value.AsBool())
	default:
		return otellog.String(k, kv.Value.Emit())
	}
}

// concat returns a fresh slice so callers never alias a shared backing array.
func concat(a, b []attribute.KeyValue) []attribute.KeyValue {
	out := make([]attribute.KeyValue, 0, len(a)+len(b))
	out = append(out, a...)
	out = append(out, b...)
	return out
}

// HTTP exporter option builders.
func traceHTTPOpts(cfg Config) []otlptracehttp.Option {
	opts := []otlptracehttp.Option{
		otlptracehttp.WithEndpoint(cfg.Endpoint),
		otlptracehttp.WithHeaders(cfg.traceHeaders()),
	}
	if cfg.Insecure {
		opts = append(opts, otlptracehttp.WithInsecure())
	}
	return opts
}

func logHTTPOpts(cfg Config) []otlploghttp.Option {
	opts := []otlploghttp.Option{
		otlploghttp.WithEndpoint(cfg.Endpoint),
		otlploghttp.WithHeaders(cfg.logHeaders()),
	}
	if cfg.Insecure {
		opts = append(opts, otlploghttp.WithInsecure())
	}
	return opts
}

func metricHTTPOpts(cfg Config) []otlpmetrichttp.Option {
	opts := []otlpmetrichttp.Option{
		otlpmetrichttp.WithEndpoint(cfg.Endpoint),
		otlpmetrichttp.WithHeaders(cfg.metricHeaders()),
	}
	if cfg.Insecure {
		opts = append(opts, otlpmetrichttp.WithInsecure())
	}
	return opts
}
