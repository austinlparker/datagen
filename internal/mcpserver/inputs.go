package mcpserver

// emptyInput is the input type for tools that take no arguments. Using a struct
// (rather than `any`) gives the tool a proper empty object input schema.
type emptyInput struct{}

// startScenarioInput is the typed input for start_scenario. Pointer fields are
// optional: when omitted the daemon's default knobs apply.
type startScenarioInput struct {
	Name           string             `json:"name" jsonschema:"scenario to start: ntier-web, llmagent, fanout-query, graphql-gateway, or ci-pipeline"`
	RPS            *float64           `json:"rps,omitempty" jsonschema:"baseline target requests per second"`
	SamplingRate   *float64           `json:"sampling_rate,omitempty" jsonschema:"head sampling fraction 0..1 of traces actually exported"`
	ErrorIntensity *float64           `json:"error_intensity,omitempty" jsonschema:"multiplier on baseline error rates (1.0 = normal, 0 = none, 3 = triple)"`
	Diurnal        *bool              `json:"diurnal,omitempty" jsonschema:"apply the time-of-day traffic curve on top of rps"`
	Params         map[string]float64 `json:"params,omitempty" jsonschema:"scenario-specific tunables, e.g. {\"width\": 2000} to set fan-out / list / test-case count for fanout-query, graphql-gateway, ci-pipeline"`
}

// stopScenarioInput is the typed input for stop_scenario.
type stopScenarioInput struct {
	Name string `json:"name" jsonschema:"scenario to stop: ntier-web, llmagent, fanout-query, graphql-gateway, or ci-pipeline"`
}

// setKnobsInput is the typed input for set_knobs. Only non-nil fields are
// applied as a partial update; omitted fields are left unchanged.
type setKnobsInput struct {
	Name           string             `json:"name" jsonschema:"scenario whose knobs to adjust: ntier-web, llmagent, fanout-query, graphql-gateway, or ci-pipeline"`
	RPS            *float64           `json:"rps,omitempty" jsonschema:"baseline target requests per second"`
	SamplingRate   *float64           `json:"sampling_rate,omitempty" jsonschema:"head sampling fraction 0..1 of traces actually exported"`
	ErrorIntensity *float64           `json:"error_intensity,omitempty" jsonschema:"multiplier on baseline error rates (1.0 = normal, 0 = none, 3 = triple)"`
	Diurnal        *bool              `json:"diurnal,omitempty" jsonschema:"apply the time-of-day traffic curve on top of rps"`
	Params         map[string]float64 `json:"params,omitempty" jsonschema:"scenario-specific tunables merged key-by-key, e.g. {\"width\": 2000} for fan-out / list / test-case count"`
}

// setFaultInput is the typed input for set_fault. Only non-nil fields are
// applied; omitted fields are left unchanged.
type setFaultInput struct {
	Name      string   `json:"name" jsonschema:"fault to set: latency-spike, error-burst, bad-version-failure, db-slow, llm-rate-limit, kafka-consumer-lag, or memory-leak"`
	Enabled   *bool    `json:"enabled,omitempty" jsonschema:"whether the fault is active"`
	Intensity *float64 `json:"intensity,omitempty" jsonschema:"fault-specific 0..N dial (probability, latency multiplier, or ramp rate)"`
}
