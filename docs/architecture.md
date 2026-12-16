# Architecture

This document is part of the [OTEL swissknife design](DESIGN.md). The section numbers agree with the design index. The mark **[guess]** shows an assumption that is not yet confirmed.

## 1. Purpose

OTEL swissknife is one Go binary. You put it in the middle of an OTLP flow. Exporters (SDKs, collectors, agents) send to the proxy, not to their real backend. The proxy does these tasks:

1. It receives OTLP traces, metrics and logs over gRPC and HTTP.
2. It sends each request, with no change to the content, to one or more OTLP destinations (fan-out).
3. It counts the data that goes through it: calls, items, bytes, errors and latency. It counts for each signal, each client and each destination.
4. It captures a part of the data into memory buffers that have a size limit. Filter rules on type and attributes select this data.
5. It has a web UI. The UI has a debug screen for each signal, live throughput charts, capture control and a browser for captured data.

The proxy is a troubleshooting tool. It is not a Collector distribution. It has no processors and no component framework. The proxy does not change the live flow. You can only edit captured copies that you resend (section 3b). Long-term storage and multi-tenant authentication are not goals for v1.

Scope (decided): The proxy is for tests and troubleshooting only. It is not a distributed tool. It always runs as one instance (one replica). The proxy does not share captures, stats or UI state between instances, and no design part supports more than one replica. Do not use it as a permanent part of a production pipeline.

Target environments:

- A developer laptop.
- Docker.
- Kubernetes, as a sidecar next to an application or a collector.
- Kubernetes, as one Deployment with one replica, in front of a collector, for a troubleshooting session.

```
 SDK / collector ──OTLP──▶ ┌──────────────── otel-swissknife ────────────────┐ ──OTLP──▶ backend A
                           │ receivers → pipeline ─┬→ forwarder (dest A)     │ ──OTLP──▶ backend B
                           │                       ├→ stats                  │
                           │                       └→ capture → store        │
                           │            API + web UI (:8080, configurable)   │
                           └─────────────────────────────────────────────────┘
```

## 2. Components

Component diagram:

```mermaid
flowchart LR
  E[Exporters<br/>SDKs, collectors] -->|OTLP gRPC :4317<br/>HTTP :4318| R[Receivers]
  R --> P[Pipeline]
  P -->|original bytes| F[Forwarder<br/>primary + mirrors,<br/>load balancing]
  F --> B1[Backend A]
  F --> B2[Backend B]
  P -.->|side tap, never blocks| S[Stats]
  P -.-> C[Capture<br/>filters + sampling]
  C --> M[(Memory store<br/>optional disk)]
  S & M & F --> U[Web UI + API :8080]
  U -->|edit, resend, compose| F
```


| Package (proposed) | Function |
|---|---|
| `cmd/otel-swissknife` | Main program: loads the configuration, connects the components, handles signals, stops gracefully |
| `internal/config` | YAML configuration, flags and environment overrides, validation |
| `internal/receiver` | OTLP gRPC server (:4317) and HTTP server (:4318, protobuf and JSON, gzip) |
| `internal/model` | Signal enum, a `View` of each item in the OTLP protobuf structs, functions that walk and count items *(exists)* |
| `internal/pipeline` | Gets a decoded request and its metadata, makes the request record (see 2.5), and gives it to stats, capture and forwarders |
| `internal/forwarder` | One sender for each destination. Each sender has its own queue, retry and protocol (gRPC or HTTP) |
| `internal/stats` | Counters and rolling time series for the UI |
| `internal/selfobs` | Logs and metrics of the proxy (7b) |
| `internal/capture` | Filter rules (`filter.go`, exists), capture sessions with limits, live tail |
| `internal/store` | Ring buffers in memory, optional persistence on disk, indexes for the browser |
| `internal/api` | REST and SSE JSON API for the UI |
| `web/` and `internal/ui` | Front-end source, and `go:embed` of the built files |

### 2.1 Receivers

- gRPC: The proxy uses the `TraceService`, `MetricsService` and `LogsService` servers from `go.opentelemetry.io/proto/otlp` on one `grpc.Server`. It accepts gzip. `MaxRecvMsgSize` is larger for bulk exports (default 64 MiB).
- HTTP: The paths are `POST /v1/traces`, `/v1/metrics` and `/v1/logs`. The content types are `application/x-protobuf` and `application/json`. `Content-Encoding: gzip` is accepted. The answer uses the same encoding as the request, as the OTLP specification tells.
- The proxy keeps this request metadata for stats and the browser: transport, peer address, user agent, time of receipt, payload bytes, and **request headers or gRPC metadata**. Thus you can see what the exporter sent. By default, the UI hides the values of authentication headers, for example `authorization: Bearer ****`. A configuration list sets the headers that the UI shows in full.
- Partial success: The answer to the client follows the forwarding policy (see 2.3).
- You can set the maximum request size (default 64 MiB, for bulk exports) **[guess]**.

