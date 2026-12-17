# Web UI and API

## Web UI

The menu button on the top bar shows the current page. Click it to see all pages, in four groups:

| Group | Page | Contents |
|---|---|---|
| Home | **Overview** | A card for each signal (rates, totals, errors), the live [pipeline map](pipeline-map.md) with a table of the flows, the destinations, the receivers and the captures |
| Signals | **Traces**, **Metrics**, **Logs**, **Profiles** | Rate cards, a chart of the last 5 minutes, and the sub-tabs below |
| Tools | **Composer** | Make and send custom OTLP requests, and the [load generator](load-generator.md). See [edit, resend and compose](resend-and-composer.md). |
| | **Transforms** | OTTL transforms and filters, with a test on captured items. See [transforms and filters](transforms-and-filters.md). |
| | **Collector** | The live settings as a Collector config, with notes, copy and download. The editor checks the text while you type, also a config that you paste. See [Collector config generator](collector-config-generator.md) and [collector config lint](collector-lint.md). |
| Configure | **Destinations** | The answer mode, the destinations, their health and stats, the connection test and fault injection |
| | **Agents** | The OpAMP agents: health, attributes, effective config, remote config and restart. See [OpAMP agents](opamp.md). |
| | **Settings** | The receivers, the state of the OpAMP server, and the config file (diff, save, reload, autosave, download with the secrets redacted) |

The sub-tabs of each signal page:

- **Captured items**: the **Capture filters** card (the live tail and each capture, with its rules and how many items it keeps), a search, and the item detail with its request and the answer of each destination. From an item, you can open the [trace view](trace-view.md), edit and resend it, or [replay](replay.md) the capture.
- **Requests & backend answers**: the request records with headers, sizes and the answer of each destination.
- **Breakdown**: the top services and names.
- **Checks** (with the backend limits), **Clock skew**, **Duplicates**, **PII**: see [checks](checks.md), [backend limits](limits.md), [clock-skew detector](clock-skew.md), [duplicate detector](duplicates.md) and [PII scanner](pii.md).
- **Compare**: two captures or time windows side by side. See [capture diff](capture-diff.md).
- Metrics only: **Cardinality**. See [cardinality explorer](cardinality.md).
- Profiles only: **Functions**, the hot functions of the captured profiles. See [profiles](profiles.md).
- Traces only: **Tail sampling**, with the simulator and the sampling of the forwarded traces. See [tail-sampling simulator](tail-sampling.md) and [sampling](sampling.md).
- Traces only: **Span metrics**, the metrics of the Collector spanmetrics connector. See [span-metrics preview](span-metrics.md).

The UI uses hash routes (for example `/#/traces?tab=checks`). Thus you can share a link to a page, and the back button goes to the last tab. When the next signal does not have the tab, the UI shows **Captured items**.

While the pointer is on the item list, the list does not refresh. Thus a click opens the row that you see.

Technology: Preact and TypeScript in `web/`. Vite builds the UI into `web/dist`, and `go:embed` puts it in the binary. Thus the result is one binary. `web/dist` is in git, and CI fails when it is not the build of `web/src`.

Help: a card shows only its title, its state, its fields and its actions. The ⓘ button next to a title opens a short explanation with a link to its doc. A lock icon marks a field from the config file: to change it, edit the file and reload the config. Reference data, such as the paths of a receiver, is in a closed **Details** section.

Theme: **dark, light or auto**. Auto follows `prefers-color-scheme`. A button in the header changes the theme: auto, then light, then dark. Its icon shows the current theme, and its tooltip tells the next one. `localStorage` keeps the selection. Each theme has its colors in CSS custom properties. The charts use the same variables.

**Pause** in the header stops the polling of all pages. The pages read the API again every few seconds.

You can set the UI listen address (`ui.listen` or `--ui-listen`). By default it is `127.0.0.1:8080`, because captured data can contain sensitive attributes. For remote access, set [UI sign-in](ui-auth.md).

## API

The REST API is in `/api/v1`, with JSON. The UI uses only this API. `GET /api/v1/openapi.json` gives the full [OpenAPI schema](openapi.md). Errors have the form `{"error": "..."}` with an HTTP status code. The main routes:

- Stats: `GET /stats/overview`, `GET /stats/{signal}`, `GET /stats/{signal}/attributes`, `POST /stats/{signal}/reset`, `GET /meta/{signal}`
- Request records: `GET` and `DELETE /requests/{signal}`
- Captures: `GET` and `POST /captures`, `GET`, `PUT` and `DELETE /captures/{id}`, `POST /captures/{id}/{pause|resume|clear}`, `GET /captures/{id}/items`, `GET /captures/{id}/items/{seq}`, `GET /captures/{id}/export` (JSON lines), `GET /captures/{id}/bundle` and `POST /captures/import` ([capture bundles](bundles.md)), `POST /captures/diff` ([capture diff](capture-diff.md))
- Traces: `GET /traces/{traceId}` (the items of a trace from the live tails and all captures)
- Span metrics: `POST /traces/spanmetrics` ([span-metrics preview](span-metrics.md))
- Profiles: `GET /profiles/functions` (the function table of the captured profiles)
- Receivers, destinations and the config file: see [configuration](configuration.md#api)
- Transforms and sampling: `GET` and `PUT /processors`, `POST /processors/preview`, `GET` and `PUT /sampling`, `POST /sampling/simulate`
- Checks and detectors: `GET` and `DELETE /checks/{signal}`, `GET` and `PUT /limits`, `GET` and `DELETE /cardinality`, `GET /cardinality/metric`, `GET` and `DELETE /clockskew`, `PUT /clockskew/settings`, `GET` and `DELETE /map`, `GET` and `DELETE /duplicates`, `PUT /duplicates/settings`, `GET` and `DELETE /pii/{signal}`, `POST /pii/redact`
- Send tools: `GET /compose/templates`, `GET /compose/template`, `POST /compose/from-capture`, `POST /compose/send`, `GET /compose/results`, `GET` and `POST /replays`, `GET /replays/{id}`, `POST /replays/{id}/stop`, `GET` and `POST /loads`, `GET /loads/{id}`, `POST /loads/{id}/stop`
- Lint: `POST /lint/collector`, `POST /lint/ottl`
- Collector config: `GET /collector-config`
- OpAMP: `GET /opamp/agents`, `GET /opamp/agents/{id}`, `PUT /opamp/agents/{id}/config`, `POST /opamp/agents/{id}/restart`. See [OpAMP agents](opamp.md).
- Settings: `GET` and `PUT /settings`, `GET /config`

Outside `/api/v1`: `/livez`, `/readyz`, the metrics path (default `/metrics`), the optional reload endpoint, and `/auth/` for the sign-in.
