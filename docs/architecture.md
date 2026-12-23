# Architecture

## Purpose

OTEL SwissKnife is one Go binary. You put it in the middle of an OTLP flow. Exporters (SDKs, Collectors, agents) send to the proxy, not to their real backend. The proxy does these tasks:

1. It receives OTLP traces, metrics and logs over gRPC and HTTP, and also Zipkin, Jaeger, Prometheus remote write and Kafka (see [protocol bridges](protocol-bridges.md) and [Kafka](kafka.md)).
2. It sends each request to one or more destinations (fan-out). See [forwarding](forwarding.md).
3. It counts the data that goes through it: requests, items, bytes and errors, for each signal, transport and destination.
4. It captures a part of the data into memory buffers that have a size limit. Filter rules on type and attributes select this data. See [capture](capture.md).
5. It has a web UI with a page for each signal, live charts, captures, checks and tools to send data again.

The proxy is a troubleshooting tool. It is not a Collector distribution and has no component framework. By default, it does not change the forwarded data. Only the opt-in [transforms and filters](transforms-and-filters.md) and [sampling](sampling.md) change it.

**Scope:** The proxy is for tests and troubleshooting only. By default it runs as one instance (one replica). The proxy does not share captures, stats or UI state between instances. The opt-in distributed [roles](roles.md) (`main`, `ingestor`, `analyzer`) share only the shared storage. Do not use it as a permanent part of a production pipeline.

Target environments: a developer laptop, Docker, a Kubernetes sidecar next to an application or a Collector, and a Kubernetes Deployment with one replica for a troubleshooting session. See [operations](operations.md).

```mermaid
flowchart LR
  E[Exporters<br/>SDKs, Collectors] -->|OTLP gRPC :4317<br/>HTTP :4318| R[Receivers]
  R --> P[Pipeline]
  P -->|transforms, sampling| F[Forwarder<br/>primary + others,<br/>load balancing]
  F --> B1[Backend A]
  F --> B2[Backend B]
  P -.->|side tap, never blocks| S[Stats, checks,<br/>detectors]
  P -.-> C[Captures<br/>filters + sampling]
  C --> M[(Memory<br/>optional store)]
  S & M & F --> U[Web UI + API :8080]
  U -->|resend, compose, replay, load| F
```

## Packages

