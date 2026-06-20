// Package mcpserver exposes the datagen daemon's control API to an AI agent as
// an MCP (Model Context Protocol) stdio server. It is a thin proxy: every tool
// handler forwards to the daemon over the shared HTTP client and returns the
// daemon's response as JSON text content. No engine logic lives here.
package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/austin/datagen/internal/apitypes"
	"github.com/austin/datagen/internal/client"
)

// Serve builds an MCP server that proxies tool calls to the daemon at addr and
// runs it over stdio until ctx is cancelled or stdin closes.
func Serve(ctx context.Context, addr string) error {
	c := client.New(addr)
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "datagen",
		Version: "0.1.0",
	}, nil)
	registerTools(srv, c)
	return srv.Run(ctx, &mcp.StdioTransport{})
}

// registerTools wires every tool handler to the daemon client.
func registerTools(srv *mcp.Server, c *client.Client) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_scenarios",
		Description: "List all telemetry scenarios (ntier-web, llmagent, fanout-query, graphql-gateway, ci-pipeline) with their running state and current knobs (rps, sampling_rate, error_intensity, diurnal, params).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
		out, err := c.Scenarios()
		return jsonResult(out, err)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "start_scenario",
		Description: "Start a telemetry scenario by name (ntier-web, llmagent, fanout-query, graphql-gateway, ci-pipeline). Optionally override knobs and scenario params (e.g. params.width to size fan-out/list/test count); omitted knobs use defaults. Returns the scenario's resulting state.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in startScenarioInput) (*mcp.CallToolResult, any, error) {
		var knobs *apitypes.Knobs
		if in.RPS != nil || in.SamplingRate != nil || in.ErrorIntensity != nil || in.Diurnal != nil || in.Params != nil {
			k := apitypes.DefaultKnobs()
			if in.RPS != nil {
				k.RPS = *in.RPS
			}
			if in.SamplingRate != nil {
				k.SamplingRate = *in.SamplingRate
			}
			if in.ErrorIntensity != nil {
				k.ErrorIntensity = *in.ErrorIntensity
			}
			if in.Diurnal != nil {
				k.Diurnal = *in.Diurnal
			}
			k.Params = in.Params
			knobs = &k
		}
		out, err := c.Start(in.Name, knobs)
		return jsonResult(out, err)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "stop_scenario",
		Description: "Stop a running telemetry scenario by name (ntier-web or llmagent). Returns the scenario's resulting state.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in stopScenarioInput) (*mcp.CallToolResult, any, error) {
		out, err := c.Stop(in.Name)
		return jsonResult(out, err)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "set_knobs",
		Description: "Adjust the live knobs of a scenario by name. Only the fields you provide are changed (rps, sampling_rate, error_intensity, diurnal, params); params merge key-by-key (e.g. params.width to resize fan-out/list/test count). Works on stopped scenarios too (remembered for next start). Returns the full knobs after the update.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in setKnobsInput) (*mcp.CallToolResult, any, error) {
		patch := apitypes.KnobsPatch{
			RPS:            in.RPS,
			SamplingRate:   in.SamplingRate,
			ErrorIntensity: in.ErrorIntensity,
			Diurnal:        in.Diurnal,
			Params:         in.Params,
		}
		out, err := c.SetKnobs(in.Name, patch)
		return jsonResult(out, err)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_status",
		Description: "Get the daemon's overall health and configuration: version, uptime, OTLP endpoint, protocol, key mode, metric dataset, and the number of active scenarios.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
		out, err := c.Status()
		return jsonResult(out, err)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_stats",
		Description: "Get a snapshot of telemetry output stats: per-scenario and total traces/spans/logs/metrics emitted, drops, errors, current RPS, p50/p99 latency, and error rate.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
		out, err := c.Stats()
		return jsonResult(out, err)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_faults",
		Description: "List all injectable fault modes (latency-spike, error-burst, bad-version-failure, db-slow, llm-rate-limit, kafka-consumer-lag, memory-leak) with their enabled state and intensity.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
		out, err := c.Faults()
		return jsonResult(out, err)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "set_fault",
		Description: "Enable, disable, or tune a fault by name. Only the fields you provide are changed (enabled, intensity); omitted fields are left untouched. Returns the fault's resulting state.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in setFaultInput) (*mcp.CallToolResult, any, error) {
		out, err := c.SetFault(in.Name, apitypes.SetFaultRequest{
			Enabled:   in.Enabled,
			Intensity: in.Intensity,
		})
		return jsonResult(out, err)
	})
}

// jsonResult turns a client call's result into an MCP tool result. A non-nil
// client error is returned as a regular error, which the SDK packs into a
// CallToolResult with IsError=true. On success the value is marshalled to
// indented JSON and returned as a single text content block.
func jsonResult(v any, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		return nil, nil, err
	}
	b, mErr := json.MarshalIndent(v, "", "  ")
	if mErr != nil {
		return nil, nil, fmt.Errorf("marshalling result: %w", mErr)
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(b)}},
	}, nil, nil
}
