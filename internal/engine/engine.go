// Package engine schedules scenarios, applies live knobs (RPS, head sampling,
// error intensity), maintains rolling stats, and drives fault gauges. It owns
// all generation goroutines; the daemon's control surface is a thin facade over
// the methods here.
package engine

import (
	"context"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/austin/datagen/internal/apitypes"
	"github.com/austin/datagen/internal/emit"
	"github.com/austin/datagen/internal/obssemconv"
	"github.com/austin/datagen/internal/scenarios"

	"go.opentelemetry.io/otel/attribute"
)

const tickInterval = 250 * time.Millisecond

// Engine is the generation orchestrator.
type Engine struct {
	emitter   emit.Emitter
	faults    *FaultRegistry
	cfg       emit.Config
	version   string
	startedAt time.Time
	baseSeed  uint64

	scen  map[string]scenarios.Scenario
	order []string

	mu        sync.Mutex
	runners   map[string]*runner
	stats     map[string]*scenarioStats // persists across stop/start for cumulative totals
	lastKnobs map[string]apitypes.Knobs // last-configured knobs per scenario (for stopped scenarios)

	samplerCancel context.CancelFunc
	samplerDone   chan struct{}

	grng  *rand.Rand // sampler-private RNG for gauge noise
	gauge gaugeState // sampler-private fault ramp state
}

type gaugeState struct {
	memLeak float64 // accumulated leaked bytes
	kafLag  float64 // accumulated consumer lag
}

type runner struct {
	sc     scenarios.Scenario
	knobs  atomic.Pointer[apitypes.Knobs]
	stats  *scenarioStats
	cancel context.CancelFunc
	done   chan struct{}
}

// New builds an Engine and starts its background stats/gauge sampler.
func New(emitter emit.Emitter, faults *FaultRegistry, scen []scenarios.Scenario, cfg emit.Config, version string, seed uint64) *Engine {
	e := &Engine{
		emitter:   emitter,
		faults:    faults,
		cfg:       cfg,
		version:   version,
		startedAt: time.Now(),
		baseSeed:  seed,
		scen:      map[string]scenarios.Scenario{},
		runners:   map[string]*runner{},
		stats:     map[string]*scenarioStats{},
		lastKnobs: map[string]apitypes.Knobs{},
		grng:      rand.New(rand.NewPCG(seed, 0x9e3779b9)),
	}
	for _, s := range scen {
		e.scen[s.Name()] = s
		e.order = append(e.order, s.Name())
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.samplerCancel = cancel
	e.samplerDone = make(chan struct{})
	go e.runSampler(ctx)
	return e
}

// --- control surface ---

// Scenarios lists all available scenarios and their state.
func (e *Engine) Scenarios() []apitypes.ScenarioInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]apitypes.ScenarioInfo, 0, len(e.order))
	for _, name := range e.order {
		out = append(out, e.infoLocked(name))
	}
	return out
}

// Info returns one scenario's current state.
func (e *Engine) Info(name string) (apitypes.ScenarioInfo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.scen[name] == nil {
		return apitypes.ScenarioInfo{}, fmt.Errorf("unknown scenario %q", name)
	}
	return e.infoLocked(name), nil
}

// Start runs a scenario (idempotent: if already running, applies any knobs).
func (e *Engine) Start(name string, k *apitypes.Knobs) (apitypes.ScenarioInfo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	sc := e.scen[name]
	if sc == nil {
		return apitypes.ScenarioInfo{}, fmt.Errorf("unknown scenario %q", name)
	}
	knobs := apitypes.DefaultKnobs()
	if k != nil {
		knobs = *k
	}
	normalizeKnobs(&knobs)
	e.lastKnobs[name] = knobs

	if r, ok := e.runners[name]; ok {
		r.knobs.Store(&knobs)
		return e.infoLocked(name), nil
	}

	st := e.statsForLocked(name)
	ctx, cancel := context.WithCancel(context.Background())
	r := &runner{sc: sc, stats: st, cancel: cancel, done: make(chan struct{})}
	r.knobs.Store(&knobs)
	e.runners[name] = r
	go e.runLoop(ctx, r)
	return e.infoLocked(name), nil
}

