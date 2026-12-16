# Architecture

Part of the [OTEL swissknife design](DESIGN.md). Section numbers match the design index; **[guess]** marks assumptions still to confirm.

## 1. What it is

OTEL swissknife is a single Go binary you drop into the middle of an OTLP flow. Exporters (SDKs, collectors, agents) point at it instead of their real backend. It:

1. Receives OTLP traces, metrics and logs over gRPC and HTTP.
2. Forwards every request, unchanged in content, to one or more downstream OTLP destinations (fan-out).
3. Counts what passes (calls, items, bytes, errors, latency) per signal, per client and per destination.
4. Captures a subset of the data, selected by filter rules on type and attributes, into bounded in-memory buffers.
5. Serves a web UI with a debug screen per signal, live throughput charts, capture management and a browser for captured data.

It is a troubleshooting tool, not a Collector distribution: no processors and no component framework. The live flow is forwarded unchanged; editing happens only on captured copies that you choose to resend (section 3b). Non-goals for v1: long-term storage, multi-tenant auth.

Target environments: a developer laptop, Docker, Kubernetes as a sidecar next to an app or collector, and Kubernetes as a standalone Deployment acting as a gateway.

```
 SDK / collector ──OTLP──▶ ┌──────────────── otel-swissknife ────────────────┐ ──OTLP──▶ backend A
                           │ receivers → pipeline ─┬→ forwarder (dest A)     │ ──OTLP──▶ backend B
                           │                       ├→ stats                  │
                           │                       └→ capture → store        │
                           │            API + web UI (:8080, configurable)   │
                           └─────────────────────────────────────────────────┘
```

## 2. Components

| Package (proposed) | Responsibility |
|---|---|
| `cmd/otel-swissknife` | main: load config, wire components, signal handling, graceful shutdown |
| `internal/config` | YAML config + flags + env overrides, validation |
| `internal/receiver` | OTLP gRPC server (:4317) and HTTP server (:4318, protobuf and JSON, gzip) |
| `internal/model` | Signal enum, per-item `View` over the OTLP protobuf structs, item walkers/counters *(exists)* |
| `internal/pipeline` | Takes a decoded request plus request metadata, creates the request record (see 2.5) and hands it to stats, capture and forwarders |
| `internal/forwarder` | One sender per destination with its own queue, retry and protocol (gRPC or HTTP) |
| `internal/stats` | Counters and rolling time series for the UI |
| `internal/selfobs` | The proxy's own logs and metrics (7b) |
| `internal/capture` | Filter rules (`filter.go`, exists), capture sessions with limits, live tail |
| `internal/store` | In-memory ring buffers, optional on-disk persistence, indexes for the browser |
| `internal/api` | REST + SSE JSON API used by the UI |
| `web/` + `internal/ui` | Front-end source and `go:embed` of the built assets |

### 2.1 Receivers

- gRPC: implement the `TraceService`, `MetricsService` and `LogsService` servers from `go.opentelemetry.io/proto/otlp` on one `grpc.Server`. Accept gzip. Raise `MaxRecvMsgSize` for bulk exports (default 64 MiB).
- HTTP: `POST /v1/traces`, `/v1/metrics`, `/v1/logs`; `Content-Type: application/x-protobuf` or `application/json`; `Content-Encoding: gzip`. Respond in the same encoding, per the OTLP spec.
- Request metadata kept for stats and the browser: transport, peer address, user-agent, received time, payload bytes, and **request headers / gRPC metadata** so you can see what the exporter actually sent (auth headers shown redacted by default, e.g. `authorization: Bearer ****`; configurable list of headers to show in full).
- Partial success: the response to the client reflects the forwarding policy (see 2.3).
- Max request size configurable (default 64 MiB, to allow bulk exports) **[guess]**.

Decision (confirmed): standalone tool, not a Collector distribution. The code works on the generated OTLP protobuf types (`go.opentelemetry.io/proto/otlp`) directly, which keeps the original bytes and fields intact and avoids the Collector's component framework. Queue and retry logic is ours.

### 2.2 Pipeline

For each received request:

1. Decode once into the OTLP protobuf request; keep the raw bytes too.
2. `stats.Record(signal, meta, counts)` (cheap, synchronous).
3. Create the request record (2.5), then send to every destination whose signal set includes it. Forwarders reuse the inbound protobuf bytes when possible, so a bulk request is not re-marshalled.
4. `capture.Offer(signal, data, meta)`: every active capture session evaluates its filter. Matching is done on a bounded worker pool fed by a channel; if the channel is full the offer is dropped and counted (`capture_dropped`), so capture never slows forwarding.

The hot path (receive → forward) must not be blocked by UI, capture or stats. Everything the UI shows beyond the exact counters comes from this side tap; when the tap drops, the UI says so (tap-drop counter on every screen) rather than silently showing partial data.

The envelope passed along carries: signal, transport, content type and encoding, the **raw request bytes**, the decoded proto (parsed once, shared read-only), source metadata (peer, received time, sizes compressed and uncompressed, headers) and the request id. Room is left for a fourth signal (profiles) after v1.

### 2.5 Request lifecycle (the "whole flow" view)

Every inbound export call becomes a **request record**, with a short id:

```
received ──▶ forwarding ──▶ answered by primary ──▶ answered to client
                    └──▶ dest B: queued → sent → ok / partial / error (retry n)
```

Record fields: id, signal, transport, client (peer, user-agent, selected headers), received time, bytes, item count, resource count, per-destination outcome {status, code, message, `rejected_*` count, latency, attempts, last attempt time}, response sent to the client, and how many items of it were captured.

- Records are kept in a bounded ring per signal (default last 10 000), independent of captures, so you can always see what passed and what each backend said even with no filter active.
- Captured items carry the request id. In the browser an item shows the stage it reached when captured (received/forwarding) and is **updated live** (SSE) when the backend answers: its status then shows the destination outcomes.
- OTLP partial success only returns a count and a message, not which items were rejected. The UI therefore marks the whole request as "partially rejected (n of m)" and shows the backend's message; it never guesses per-item rejection.

Bulk exports (one request with thousands of spans/points/logs):

- Request-level data (metadata, outcome) is stored once; items only point at it.
- Capture matching walks the request on the worker pool, not on the forward path. Per-request cap on captured items (`max_items_per_request`, default 1000) with a "truncated: n more matched" marker, so one big batch cannot flush a capture buffer.
- The browser groups items by request with paging inside a request, and the request list shows item counts, size and duration so big batches stand out.
- Stats count items and bytes, not only calls, and keep a request-size histogram so bulk traffic is visible.
- Forwarding reuses the inbound bytes; memory for a bulk request is released as soon as forwarding and matching finish, matched items are copied out.

### 2.4 Stats

Dimensions: signal × {receiver transport, client (peer IP or `service.name`), destination}.

Per dimension: requests, items (spans / data points / log records), bytes, errors, latency.

Storage: rolling 1 s buckets for the last 15 min (ring of 900 buckets per series) for live charts, plus totals since start. Client cardinality capped (default 200, rest collapse into `other`) **[guess]**. These are the UI's numbers; the proxy's own operational metrics are described in 7b.

Further breakdowns shown on the debug screens, computed from a sampled stream **[guess]**: top `service.name`s, top span names, top metric names, top log severities.
