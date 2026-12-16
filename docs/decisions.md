# Libraries, milestones and decisions

This document is part of the [OTEL swissknife design](DESIGN.md). The section numbers agree with the design index. The mark **[guess]** shows an assumption that is not yet confirmed.

## 8. Libraries

| Function | Library |
|---|---|
| OTLP data model, proto encoding and decoding, gRPC service stubs | `go.opentelemetry.io/proto/otlp` and `google.golang.org/protobuf` (`protojson` for OTLP JSON) *(in go.mod)* |
| gRPC | `google.golang.org/grpc` |
| HTTP server and router | standard library `net/http` |
| Configuration | `go.yaml.in/yaml/v3` (the maintained fork of `gopkg.in/yaml.v3`) (or `knadh/koanf` if the layered configuration becomes larger) |
| Logs | standard library `log/slog` (JSON and text handlers); `go.opentelemetry.io/contrib/bridges/otelslog` for optional OTLP export |
| Metrics of the proxy | OpenTelemetry Go SDK (`go.opentelemetry.io/otel/sdk/metric`) with the Prometheus exporter and the OTLP metric exporters (gRPC and HTTP) |
| Gzip and zstd | standard library `compress/gzip`; `klauspost/compress` for zstd, if necessary |
| Tests | standard library `testing`, `stretchr/testify` |
| Front end | Preact, Vite and uPlot **[guess for uPlot]** |

Go version: The image, CI and releases build with Go 1.27 (`GO_VERSION` in the `Dockerfile`). The `go` directive in `go.mod` stays at 1.26.0. It is the oldest Go version that the module supports.

Options that were examined:

| Option | Advantages | Disadvantages |
|---|---|---|
| **Raw OTLP protos, grpc and net/http (selected)** | Small binary, byte-exact pass-through, full control of answer codes and headers, few dependencies | We must write the receivers, the queue and the retry logic |
| Collector `pdata`, `otlpreceiver` and `otlpexporter` | Retry and queue logic that is already tested | Many dependencies, encodes each request again, hides the raw bytes and headers |
| Collector processor | Runs in existing collectors | Needs a custom build; the UI and the store are not a good fit |

## 10. Milestones

1. **M1 proxy**: Receivers (gRPC and HTTP), passthrough to the primary, fan-out with queues and retry, request records, basic counters, `/metrics`, configuration file.
2. **M2 stats and API**: Rolling time series, stats for each client and destination, REST and SSE.
2a. **M2b load balancing**: Destinations with many endpoints, resolvers, routing keys, request splitting, endpoint health.
3. **M3 capture**: Filter engine, capture sessions, ring store, live tail.
4. **M4 UI**: Overview, debug screens for each signal, capture editor with sampling, browser, trace waterfall.
4a. **M4b edit, resend and compose**: Form and raw editors, bulk transforms, resend, Composer with templates and placeholders, detailed view of request and answer, loop guard.
5. **M5 persistence and deployment**: Segments on disk, recovery after restart, Kubernetes manifests, Helm chart.
6. **M6 improvements**: Export and replay, keep-whole-trace, authentication for the UI.

## 11. Decisions and open questions

Decisions (Evgeni, 2026-12-16):
- The proxy is a standalone troubleshooting tool, not a Collector distribution. It uses the raw OTLP protos (`go.opentelemetry.io/proto/otlp`), not `pdata`.
- Captures are in memory. Persistence on disk is optional.
- The proxy runs on a laptop, in Docker, as a Kubernetes sidecar and as a Kubernetes Deployment.
- The proxy is for tests and troubleshooting only. It is not a distributed tool. It always runs as one replica, and the Helm chart deploys exactly one replica.
- Clients see the real answer of the backend (passthrough to the primary). Captured items show their stage and get the result of the backend when it arrives. Section 2.5 tells how the proxy handles bulk exports.
- The UI uses Preact, with a dark, light or auto theme.
- You can change receivers and destinations at runtime in the UI.
- You can set the retry of the primary for each destination. By default, the exporter of the client does the retries.
- Simplicity (KISS), full test coverage and the "never the limit" performance are requirements (1a, 9).
- Destinations can use load balancing across endpoints. Resolvers are static or DNS. Routing is by trace ID, service, resource, metric, stream or round robin (2.3).
- The proxy has its own logs (JSON or text, level, console and optional OTLP) and its own metrics (Prometheus endpoint, OTLP or both). You can set the UI port (7b).
- Capture sampling has these modes: percent, trace, rate, per key and per request.
- There is a built-in black hole destination. It always accepts data and answers OK.
- You can edit captured data and resend it to a backend. By default, resend and the Composer send to one backend, also when there are many.
- Receivers and destinations come from the configuration file. You can edit them in the UI and save them back to the file, with a button or with optional autosave (off by default).
- You can make a custom OTLP request, send it and examine the exchange.
- All documents use ASD-STE100 Simplified Technical English. Each new feature updates its documents, its examples and the Grafana dashboards in `dashboards/` in the same change.

There are no open questions at this time.
