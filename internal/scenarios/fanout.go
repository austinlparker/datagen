package scenarios

import (
	"fmt"

	"go.opentelemetry.io/otel/attribute"

	"github.com/austin/datagen/internal/model"
	"github.com/austin/datagen/internal/obssemconv"
)

// fanout models a scatter-gather distributed query engine: a frontend plans a
// query, scatters it across brokers to N parallel segment workers, then merges.
// Because the scatter is parallel, the trace's duration is the SLOWEST segment
// (straggler), and partial segment failures degrade or fail the query — the
// classic distributed-systems shapes. Span count scales with the "width" knob
// param (total segments scanned), producing hundreds to thousands of spans.
type fanout struct {
	dims model.Dimensions
}

const (
	svcQueryFrontend = "query-frontend"
	svcQueryBroker   = "query-broker"
	svcSegment       = "segment-worker"
)

// NewFanout builds the scatter-gather scenario.
func NewFanout() Scenario { return &fanout{dims: model.DefaultDimensions()} }

func (f *fanout) Name() string { return "fanout-query" }
func (f *fanout) Description() string {
	return "Scatter-gather distributed query: frontend -> brokers -> N parallel segment scans -> merge. Straggler-driven p99, partial segment failures. Param 'width' = total segments (default ~40-400, heavy to thousands)."
}

func (f *fanout) Generate(gc GenContext) *model.Trace {
	b := NewBuilder(gc, f.Name())
	region := f.dims.Regions.Pick(gc.Rand)
	ver := f.dims.Versions.Pick(gc.Rand)
	user := f.dims.UserID(gc.Rand)
	queryID := fmt.Sprintf("q_%010x", gc.Rand.Uint64())

	width := gc.Width(40, 360, 5, 5000) // total segments scanned
	brokers := width / 80
	if brokers < 2 {
		brokers = 2
	}
	if brokers > 12 {
		brokers = 12
	}

	root := serverSpan(b, svcQueryFrontend, "POST", "/api/query", 5, 25)
	root.Attr(
		attribute.String("query.id", queryID),
		attribute.String(obssemconv.UserID, user),
		attribute.String(obssemconv.CloudRegion, region),
		attribute.String(obssemconv.ServiceVersion, ver.Tag),
		attribute.Int("query.segments_total", width),
		attribute.Int("query.brokers", brokers),
	)
	plan := b.Span(svcQueryFrontend, "plan query", model.KindInternal, 2, 12)
	plan.Attr(attribute.String("query.id", queryID))
	root.Child(plan)

	shardErrP := 0.0015 * gc.ErrorMult()
	if ver.Bad {
		if intensity, on := gc.fault(FaultBadVersion); on {
			shardErrP += intensity * 0.02
		}
	}

	var failed int
	var totalRows int64
	scatter := b.Span(svcQueryFrontend, "scatter", model.KindInternal, 1, 6).Parallel()
	per := width / brokers
	remaining := width
	for bi := 0; bi < brokers; bi++ {
		n := per
		if bi == brokers-1 {
			n = remaining // last broker absorbs the remainder
		}
		remaining -= n
		broker := b.Span(svcQueryBroker, "broker scan", model.KindInternal, 2, 12).Parallel()
		broker.Attr(
			attribute.String("query.id", queryID),
			attribute.Int("broker.index", bi),
			attribute.Int("broker.segments", n),
			attribute.String(obssemconv.CloudRegion, region),
		)
		for si := 0; si < n; si++ {
			shard := f.segment(b, gc, bi, si, queryID, &totalRows)
			if gc.Chance(shardErrP) {
				shard.Err("segment_unavailable", "segment scan failed")
				failed++
			}
			broker.Child(shard)
		}
		scatter.Child(broker)
	}
	root.Child(scatter)

	merge := b.Span(svcQueryFrontend, "merge results", model.KindInternal, 4, 30)
	merge.Attr(
		attribute.Int64("query.rows_returned", totalRows),
		attribute.Int("query.segments_failed", failed),
	)
	root.Child(merge)

	switch {
	case float64(failed)/float64(width) > 0.2:
		merge.Err("partial_results", "too many segments failed")
		markHTTPError(root, 503, "query_failed", "query failed: insufficient segments")
	case failed > 0:
		root.Log(model.SevWarn, "query returned degraded results", attribute.Int("query.segments_failed", failed))
	default:
		rootInfoLog(gc, root, "query completed")
	}
	return b.Trace(root)
}

// segment is a leaf scan span. It carries no HTTP/DB/GenAI attributes, so it
// produces no derived metric (avoids per-shard metric cardinality blowup); the
// high-cardinality segment.id stays trace-only. ~4% are stragglers.
func (f *fanout) segment(b *Builder, gc GenContext, bi, si int, queryID string, totalRows *int64) *SpanB {
	p50, p99 := 4, 35
	if gc.Chance(0.04) {
		p50, p99 = 60, 200+gc.Rand.IntN(600) // straggler: cold segment / GC pause
	}
	rows := gc.Rand.IntN(5000)
	*totalRows += int64(rows)
	s := b.Span(svcSegment, "scan segment", model.KindClient, p50, p99)
	return s.Attr(
		attribute.String("query.id", queryID),
		attribute.String("segment.id", fmt.Sprintf("seg_%d_%05d", bi, si)),
		attribute.Int("rows.scanned", rows),
		attribute.Int("bytes.scanned", rows*128+gc.Rand.IntN(4096)),
		attribute.Bool("cache.hit", gc.Rand.Float64() < 0.6),
	)
}
