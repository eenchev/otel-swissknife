# Web UI and API

This document is part of the [OTEL swissknife design](DESIGN.md). The section numbers agree with the design index. The mark **[guess]** shows an assumption that is not yet confirmed.

## 6. Web UI

Screens:

1. **Overview**: Sparklines of requests per second and items per second for each signal, error rate, health of each destination (queue depth, last error), list of clients.
1b. **Map**: A live graph of the services, senders, receivers and destinations, and a table of the flows. See [Pipeline map](pipeline-map.md).
2. **Traces debug**: Throughput chart, top services and span names, live tail table, list of captures. A trace view with a span waterfall and an attribute panel. A tail-sampling simulator (see [Tail-sampling simulator](tail-sampling.md)).
3. **Metrics debug**: Throughput, list of metric names with type, unit and data point count, series explorer (attributes and their values over time for captured points).
4. **Logs debug**: Throughput, breakdown by severity, log table with body and attributes. When `trace_id` is present, there is a link to the trace.
5. **Composer**: Make and send custom OTLP requests (3c).
5b. **Captures**: Make and edit filters with a form editor. The field autocomplete comes from the schema view. See the fill level. Pause, clear or export a capture. A **"capture like this"** button on each item or request fills in a rule from its attributes.
6. **Requests**: The list of request records (2.5) with headers, sizes and the answer of each destination.
7. **Destinations**: Status and stats for each destination.

Technology (decided): **Preact** and TypeScript in `web/`. Vite builds the UI into `web/dist`, and `go:embed` puts it in the binary. Thus the result is one binary. Charts: uPlot **[guess]**.

Theme (decided): **dark, light or auto**. Auto follows `prefers-color-scheme`. A control in the header changes the theme, and `localStorage` keeps the selection. Each theme has its colors in CSS custom properties. The charts use the same variables, thus they change with the page.

You can set the UI listen address (`ui.listen`, `--ui-listen`, environment variable `OTEL_SWISSKNIFE_UI_LISTEN`). By default it is `127.0.0.1:8080`, because captured data can contain sensitive attributes. Basic authentication or a token is optional for remote access.

## 5. API

REST API in `/api/v1`, with JSON:

- `GET /stats/overview`, `GET /stats/{signal}?window=5m` (time series), `GET /stats/destinations`
- `GET/POST/DELETE /captures`, `POST /captures/{id}/pause|resume|clear`
- `GET /captures/{id}/items?cursor=&q=&limit=`, `GET /captures/{id}/items/{itemId}`
- `GET /traces/{traceId}` (the items of a trace from the live tails and all captures)
- `GET /captures/{id}/export` (OTLP JSON)
- `GET /tail/{signal}` (SSE stream of live items), `GET /stats/stream` (SSE of stats each second)
- `GET /config` (the effective configuration, with secrets hidden)
- `POST /sampling/simulate` (see [Tail-sampling simulator](tail-sampling.md)), `GET/PUT /sampling` (see [Sampling](sampling.md))
- `GET/DELETE /checks/{signal}`, `GET/PUT /limits` (see [Checks](checks.md) and [Backend limits](limits.md)), `GET/DELETE /clockskew`, `PUT /clockskew/settings` (see [Clock-skew detector](clock-skew.md)), `GET/DELETE /map` (see [Pipeline map](pipeline-map.md)), `GET/DELETE /duplicates`, `PUT /duplicates/settings` (see [Duplicate detector](duplicates.md)), `GET/DELETE /pii/{signal}`, `POST /pii/redact` (see [PII scanner](pii.md))

Router: Go 1.22+ `net/http` `ServeMux` patterns. A framework is not necessary. SSE uses plain HTTP.
