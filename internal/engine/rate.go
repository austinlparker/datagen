package engine

import (
	"math"
	"math/rand/v2"
	"time"
)

// diurnalFactor returns a traffic multiplier for the time of day: a smooth
// daily wave peaking mid-afternoon and troughing overnight, dampened on
// weekends. Always positive.
func diurnalFactor(t time.Time) float64 {
	h := float64(t.Hour()) + float64(t.Minute())/60
	f := 1 + 0.6*math.Sin(2*math.Pi*(h-8)/24)
	if wd := t.Weekday(); wd == time.Saturday || wd == time.Sunday {
		f *= 0.7
	}
	if f < 0.15 {
		f = 0.15
	}
	return f
}

// poisson draws from a Poisson distribution with the given mean. Knuth's method
// for small means; a normal approximation for large ones (keeps per-tick cost
// bounded at high RPS).
func poisson(r *rand.Rand, lambda float64) int {
	if lambda <= 0 {
		return 0
	}
	if lambda > 30 {
		v := int(math.Round(lambda + math.Sqrt(lambda)*r.NormFloat64()))
		if v < 0 {
			return 0
		}
		return v
	}
	l := math.Exp(-lambda)
	k := 0
	p := 1.0
	for {
		k++
		p *= r.Float64()
		if p <= l {
			break
		}
	}
	return k - 1
}
