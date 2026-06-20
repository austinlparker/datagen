# datagen

A fast, realistic OpenTelemetry data generator for a local Honeycomb instance.

`datagen` emits believable OTLP **traces, metrics, and logs** for whole-application
scenarios (an n-tier web app, a GenAI agent) and ships them to your local
Honeycomb ingest (shepherd). It's built to be driven two ways from the same
running daemon: a small **TUI** for working in tmux, and a **headless control
API** (REST/JSON + an MCP server) so an AI agent can run scenarios, flip faults,
and turn knobs without a human in the loop.

Realism is the point. Traces are the source of truth; metrics and logs are
*derived* from each trace, so the three signals join in Honeycomb exactly like a
properly instrumented app.

## Architecture

```
            ┌─────────── datagen daemon (owns all state) ───────────┐
 TUI ──────▶│  control API (REST/JSON + SSE)                         │
 ctl ──────▶│  ┌────────┐   ┌──────────────┐   ┌──────────────────┐ │──▶ OTLP/HTTP
 MCP ──────▶│  │ engine │──▶│  scenarios   │──▶│ emit (OTel SDK)   │ │   localhost:8082
 agent ────▶│  │ knobs  │   │ ntier/llm    │   │ traces+metrics+log│ │   (shepherd)
            │  │ faults │   └──────────────┘   └──────────────────┘ │
            └───────────────────────────────────────────────────────┘
```

- **`datagen`** (no subcommand) — opens the Bubble Tea control TUI. It
  **auto-starts a background daemon** if one isn't already running, so this is
  the only command you normally type.
- **`datagen mcp`** — an MCP (stdio) server so Claude Code / any MCP client can
  drive the daemon as tools. Also auto-starts the daemon if needed.
- **`datagen daemon`** — runs the engine + control API explicitly (for headless
  servers/CI, or when you want custom flags). The auto-spawn path invokes this.
- **`datagen ctl …`** — curl-equivalent CLI for scripting (incl. `ctl shutdown`).