| Package | Function |
|---|---|
| `cmd/otel-swissknife` | The proxy: loads the configuration, connects the components, handles signals (SIGHUP reloads the configuration), stops gracefully |
| `cmd/otel-swissknife-mcp` | The [MCP server](mcp.md), a separate binary |
| `internal/otlpgen` | `otel-swissknife loadgen`: a small traffic generator for tests and demos |
| `cmd/demofeed` | The Kafka broker with made-up messages, the S3 server and the fake OpAMP agents of the demo (docs/demo.md) |
| `internal/config` | YAML configuration, flags, `${env:}` and `${file:}` references, validation |
| `internal/confval` | The config values that the MCP server also uses: durations, TLS, host names, references. The MCP server imports no other package of the application except `internal/hostguard` |
| `internal/receiver`, `internal/bridge`, `internal/kafkaotlp` | OTLP gRPC and HTTP listeners, protocol bridges, Kafka |
| `internal/model` | Signals, a `View` of each item in the OTLP protobuf structs, functions that walk and count items |
| `internal/pipeline` | Gets a decoded request, makes the request record, runs the transforms and the sampling, gives the request to the forwarders, then to stats and captures |
| `internal/flow` | The request record and the result of each destination |
| `internal/forwarder` | One queue, workers, retry and sender (gRPC, HTTP, Kafka or black hole) for each destination |
| `internal/stats` | Counters and a per-second history for the UI |
| `internal/capture`, `internal/storage` | Capture definitions and their sessions (see [capture](capture.md#definitions-and-sessions)), filters, the live tail, the stores for persisted captures, in one partition for each instance and start (see [storage](storage.md#partitions)) |
| `internal/cached` | A value that is slow to read, for many callers: Main keeps its views of the shared storage in it |
| `internal/checks`, `internal/cardinality`, `internal/clockskew`, `internal/duplicates`, `internal/pii`, `internal/pipemap` | The checks and detectors on the live data |
| `internal/transform`, `internal/sampling` | OTTL transforms and filters, tail-sampling policies |
| `internal/compose`, `internal/replay`, `internal/loadgen` | Edit and resend, the Composer, replay, the load generator |
| `internal/ingest`, `internal/archive`, `internal/objstore` | The [distributed setup](roles.md): the ingress event and its boundary, the shared archive (segments, manifests, leases, checkpoints), the object store (S3 or a folder) |
| `internal/analyzer`, `internal/findstore` | The analyzer role: the work on the archive partitions, and the saved findings of each partition |
| `internal/cluster`, `internal/registry` | The status of each process, the commands and the settings from Main, the consolidated views of Main |
| `internal/leader` | The [leader election](high-availability.md) of Main: the lease, the fence for late writes, the label of the Kubernetes pod |
| `internal/history` | The [stats history](stats-history.md) that stays longer than the raw items |
| `internal/arrow`, `internal/opamp` | OTel Arrow, and the OpAMP server for Collectors and SDKs |
| `internal/opampclient` | The opt-in OpAMP client: takes a part of the config from an OpAMP server ([docs](opamp-client.md)) |
| `internal/basicauth`, `internal/caller` | The basic auth check of the UI and the MCP server, and the name of the MCP client for the audit |
| `internal/mcpserver`, `internal/dashgen` | The tools of the MCP server, and the generator of the Grafana dashboards |
| `internal/selftel` | Logs and metrics of the proxy |
| `internal/app` | The core of a running process, for all roles: the live config and its changes, the settings and commands from Main, the pipeline state for Main, the self-metrics, the health. It has no REST API |
| `internal/api`, `internal/auth`, `internal/ui` | The REST API on top of `internal/app`, the UI sign-in, and the embedded UI files from `web/` |

## Receivers

- gRPC: The proxy serves the `TraceService`, `MetricsService` and `LogsService` on one gRPC server. It accepts gzip. It keeps the protobuf bytes as received.
- HTTP: The paths are `POST /v1/traces`, `/v1/metrics` and `/v1/logs`. The content types are `application/x-protobuf` and `application/json`. `Content-Encoding: gzip` is accepted. The answer uses the same encoding as the request.
- The maximum request size is `max_request_mib` (default 16 MiB) for each listener.
- The proxy keeps this request metadata: transport, peer address, user agent, time of receipt, payload bytes, and the request headers or gRPC metadata. The proxy shows `<redacted>` for the values of secret headers (see [security](security.md#secrets)).
- You can stop, start and move each listener at runtime. See [configuration](configuration.md).

The proxy is a standalone tool, not a Collector distribution. The code uses the generated OTLP protobuf types (`go.opentelemetry.io/proto/otlp`) directly. Thus the original bytes do not change, and the Collector component framework is not necessary.

## Pipeline

For each request that the proxy receives, these steps occur:

1. The receiver decodes the request one time into the OTLP protobuf request. It also keeps the raw bytes.
2. The pipeline makes the request record.
3. The pipeline runs the transforms and filters, and then the sampling, when they are set. Then it gives the request to each destination that accepts this signal. When the request did not change, the forwarders send the received protobuf bytes.
4. The pipeline puts the request into a queue for the inspection workers (one for each CPU, at least 2). The workers count the request in the stats, run the checks and detectors, and offer the items to the captures. The queue has a limit of 4,096 requests and 64 MiB. When it is full, the proxy drops this work and counts the request only. Thus the UI and the captures never make forwarding slower.

## Request records

Each export call that the proxy receives becomes a **request record** with an ID. A record contains the signal, the transport, the client (peer, user agent, headers), the time of receipt, the bytes and the item count. It also contains the result of each destination: the state (`pending`, `ok`, `partial`, `error` or `dropped`), the code, the message, the rejected count, the latency and the attempts.

- The proxy keeps the newest records of each signal in a ring (`capture.request_log_size`, default 500). The ring does not depend on captures. Thus you can always see the data that went through and the answer of each backend.
- Each captured item has a link to its request record. One bulk request with thousands of items has one record. When a backend answers, all its captured items show the new state.
- OTLP partial success gives only a count and a message. It does not tell which items the backend rejected. Thus the UI shows the request as partially rejected, with the message from the backend.

## Stats

- For each signal: requests, items, bytes, error items (for example spans with status ERROR) and rejected requests (requests that the proxy could not decode), in total and by transport.
- A per-second history of the last 5 minutes, for the charts: also the requests that the proxy refused, the items that destinations failed, and the send latency in buckets.
- The events of the [rate chart](rate-chart.md): config reloads, faults on or off, and destinations down or up.
- The top span, metric and log names, and the top services. After 2000 different keys, the other keys go into `(other)`.
- The attribute keys that the proxy saw, with sample values, for the filter form. See also the [cardinality explorer](cardinality.md).

**Reset** on the rate chart of a signal page sets the stats of that signal to zero.
