package model

import (
	"math"
	"math/rand/v2"
	"time"
)

// LatencyDist describes a span's self-time distribution. Realistic latency is a
// log-normal body (most requests) with an occasional heavy Pareto tail (GC
// pauses, cold starts, retries). Parameterizing by (p50, p99) instead of
// (mean, stddev) is how engineers actually think about latency.
type LatencyDist struct {
	P50      time.Duration
	P99      time.Duration
	TailProb float64       // fraction of samples that get a Pareto tail multiplier (e.g. 0.01)
	TailMax  time.Duration // hard cap so a synthetic tail never produces an absurd value
}

// z99 is the standard-normal quantile for the 99th percentile.
const z99 = 2.326

// Sample draws one self-time from the distribution using the provided RNG.
func (d LatencyDist) Sample(r *rand.Rand) time.Duration {
	p50 := float64(d.P50)
	if p50 <= 0 {
		p50 = float64(time.Millisecond)
	}
	p99 := float64(d.P99)
	if p99 <= p50 {
		p99 = p50 * 3
	}

	mu := math.Log(p50)
	sigma := (math.Log(p99) - math.Log(p50)) / z99
	v := math.Exp(mu + sigma*r.NormFloat64())

	if d.TailProb > 0 && r.Float64() < d.TailProb {
		// Pareto(alpha=2) tail multiplier: factor = U^(-1/alpha), U in (0,1].
		u := r.Float64()
		if u < 1e-6 {
			u = 1e-6
		}
		v *= math.Pow(u, -0.5)
	}

	out := time.Duration(v)
	if out < 0 {
		out = 0
	}
	if d.TailMax > 0 && out > d.TailMax {
		out = d.TailMax
	}
	return out
}

// MS is a convenience for declaring distributions inline.
func MS(n int) time.Duration { return time.Duration(n) * time.Millisecond }

// Dist builds a LatencyDist from p50/p99 in milliseconds with a sane default
// tail (1% of samples, capped at 20x p99).
func Dist(p50ms, p99ms int) LatencyDist {
	return LatencyDist{
		P50:      MS(p50ms),
		P99:      MS(p99ms),
		TailProb: 0.01,
		TailMax:  MS(p99ms) * 20,
	}
}