The daemon is the single source of truth and **outlives whatever started it**
(it's launched detached). The TUI, `ctl`, the MCP server, and any AI agent are
all clients of the same control API — so Claude can change scenarios, knobs, and
faults *while your TUI is open*, and the TUI reflects it on the next refresh.
There's no separate "start the daemon" step.

## Why the data looks real

- **Latency** is sampled per span from a log-normal body parameterized by
  (p50, p99) with an occasional Pareto tail; parent duration *emerges* from child
  fan-out, so end-to-end tail amplification is genuine, not hardcoded.
- **Metrics are derived from traces** (the spanmetrics principle): each span
  feeds RED duration histograms fed the exact sampled latencies, with
  **exemplars** carrying `trace_id`/`span_id` for metric→trace navigation.
- **Logs are span-correlated**: emitted within the span context so the SDK stamps
  `trace_id`/`span_id`, with a realistic severity mix concentrated on errors.
- **Cardinality is deliberate**: a Zipfian user pool, bounded regions/pods, and a
  weighted version rollout including a low-traffic **"bad" `service.version`** so
  BubbleUp has something to find when you flip the bad-version fault.
- **Traffic** follows a time-of-day diurnal curve with Poisson per-tick arrivals.
- **Semconv** uses the current stable v1.42 names (`http.request.method`,
  `db.query.text`, …) and the GenAI conventions (`gen_ai.*`), centralized in one
  package so a convention bump is a one-file change.

## Build

```sh
go build -o bin/datagen ./cmd/datagen
```

Requires Go 1.26+.

## Quick start

The daemon needs your local Honeycomb **ingest key** (`x-honeycomb-team`). Put
it in a `.env` (gitignored) — every command auto-loads it:

```sh
echo 'HONEYCOMB_API_KEY=<your-local-ingest-key>' > .env
```

Then just run the TUI; the daemon starts itself in the background:

```sh
./bin/datagen                # opens the TUI; auto-starts a detached daemon
```

Or script it (the daemon is still auto-started for the TUI/MCP paths; `ctl`
talks to whatever daemon is up):

```sh
./bin/datagen ctl start ntier-web --rps 20 --sampling 0.5
./bin/datagen ctl start llmagent
./bin/datagen ctl stats
./bin/datagen ctl fault bad-version-failure --on --intensity 0.4
./bin/datagen ctl knobs ntier-web --error 3
./bin/datagen ctl stop ntier-web
./bin/datagen ctl shutdown    # stop the daemon
```

For a headless/long-lived daemon with custom flags (auto-running both scenarios):

```sh
./bin/datagen daemon --autostart ntier-web,llmagent
```

By default the daemon targets `localhost:8082` (shepherd OTLP/HTTP) with no TLS.
Point it elsewhere with `--endpoint`/`--protocol`/`--insecure`.

## Daemon flags

| Flag | Default | Purpose |
|------|---------|---------|
| `--listen` | `127.0.0.1:7777` | control API address |
| `--endpoint` | `localhost:8082` | OTLP endpoint (host:port, no scheme) |
| `--protocol` | `http` | OTLP protocol |
| `--insecure` | `true` | plaintext OTLP (local shepherd) |
| `--api-key` | `$HONEYCOMB_API_KEY` | Honeycomb ingest key (`x-honeycomb-team`) |
| `--metric-dataset` | `datagen-metrics` | `x-honeycomb-dataset` for metrics |
| `--dataset` | _(none)_ | Classic-mode dataset for traces/logs |
| `--environment` | `datagen-dev` | `deployment.environment.name` |
| `--namespace` | `datagen` | `service.namespace` |
| `--key-mode` | _(auto)_ | force `classic`/`environments` (default: detect by key length) |
| `--seed` | `1` | RNG seed for reproducible data |
| `--autostart` | _(none)_ | scenarios to start immediately |
| `--metric-interval` | `10s` | metric export interval |

Key routing: in **Environments** mode (22/23-char key) traces and logs route by
`service.name`; metrics always carry the metric dataset header. **Classic**
(32-char key) puts a dataset header on every signal. The daemon auto-detects by
key length.

## Scenarios

| Name | Shape | Spans/trace |
|------|-------|-------------|
| `ntier-web` | frontend → checkout-api → inventory/pricing/product-catalog → Postgres/Redis, plus an async Kafka order→fulfillment flow (separate linked trace). Browse/cart/checkout funnel (≈70/20/10). | ~6 |
| `llmagent` | GenAI agent loop: `invoke_agent` → `plan` → `chat` (tool_use) → `execute_tool` → RAG (`embeddings` + vector search) → `chat` (end_turn). Token-driven latency, prompt-cache attributes, retried 429s. | ~6 |
| `fanout-query` | Scatter-gather distributed query: `query-frontend` → `query-broker`s → **N parallel `segment-worker` scans** → merge. Parallel, so root latency = the *slowest* segment (straggler); partial segment failures degrade/fail the query. | ~width (hundreds–thousands) |
| `graphql-gateway` | GraphQL feed query → list resolver (N posts) → **per-item author resolvers → DB (the N+1 anti-pattern)**; ~30% use a batching dataloader instead. | ~2–3×width |
| `ci-pipeline` | CI run: checkout → build (compile/link/package) → **test (parallel shards × many cases)** → deploy. Flaky tests fail shards and gate deploy; long-lived root. | ~width |

## Knobs (live, per scenario)

| Knob | Meaning |
|------|---------|
| `rps` | baseline requests/sec (modulated by the diurnal curve) |
| `sampling_rate` | head sampling 0..1 — fraction of traces actually exported |
| `error_intensity` | multiplier on every scenario's baseline error rates |
| `diurnal` | apply the time-of-day traffic curve |
| `params.width` | fan-out size for `fanout-query` (segments), `graphql-gateway` (feed size), `ci-pipeline` (test cases). Unset = randomized per request. |

Set a param via ctl (`--param key=value`, repeatable) or MCP (`params` object):

```sh
./bin/datagen ctl start fanout-query --rps 2 --param width=2000
./bin/datagen ctl knobs fanout-query --param width=500     # live resize
```

## Faults (live, global toggles)

| Fault | Effect |
|-------|--------|
| `latency-spike` | multiply span latencies (intensity = extra multiplier) |
| `error-burst` | raise error rates across all spans |
| `bad-version-failure` | the canary `service.version` fails more — BubbleUp gold |
| `db-slow` | slow database spans specifically |
| `llm-rate-limit` | inject retried 429s into LLM calls (intensity = probability) |
| `kafka-consumer-lag` | ramp the Kafka consumer-lag gauge |
| `memory-leak` | ramp a service's memory-usage gauge |

## Control API (REST/JSON)

All endpoints are plain JSON over HTTP — curl them directly.

```
GET  /v1/status
GET  /v1/scenarios
POST /v1/scenarios/{name}/start      body: {"knobs": {...}}        (knobs optional)
POST /v1/scenarios/{name}/stop
POST /v1/scenarios/{name}/knobs      body: {"rps":20,"sampling_rate":0.5}  (partial)
GET  /v1/stats
GET  /v1/stats/stream                Server-Sent Events, one Stats snapshot/sec
GET  /v1/faults
POST /v1/faults/{name}               body: {"enabled":true,"intensity":0.4}
POST /v1/shutdown                    stop the daemon gracefully
```

```sh
curl -s localhost:7777/v1/scenarios | jq
curl -s -XPOST localhost:7777/v1/scenarios/ntier-web/start -d '{"knobs":{"rps":30,"sampling_rate":1,"error_intensity":1,"diurnal":true}}'
curl -s localhost:7777/v1/stats/stream
```

## Driving it from an AI agent (MCP)

`datagen mcp` runs an MCP server over stdio that proxies to the daemon's control
API, auto-starting the daemon if it isn't already up. Point your MCP client at
it — no separate setup needed:

```json
{
  "mcpServers": {
    "datagen": { "command": "/path/to/bin/datagen", "args": ["mcp"] }
  }
}
```

Because everything shares one daemon, an agent can drive scenarios/knobs/faults
while you watch a `datagen` TUI in another pane. Tools: `list_scenarios`,
`start_scenario`, `stop_scenario`, `set_knobs`, `get_status`, `get_stats`,
`list_faults`, `set_fault`.

## Layout

```
cmd/datagen/         entrypoint (cobra: root=TUI | daemon | ctl | mcp)
internal/
  apitypes/          shared control-plane JSON contract
  obssemconv/        centralized semantic-convention attribute keys
  model/             backend-agnostic telemetry model + latency/cardinality samplers
  emit/              OTel SDK emitter (traces+metrics+logs), Honeycomb routing
  engine/            scenario scheduler, knobs, faults, rate, stats
  scenarios/         Scenario interface + builder + ntier-web + llmagent
  daemon/            REST/JSON + SSE server, lifecycle
  client/            typed Go client for the control API (used by ctl + tui)
  tui/               Bubble Tea v2 control panel
  mcpserver/         MCP stdio server
```
