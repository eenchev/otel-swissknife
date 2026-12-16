# Libraries, milestones and decisions

Part of the [OTEL swissknife design](DESIGN.md). Section numbers match the design index; **[guess]** marks assumptions still to confirm.

## 8. Libraries

| Need | Library |
|---|---|
| OTLP data model, proto (de)serialisation, gRPC service stubs | `go.opentelemetry.io/proto/otlp` + `google.golang.org/protobuf` (`protojson` for OTLP JSON) *(in go.mod)* |
| gRPC | `google.golang.org/grpc` |
| HTTP server/router | stdlib `net/http` |
| Config | `gopkg.in/yaml.v3` (or `knadh/koanf` if layered config grows) |
| Logging | stdlib `log/slog` (JSON and text handlers); `go.opentelemetry.io/contrib/bridges/otelslog` for optional OTLP export |
| Self metrics | OpenTelemetry Go SDK (`go.opentelemetry.io/otel/sdk/metric`) with the Prometheus exporter and the OTLP metric exporters (gRPC/HTTP) |
| Gzip / zstd | stdlib `compress/gzip`, `klauspost/compress` for zstd if needed |
| Tests | stdlib `testing`, `stretchr/testify` |
| Front end | Preact/Svelte + Vite + uPlot **[guess]** |

Go version: 1.26 (as in go.mod).

Options considered:

| Option | For | Against |
|---|---|---|
| **Raw OTLP protos + grpc + net/http (chosen)** | small binary, byte-exact pass-through, full control of reply codes and headers, few dependencies | we write receivers, queue and retry ourselves |
| Collector `pdata` + `otlpreceiver` / `otlpexporter` | proven retry/queueing | heavy dependencies, re-encodes every request, hides raw bytes and headers |
| Collector processor | runs inside existing collectors | needs a custom build; UI and store fit poorly |

## 10. Milestones

1. **M1 proxy**: receivers (gRPC + HTTP), passthrough to primary + fan-out with queues/retry, request records, basic counters, `/metrics`, config file. *(being built in the parallel thread)*
2. **M2 stats + API**: rolling time series, per-client/destination stats, REST + SSE.
2a. **M2b load balancing**: multi-endpoint destinations, resolvers, routing keys, request splitting, endpoint health.
3. **M3 capture**: filter engine, capture sessions, ring store, live tail.
4. **M4 UI**: overview, per-signal debug screens, capture builder with sampling, browser, trace waterfall.
4a. **M4b edit, resend and compose**: form and raw editors, bulk transforms, resend, Composer with templates and placeholders, detailed request/response view, loop guard.
5. **M5 persistence + deploy**: on-disk segments, restart recovery, k8s manifests, Helm chart.
6. **M6 polish**: export/replay, keep-whole-trace, auth for UI.

## 11. Decisions and open questions

Decided (Evgeni, 2026-12-16):
- Standalone troubleshooting tool, not a Collector distribution; built on the raw OTLP protos (`go.opentelemetry.io/proto/otlp`), not `pdata`.
- Captures in memory, optional on-disk persistence.
- Runs on a laptop, in Docker, as a k8s sidecar and in k8s generally.
- Clients see the real backend's answer (passthrough to primary); captured items show their stage and get the backend outcome when it arrives; bulk exports handled as in 2.5.

- UI in Preact with dark / light / auto theme.
- Receivers and destinations switchable at runtime from the UI.

- Primary retries configurable per destination, client's exporter by default.

- KISS, full test coverage and "never the limiter" performance are requirements (1a, 9).
- Destinations support load balancing across endpoints with static/DNS resolvers and routing by trace id, service, resource, metric, stream or round robin (2.3).
- Own logs (JSON/text, level, console + optional OTLP) and own metrics (Prometheus endpoint and/or OTLP); configurable UI port (7b).
- Capture sampling with percent / trace / rate / per-key / per-request modes.
- A built-in black hole destination that always accepts and answers OK.
- Edit captured data and resend it to a backend; resend and Composer target one backend by default, even when several are configured.
- Receivers and destinations come from the config file, are editable in the UI and can be saved back to the file, by button or with optional autosave (off by default).
- Compose a fully custom OTLP request, send it, and inspect the exchange.

No open questions right now.
