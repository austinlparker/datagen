package engine

import (
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/austin/datagen/internal/apitypes"
	"github.com/austin/datagen/internal/emit"
)

const latRingMax = 2000

// scenarioStats accumulates one scenario's output. Cumulative counters are
// atomic (written by the generation goroutine, read anywhere); the latency ring
// and derived percentiles/RPS are refreshed once a second by the engine sampler.
type scenarioStats struct {
	name string

	traces  atomic.Uint64
	spans   atomic.Uint64
	logs    atomic.Uint64
	metrics atomic.Uint64
	dropped atomic.Uint64
	errors  atomic.Uint64

	mu  sync.Mutex
	lat []float64 // recent root latencies (ms)

	curRPS  atomic.Uint64 // float64 bits, derived
	p50     atomic.Uint64 // float64 bits, derived
	p99     atomic.Uint64 // float64 bits, derived
	errRate atomic.Uint64 // float64 bits, derived (windowed errors/traces)
	winErr  atomic.Uint64 // last window's error delta (for totals aggregation)
	winTr   atomic.Uint64 // last window's trace delta

	// sampler-private (only the sampler goroutine touches these)
	lastTraces uint64
	lastErrors uint64
	lastTime   time.Time
}

func newScenarioStats(name string) *scenarioStats {
	return &scenarioStats{name: name}
}

func (s *scenarioStats) record(rootMs float64, isErr bool, c emit.Counts) {
	s.traces.Add(1)
	s.spans.Add(uint64(c.Spans))
	s.logs.Add(uint64(c.Logs))
	s.metrics.Add(uint64(c.Metrics))
	if isErr {
		s.errors.Add(1)
	}
	s.mu.Lock()
	s.lat = append(s.lat, rootMs)
	if len(s.lat) > latRingMax {
		s.lat = s.lat[len(s.lat)-latRingMax:]
	}
	s.mu.Unlock()
}

func (s *scenarioStats) recordDropped() { s.dropped.Add(1) }

// sample refreshes the derived RPS and percentiles. Called only by the engine
// sampler goroutine, so the sampler-private fields need no locking.
func (s *scenarioStats) sample(now time.Time) {
	tr := s.traces.Load()
	er := s.errors.Load()
	if !s.lastTime.IsZero() {
		if dt := now.Sub(s.lastTime).Seconds(); dt > 0 {
			storeF(&s.curRPS, float64(tr-s.lastTraces)/dt)
		}
		dTr := tr - s.lastTraces
		dErr := er - s.lastErrors
		s.winTr.Store(dTr)
		s.winErr.Store(dErr)
		if dTr > 0 {
			storeF(&s.errRate, float64(dErr)/float64(dTr))
		} else {
			storeF(&s.errRate, 0)
		}
	}
	s.lastTraces = tr
	s.lastErrors = er
	s.lastTime = now

	s.mu.Lock()
	cp := append([]float64(nil), s.lat...)
	s.mu.Unlock()
	sort.Float64s(cp)
	storeF(&s.p50, percentileSorted(cp, 50))
	storeF(&s.p99, percentileSorted(cp, 99))
}

// snapshot reads the current stats. Running is left false here and set by the
// engine from runner-map presence (the single source of truth).
func (s *scenarioStats) snapshot() apitypes.ScenarioStats {
	return apitypes.ScenarioStats{
		Name:           s.name,
		TracesEmitted:  s.traces.Load(),
		SpansEmitted:   s.spans.Load(),
		LogsEmitted:    s.logs.Load(),
		MetricsEmitted: s.metrics.Load(),
		TracesDropped:  s.dropped.Load(),
		Errors:         s.errors.Load(),
		CurrentRPS:     loadF(&s.curRPS),
		P50Ms:          loadF(&s.p50),
		P99Ms:          loadF(&s.p99),
		ErrorRate:      loadF(&s.errRate),
	}
}

// windowCounts returns the last sampling window's error and trace deltas, used
// to compute a windowed total error rate.
func (s *scenarioStats) windowCounts() (errs, traces uint64) {
	return s.winErr.Load(), s.winTr.Load()
}

func percentileSorted(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func storeF(a *atomic.Uint64, v float64) { a.Store(math.Float64bits(v)) }
func loadF(a *atomic.Uint64) float64     { return math.Float64frombits(a.Load()) }