// Stop halts a scenario (idempotent) and flushes its buffered telemetry.
func (e *Engine) Stop(name string) (apitypes.ScenarioInfo, error) {
	e.mu.Lock()
	if e.scen[name] == nil {
		e.mu.Unlock()
		return apitypes.ScenarioInfo{}, fmt.Errorf("unknown scenario %q", name)
	}
	r := e.runners[name]
	if r != nil {
		delete(e.runners, name)
	}
	e.mu.Unlock()

	if r != nil {
		r.cancel()
		<-r.done
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = e.emitter.ForceFlush(ctx)
		cancel()
	}
	return e.info(name), nil
}

// SetKnobs updates a scenario's parameters. For a running scenario the change is
// live; for a stopped one it's remembered so a later Start uses it (and clients
// see it reflected immediately).
func (e *Engine) SetKnobs(name string, k apitypes.Knobs) (apitypes.Knobs, error) {
	normalizeKnobs(&k)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.scen[name] == nil {
		return apitypes.Knobs{}, fmt.Errorf("unknown scenario %q", name)
	}
	if r := e.runners[name]; r != nil {
		r.knobs.Store(&k)
	}
	e.lastKnobs[name] = k
	return k, nil
}

// Faults lists the fault catalog and state.
func (e *Engine) Faults() []apitypes.Fault { return e.faults.List() }

// SetFault toggles/tunes a fault.
func (e *Engine) SetFault(name string, enabled *bool, intensity *float64) (apitypes.Fault, error) {
	return e.faults.Set(name, enabled, intensity)
}

// Stats returns the full rolling snapshot.
func (e *Engine) Stats() apitypes.Stats {
	e.mu.Lock()
	running := make(map[string]bool, len(e.runners))
	for name := range e.runners {
		running[name] = true
	}
	sts := make([]*scenarioStats, 0, len(e.order))
	for _, name := range e.order {
		if st := e.stats[name]; st != nil {
			sts = append(sts, st)
		}
	}
	e.mu.Unlock()

	out := apitypes.Stats{Timestamp: time.Now()}
	var tot apitypes.ScenarioStats
	tot.Name = "total"
	var active int
	var winErrTot, winTrTot uint64
	for _, s := range sts {
		snap := s.snapshot()
		snap.Running = running[snap.Name] // single source of truth: runner-map presence
		out.Scenarios = append(out.Scenarios, snap)
		tot.TracesEmitted += snap.TracesEmitted
		tot.SpansEmitted += snap.SpansEmitted
		tot.LogsEmitted += snap.LogsEmitted
		tot.MetricsEmitted += snap.MetricsEmitted
		tot.TracesDropped += snap.TracesDropped
		tot.Errors += snap.Errors
		tot.CurrentRPS += snap.CurrentRPS
		we, wt := s.windowCounts()
		winErrTot += we
		winTrTot += wt
		if snap.Running {
			active++
		}
	}
	tot.Running = active > 0
	if winTrTot > 0 {
		tot.ErrorRate = float64(winErrTot) / float64(winTrTot)
	}
	out.Totals = tot
	return out
}

// Status returns daemon health/config.
func (e *Engine) Status() apitypes.Status {
	e.mu.Lock()
	active := len(e.runners)
	e.mu.Unlock()
	proto := e.cfg.Protocol
	if proto == "" {
		proto = "http"
	}
	return apitypes.Status{
		Version:       e.version,
		StartedAt:     e.startedAt,
		UptimeSeconds: time.Since(e.startedAt).Seconds(),
		Endpoint:      e.cfg.Endpoint,
		Protocol:      proto,
		KeyMode:       e.cfg.KeyMode(),
		MetricDataset: e.cfg.MetricDataset,
		ActiveCount:   active,
	}
}

// Shutdown stops the sampler, all scenarios, and the emitter.
func (e *Engine) Shutdown(ctx context.Context) error {
	e.samplerCancel()
	<-e.samplerDone

	e.mu.Lock()
	rs := make([]*runner, 0, len(e.runners))
	for name, r := range e.runners {
		rs = append(rs, r)
		delete(e.runners, name)
	}
	e.mu.Unlock()
	for _, r := range rs {
		r.cancel()
	}
	for _, r := range rs {
		<-r.done
	}
	return e.emitter.Shutdown(ctx)
}

// --- internals ---

func (e *Engine) info(name string) apitypes.ScenarioInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.infoLocked(name)
}

