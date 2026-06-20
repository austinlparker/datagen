package model

import (
	"fmt"
	"math"
	"math/rand/v2"
)

// Weighted is a generic weighted-choice pool. Bounded, deliberate cardinality
// is what makes synthetic data queryable: a few values dominate, a "bad" value
// can be made to misbehave so BubbleUp has something to find.
type Weighted[T any] struct {
	items   []T
	weights []float64
	total   float64
}

// NewWeighted builds a pool. items and weights must be the same length.
func NewWeighted[T any](items []T, weights []float64) Weighted[T] {
	w := Weighted[T]{items: items, weights: weights}
	for _, x := range weights {
		w.total += x
	}
	return w
}

// Pick returns a weighted-random item.
func (w Weighted[T]) Pick(r *rand.Rand) T {
	if len(w.items) == 0 {
		var zero T
		return zero
	}
	target := r.Float64() * w.total
	for i, x := range w.weights {
		target -= x
		if target <= 0 {
			return w.items[i]
		}
	}
	return w.items[len(w.items)-1]
}

// Version is one deployed service version. Marking one Bad lets faults target it
// so failures correlate to a dimension (the highest-leverage demo detail).
type Version struct {
	Tag string
	Bad bool
}

// Dimensions holds the bounded attribute pools shared across a scenario's
// requests, plus a skewed user population.
type Dimensions struct {
	UserPoolSize int
	UserSkew     float64 // >1 concentrates traffic on a few users (Zipf-like)
	Regions      Weighted[string]
	Versions     Weighted[Version]
	Pods         []string
	Products     Weighted[string]
}

// DefaultDimensions returns a realistic default population for web-style
// scenarios, including a low-weight "bad" version v2.1.0.
func DefaultDimensions() Dimensions {
	return Dimensions{
		UserPoolSize: 5000,
		UserSkew:     2.2,
		Regions: NewWeighted(
			[]string{"us-east-1", "us-west-2", "eu-west-1", "eu-central-1", "ap-southeast-2", "ap-northeast-1"},
			[]float64{40, 22, 15, 10, 8, 5},
		),
		Versions: NewWeighted(
			[]Version{{Tag: "v2.0.4"}, {Tag: "v2.1.0", Bad: true}, {Tag: "v1.9.7"}},
			[]float64{70, 20, 10},
		),
		Pods: []string{"pod-7f9c-aa", "pod-7f9c-bb", "pod-7f9c-cc", "pod-5d21-dd", "pod-5d21-ee"},
		Products: NewWeighted(
			[]string{"OLJCESPC7Z", "66VCHSJNUP", "1YMWWN1N4O", "L9ECAV7KIM", "2ZYFJ3GM2N", "0PUK6V6EV0", "9SIQT8TOJO"},
			[]float64{30, 20, 15, 12, 10, 8, 5},
		),
	}
}

// UserID picks a user with a power-law skew so a small set of users generate a
// disproportionate share of traffic.
func (d Dimensions) UserID(r *rand.Rand) string {
	n := d.UserPoolSize
	if n <= 0 {
		n = 1000
	}
	skew := d.UserSkew
	if skew <= 0 {
		skew = 2.0
	}
	idx := int(float64(n) * math.Pow(r.Float64(), skew))
	if idx >= n {
		idx = n - 1
	}
	return fmt.Sprintf("user_%05d", idx)
}

// Pod returns a random pod from the bounded set.
func (d Dimensions) Pod(r *rand.Rand) string {
	if len(d.Pods) == 0 {
		return "pod-unknown"
	}
	return d.Pods[r.IntN(len(d.Pods))]
}
