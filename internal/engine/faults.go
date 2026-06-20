package engine

import (
	"fmt"
	"math"
	"sync/atomic"

	"github.com/austin/datagen/internal/apitypes"
	"github.com/austin/datagen/internal/scenarios"
)

// fault is one live-toggleable failure mode. Values are atomic so scenario
// goroutines can read them lock-free on every request.
type fault struct {
	def       scenarios.FaultDef
	enabled   atomic.Bool
	intensity atomic.Uint64 // float64 bits
}

// FaultRegistry holds the fixed fault catalog and implements
// scenarios.FaultView. The map is built once and never mutated structurally, so
// only the per-fault atomics need synchronization.
type FaultRegistry struct {
	order []string
	m     map[string]*fault
}

// NewFaultRegistry builds the registry from the scenario fault catalog, all
// disabled with a default intensity of 1.
func NewFaultRegistry() *FaultRegistry {
	fr := &FaultRegistry{m: map[string]*fault{}}
	for _, d := range scenarios.FaultCatalog() {
		f := &fault{def: d}
		f.intensity.Store(math.Float64bits(1.0))
		fr.m[d.Name] = f
		fr.order = append(fr.order, d.Name)
	}
	return fr
}

// Active implements scenarios.FaultView: returns the intensity if the fault is
// enabled, else (0, false).
func (fr *FaultRegistry) Active(name string) (float64, bool) {
	f := fr.m[name]
	if f == nil || !f.enabled.Load() {
		return 0, false
	}
	return math.Float64frombits(f.intensity.Load()), true
}

// Set toggles and/or tunes a fault and returns its new state.
func (fr *FaultRegistry) Set(name string, enabled *bool, intensity *float64) (apitypes.Fault, error) {
	f := fr.m[name]
	if f == nil {
		return apitypes.Fault{}, fmt.Errorf("unknown fault %q", name)
	}
	if enabled != nil {
		f.enabled.Store(*enabled)
	}
	if intensity != nil {
		f.intensity.Store(math.Float64bits(*intensity))
	}
	return fr.view(f), nil
}

// List returns all faults in catalog order.
func (fr *FaultRegistry) List() []apitypes.Fault {
	out := make([]apitypes.Fault, 0, len(fr.order))
	for _, name := range fr.order {
		out = append(out, fr.view(fr.m[name]))
	}
	return out
}

func (fr *FaultRegistry) view(f *fault) apitypes.Fault {
	return apitypes.Fault{
		Name:        f.def.Name,
		Description: f.def.Description,
		Enabled:     f.enabled.Load(),
		Intensity:   math.Float64frombits(f.intensity.Load()),
	}
}