Decision (confirmed): The proxy is a standalone tool, not a Collector distribution. The code uses the generated OTLP protobuf types (`go.opentelemetry.io/proto/otlp`) directly. Thus the original bytes and fields do not change, and the Collector component framework is not necessary. The proxy has its own queue and retry logic.

### 2.2 Pipeline

For each request that the proxy receives, these steps occur:

1. The proxy decodes the request one time into the OTLP protobuf request. It also keeps the raw bytes.
2. `stats.Record(signal, meta, counts)` counts the request. This step is fast and synchronous.
3. The proxy makes the request record (2.5). Then it sends the request to each destination that accepts this signal. When possible, forwarders use the received protobuf bytes again. Thus the proxy does not encode a bulk request again.
4. `capture.Offer(signal, data, meta)`: Each active capture session applies its filter. A worker pool with a limit does the matching, and a channel supplies the work. If the channel is full, the proxy drops the offer and counts it (`capture_dropped`). Thus capture never makes forwarding slower.

The UI, capture and stats must not block the hot path (receive, then forward). All UI data, other than the exact counters, comes from this side tap. When the tap drops data, the UI shows this with a tap-drop counter on each screen. The UI does not show partial data without a warning.

The envelope contains:

- the signal, the transport, the content type and the encoding;
- the **raw request bytes**;
- the decoded proto, which is parsed one time and shared as read-only;
- the source metadata: peer, time of receipt, compressed and uncompressed sizes, headers;
- the request ID.

The envelope has space for a fourth signal (profiles) after v1.

### 2.5 Request lifecycle (the view of the full flow)

Each export call that the proxy receives becomes a **request record** with a short ID:

```
received ──▶ forwarding ──▶ answered by primary ──▶ answered to client
                    └──▶ dest B: queued → sent → ok / partial / error (retry n)
```

A record contains these fields: ID, signal, transport, client (peer, user agent, selected headers), time of receipt, bytes, item count and resource count. It also contains the result for each destination: status, code, message, `rejected_*` count, latency, attempts and time of the last attempt. It also contains the answer to the client and the number of captured items.

- The proxy keeps records in a ring for each signal (default: the last 10 000). The ring does not depend on captures. Thus you can always see the data that went through and the answer of each backend, also when no filter is active.
- Captured items contain the request ID. The browser shows the stage of the item at capture time (received or forwarding). When the backend answers, the item **updates live** (SSE) and shows the results of the destinations.
- OTLP partial success gives only a count and a message. It does not tell which items the backend rejected. Thus the UI shows the full request as "partially rejected (n of m)" and shows the message from the backend. The UI does not guess which items the backend rejected.

Bulk exports (one request with thousands of spans, points or logs):

- The proxy keeps the data of the request (metadata and result) one time. Items only refer to it.
- The worker pool does the capture matching, not the forward path. A limit for each request sets the number of captured items (`max_items_per_request`, default 1000). A "truncated: n more matched" mark shows the items that the limit stopped. Thus one large batch cannot fill a capture buffer.
- The browser groups items by request, with pages in a request. The request list shows the item count, size and duration. Thus large batches are easy to see.
- Stats count items and bytes, not only calls. Stats also keep a histogram of request sizes. Thus bulk traffic is visible.
- Forwarding uses the received bytes again. When forwarding and matching are complete, the proxy releases the memory of the bulk request. It copies the matched items before this.

### 2.4 Stats

Dimensions: signal × {receiver transport, client (peer IP or `service.name`), destination}.

For each dimension: requests, items (spans, data points or log records), bytes, errors and latency.

Storage: The proxy keeps rolling 1 s buckets for the last 15 minutes (a ring of 900 buckets for each series) for live charts. It also keeps totals since the start. The number of clients has a limit (default 200). The other clients go into `other` **[guess]**. These numbers are for the UI. Section 7b describes the operational metrics of the proxy.

The debug screens show more breakdowns. The proxy calculates them from a sampled stream **[guess]**: top `service.name` values, top span names, top metric names and top log severities.