func (e *Engine) infoLocked(name string) apitypes.ScenarioInfo {
	sc := e.scen[name]
	info := apitypes.ScenarioInfo{Name: name}
	if sc != nil {
		info.Description = sc.Description()
	}
	if r, ok := e.runners[name]; ok {
		info.Running = true
		info.Knobs = *r.knobs.Load()
	} else if k, ok := e.lastKnobs[name]; ok {
		info.Knobs = k
	} else {
		info.Knobs = apitypes.DefaultKnobs()
	}
	return info
}

func (e *Engine) statsForLocked(name string) *scenarioStats {
	if st := e.stats[name]; st != nil {
		return st
	}
	st := newScenarioStats(name)
	e.stats[name] = st
	return st
}

func (e *Engine) runLoop(ctx context.Context, r *runner) {
	defer close(r.done)
	rng := rand.New(rand.NewPCG(e.baseSeed, seedFor(r.sc.Name())))
	t := time.NewTicker(tickInterval)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			k := *r.knobs.Load()
			rate := k.RPS
			if k.Diurnal {
				rate *= diurnalFactor(now)
			}
			n := poisson(rng, rate*tickInterval.Seconds())
			for i := 0; i < n; i++ {
				gc := scenarios.GenContext{Now: now, Rand: rng, Knobs: k, Faults: e.faults}
				tr := r.sc.Generate(gc)
				if tr == nil || tr.Root == nil {
					continue
				}
				// Head sampling: drop whole traces below the sampling rate.
				if k.SamplingRate < 1.0 && rng.Float64() > k.SamplingRate {
					r.stats.recordDropped()
					continue
				}
				// Anchor so the latest span (incl. detached async flows) ends at
				// wall-clock now — no future timestamps.
				tr.Shift(now.Sub(tr.LatestEnd()))
				rootMs := float64(tr.Root.Duration) / float64(time.Millisecond)
				c := e.emitter.EmitTrace(context.Background(), tr)
				r.stats.record(rootMs, tr.HasError(), c)
			}
		}
	}
}

func (e *Engine) runSampler(ctx context.Context) {
	defer close(e.samplerDone)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			e.mu.Lock()
			sts := make([]*scenarioStats, 0, len(e.stats))
			for _, name := range e.order {
				if st := e.stats[name]; st != nil {
					sts = append(sts, st)
				}
			}
			active := len(e.runners)
			e.mu.Unlock()
			for _, s := range sts {
				s.sample(now)
			}
			if active > 0 {
				e.emitGauges()
			}
		}
	}
}

// emitGauges drives USE-style resource gauges that move with active faults.
// Service names are hardcoded to the ntier topology (the only scenario with
// infra-style gauges). Runs only on the single sampler goroutine.
func (e *Engine) emitGauges() {
	const baseMem = 320e6 // ~320 MB baseline
	if leak, on := e.faults.Active(scenarios.FaultMemoryLeak); on {
		e.gauge.memLeak += leak * 6e6 // ~6 MB/s per intensity unit
	} else if e.gauge.memLeak > 0 {
		e.gauge.memLeak *= 0.9 // decay back toward baseline when cleared
	}
	mem := baseMem + e.gauge.memLeak + e.grng.Float64()*15e6
	e.emitter.RecordGauge("checkout-api", obssemconv.MetricProcessMemory, mem,
		[]attribute.KeyValue{attribute.String(obssemconv.K8sNamespaceName, "shop")})

	const baseLag = 25
	if lag, on := e.faults.Active(scenarios.FaultKafkaLag); on {
		e.gauge.kafLag += lag * 40 // messages/s of growing lag per intensity unit
	} else if e.gauge.kafLag > 0 {
		e.gauge.kafLag -= 120
		if e.gauge.kafLag < 0 {
			e.gauge.kafLag = 0
		}
	}
	e.emitter.RecordGauge("fulfillment", obssemconv.MetricKafkaConsumerLag, baseLag+e.gauge.kafLag,
		[]attribute.KeyValue{attribute.String(obssemconv.MessagingDestinationName, "orders")})
}

func normalizeKnobs(k *apitypes.Knobs) {
	if k.RPS < 0 {
		k.RPS = 0
	}
	if k.SamplingRate < 0 {
		k.SamplingRate = 0
	}
	if k.SamplingRate > 1 {
		k.SamplingRate = 1
	}
	if k.ErrorIntensity < 0 {
		k.ErrorIntensity = 0
	}
}

func seedFor(name string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(name))
	return h.Sum64()
}
