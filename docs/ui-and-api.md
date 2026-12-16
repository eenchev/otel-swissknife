# Web UI and API

Part of the [OTEL swissknife design](DESIGN.md). Section numbers match the design index; **[guess]** marks assumptions still to confirm.

## 6. Web UI

Screens:

1. **Overview**: per-signal req/s and items/s sparklines, error rate, destination health (queue depth, last error), client list.
2. **Traces debug**: throughput chart, top services/span names, live tail table, capture list. Trace view with span waterfall and attribute panel.
3. **Metrics debug**: throughput, metric name list with type/unit/data point count, series explorer (attributes → values over time for captured points).
4. **Logs debug**: throughput, severity breakdown, log table with body and attributes, link to trace when `trace_id` present.
5. **Composer**: build and send custom OTLP requests (3c).
5b. **Captures**: create/edit filters with a form builder (field autocomplete from the schema view), see fill level, pause/clear/export. A **"capture like this"** button on any item or request pre-fills a rule from its attributes.
6. **Requests**: the request-record list (2.5) with headers, sizes and every destination's answer.
7. **Destinations**: status and per-destination stats.

Tech (decided): **Preact** + TypeScript under `web/`, built by Vite to `web/dist` and embedded with `go:embed`, so the result is still one binary. The first builds ship a plain-JS UI from `internal/ui/static`; it moves to Preact under `web/`. Charts: uPlot **[guess]**.

Theme (decided): **dark / light / auto**. Auto follows `prefers-color-scheme`; the choice is a toggle in the header and saved in `localStorage`. Colours are CSS custom properties per theme, and charts read the same variables so they switch with the page.

UI listen address is configurable (`ui.listen`, `--ui-listen`, env `OTEL_SWISSKNIFE_UI_LISTEN`); it binds to `127.0.0.1:8080` by default because captured data may contain sensitive attributes. Optional basic auth / token for remote access.

## 5. API

REST under `/api/v1`, JSON:

- `GET /stats/overview`, `GET /stats/{signal}?window=5m` (time series), `GET /stats/destinations`
- `GET/POST/DELETE /captures`, `POST /captures/{id}/pause|resume|clear`
- `GET /captures/{id}/items?cursor=&q=&limit=`, `GET /captures/{id}/items/{itemId}`
- `GET /captures/{id}/traces/{traceId}` (assembled trace)
- `GET /captures/{id}/export` (OTLP JSON)
- `GET /tail/{signal}` (SSE stream of live items), `GET /stats/stream` (SSE of 1 s stats ticks)
- `GET /config` (effective config, secrets redacted)

Router: Go 1.22+ `net/http` `ServeMux` patterns (no framework needed). SSE over plain HTTP.
