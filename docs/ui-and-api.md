# Web UI and API

## Web UI

The **top tabs** are **Overview**, then the signals (Traces, Metrics, Logs, Profiles). On a signal page, the **sidebar** on the left shows the views of that signal. Other pages, such as **Overview**, have no sidebar. The ☰ button shows or hides the sidebar. On a wide screen, the browser keeps your choice. On a narrow screen, the ☰ button opens the sidebar over the page. The top bar has the signal tabs, the **Live** switch, the theme button and the ⚙ button. The ⚙ menu has **Send a sample**, **Test a Collector**, **Pipeline**, **Agents** and **Settings**. **Send a sample** sends the signal of the last signal page. When the running config differs from the config file, the top bar also shows the **● N unsaved changes** pill. Click it to open **Settings**, where **Save to config file** is. The second level of a page (the **Send a sample** tabs, the **Insights** lenses and the **Pipeline** stages) is always one row of tabs under the top bar. The open tab is underlined:

| Group | Page or view | Contents |
|---|---|---|
| Top tab | **Overview** | A card for each signal (rates, totals, errors), the live [pipeline map](pipeline-map.md) with the top 5 flows (**Show all** shows all flows), a short list of the destinations (name, sent and failed requests, health), the receivers that are on (running or failed; the **Pipeline** page shows all receivers) and the captures |
| Signal | **Items** | The capture picker (the live tail and each capture, with how many items it keeps), **Edit filter** (or **+ New capture filter** on a live tail), the **⋯** menu and the rules of the selected capture. Then the list: a search, a **Filters** menu (service, name, trace id, backend answer, errors only; the button shows how many are set, and chips below the search show them), the time range, and the item detail with its request and the answer of each destination. Only **Items** has stat tiles. They show with the full chart. From an item, you can open the [trace view](trace-view.md), edit and resend it, or [replay](replay.md) the capture. |
| | **Requests** | The request records with headers, sizes and the answer of each destination. A search (client, user agent, transport) and a **Filters** menu (backend answer) are above the list. The client and the user agent are on one line. The list shows the 50 newest records. **Load 50 older requests** shows more. |
| | **Breakdown** | The top services and names. For metrics, it also has the [cardinality explorer](cardinality.md). |
| | **Insights** | The analyses as lenses, in two groups. **Detectors** run all the time: **Checks**, **Clock skew**, **Duplicates**, **PII** and **OTel Arrow** (only when Arrow is in the config). The detectors that found something are first, with a count. **Run a check** runs on request: **Contracts**, **Capture diff** and **Compare backends**. Insights has no rate chart. See [checks](checks.md), [clock-skew detector](clock-skew.md), [duplicate detector](duplicates.md), [PII scanner](pii.md), [OTel Arrow](arrow.md), [telemetry contracts](contracts.md), [capture diff](capture-diff.md) and [compare destinations](compare-destinations.md). |
| | **Span metrics** (traces) | The rarely used fields are in a closed **Advanced** section. See [span-metrics preview](span-metrics.md). |
| | **Flame graph** (profiles) | The top functions table, the flame graph and the sandwich view of the captured profiles. See [profiles](profiles.md). |
| ⚙ menu | **Send a sample** | All data that you send yourself, in two tabs. **Compose**: one editor. **Start from** loads a template, the newest items of a capture, or a saved draft. **Once** sends the request one or more times (**Send**). **Load** sends it again and again at a rate (**Start load**), with the same route and target. **Replay**: sends a capture again at its original timing. **Edit & resend** on an item opens the item in **Compose**. See [edit, resend and compose](resend-and-composer.md), [replay](replay.md) and [load generator](load-generator.md). |
| | **Test a Collector** | The live settings as a Collector config. The editor checks the text while you type. See [Collector config generator](collector-config-generator.md) and [collector config lint](collector-lint.md). |
| | **Pipeline** | The flow of the data in four stages: **Receivers** → **Transforms** → **Sampling** → **Destinations**. Each stage shows its state. Click a stage to edit it. Each receiver is a short card with its state and key settings (address, size limit, CORS, or the Kafka brokers, topics and group). **Edit** opens its form, with **Apply** and **Cancel**. **Stop** or **Start** is in the **⋯** menu. The receiver form shows its authentication: grey when the config file sets tokens or mTLS, a yellow **Unauthenticated** warning when not. See [receiver authentication](receiver-auth.md). **Sampling** has head sampling, tail sampling and the tail-sampling policies. **Destinations** also has the [backend limits](limits.md) form. **Transforms**, **Sampling** and **Destinations** each have **Simulate this change**, which opens the simulation with the draft of that stage. See [transforms and filters](transforms-and-filters.md) and [forwarding](forwarding.md). The **Simulation** tab (after the stages, set apart by a thin line) runs a draft pipeline on captured data and sends nothing. See [pipeline simulation](pipeline-simulation.md). |
| | **Agents** | Only when the OpAMP server is on. The head of the list shows the server address and the connected and offline agents. See [OpAMP agents](opamp.md). |
| | **Settings** | The **Service name** card ([service attributes](service-attributes.md)), the self-metric groups in two columns and the config file. All on/off choices are switches. When the OpAMP server is off, Settings tells how to turn it on. **Save to config file** is the main action. **Show changes** shows the diff. The **⋯** menu has **Discard (reload from file)**, **Download (secrets redacted)** and **Prometheus /metrics**. |

In **Items**, select items with the switches in the first column. A bar shows the actions on the selected items: **Edit & resend** and **Export JSONL**. To hide or show columns of the list, select **⋯ › Columns…** and use the switches. **Received** always shows. The browser keeps the columns of each signal. Drag the handle between the list and the item detail to change the width of the detail. The arrow keys also change it, and a double-click sets the default width. The browser keeps the width.

The features that the config file does not turn on are in a closed section, **Off in the config file**. The rarely used fields of a destination (batching and fault injection) are in a closed **Advanced** section. The section is open when one of the fields has a value.

Each signal view, except **Insights**, has a [rate chart](rate-chart.md) for the view below it: items with errors and drops, requests with refusals, bytes, or profiles. The chart has marks for reloads, faults and destinations down or up. On **Items**, the stat tiles show the key numbers next to it.

Charts: when the pointer is on a chart, all charts of the page show a dotted line at the same time. Only the chart under the pointer shows the value.

The item detail has chips at the top with the service and the main fields (for spans: kind, duration and status). Below are sections that you can close, each with a count: the fields, the attributes, the events, the links, the resource attributes, the scope, and the request with the backend answers.

Shareable links: the URL keeps the view, the capture, the search (`q`, `status`, `errors`, `trace`, `from`, `to`) and the open item (`item`). Copy the URL, or use **Copy link to this item** in the **⋯** menu of the item, to send a link to an exact span, log record or data point. The item opens when it is still in the capture.

Phones and tablets: the UI fits screens from 375 px wide. Up to 900 px, the ☰ button opens the sidebar over the page and the top bar has two rows. The sidebar starts below the top bar on all screens, so the top bar does not move and you can always use it. On a page with no sidebar, ☰ is grey and does nothing. A tap outside the open sidebar, a second tap on ☰ or a link of the top bar closes the sidebar. The ⚙ menu is in the top bar on all screens. Up to 1000 px, the item list and the detail are in one column: an item or a request that you open covers the screen, and **← Back to the list** closes it. The back row stays on top while the detail scrolls. On a phone, the top bar scrolls away with the page, and each row of tabs (Send a sample, Insights and the Pipeline stages) scrolls sideways. On a touch screen, buttons, links and fields are at least 40 px high. Wide tables scroll sideways in their card.

Keyboard and screen readers: you can use all of the UI with the keyboard only. See [Accessibility and keyboard](accessibility.md) for the keys, the focus rules and the contrast tests.

Command palette: press **⌘K** on a Mac, or **Ctrl+K** on Linux and Windows. Type some words to find a page, a view of a signal, an Insights lens or an action (pause, theme). Paste a trace id (32 hex characters) to open the trace. Use the arrow keys and Enter, or click. Esc closes only the palette: an open item or trace stays open.

A panel has one primary action. The other actions are in its **⋯** menu, for example Pause, Clear, Export JSONL, Export bundle, Edit & resend all, Replay (opens **Send a sample › Replay**) and Delete of a capture.

The actions in the top-right corner of a panel, for example Reset, Clear, Manage, Import bundle and New capture filter, have a grey icon and a short label. They have no border. They get a background when you move the pointer on them. The **✕** button closes a form or a result panel. On a narrow screen, the title and the corner actions stay on the first row of the panel. Other controls of the head, for example a legend, a filter or the Response choice, go to the next row. When a panel has two corner actions, a narrow screen shows only the icon of the first.

The UI uses hash routes (for example `/#/traces?tab=insights&lens=checks`). Thus you can share a link to a page, and the back button goes to the last view. The Send tabs use `#/composer?signal=traces&mode=replay` (`compose` or `replay`). When the next signal does not have the view, the UI shows **Items**.

While the pointer is on the item list, the list does not refresh. Thus a click opens the row that you see.

Use the time range button above the item list to show only the items that the proxy received in a time window. The button shows the range, for example **Any time**, **Last 15 minutes** or `17 Dec 08:30:00 → now`. The times are in your local time. Click the button to open the time range panel:

- **Quick ranges**: click one to apply it at once. **Last 5 minutes** to **Last 24 hours** move with the time, so with auto-refresh the list always shows the last minutes. **Today** starts at 00:00:00 today. **Yesterday** is the full day before today.
- **Calendar**: click the first day of the range, then the last day. To use one day, click it two times. After the first day, **To** is **Now** until you click the last day. Use **‹** and **›** to go to an other month. The arrow keys move between the days.
- **From** and **To** rows: click the day of a row to choose which end the next calendar click sets. Type the time of each end as digits, for example `083015` for 08:30:15. The colons come by themselves. A time that is not valid has a red border, and **Apply** is off. **To** includes the full second that it shows. **To now** removes the To day.
- **Apply** sets the custom range. **Cancel**, **Esc** or a click outside closes the panel and changes nothing.

The **✕** button next to the time range button clears the range. On a phone, the panel opens as a sheet at the bottom of the screen. A shared link keeps the range: a quick range is `from=now-15m` in the URL. Capture diff and the span metrics preview use the same picker.

The item list shows the newest 200 items and follows the new items live. **Load 200 older items** adds older items. A long list renders only the rows near the view, thus it stays fast. When the items come in faster than `ui.list_rate_limit` (default 50 items/s), the list shows the largest groups of items and asks for a filter. See [Item feed](item-feed.md) and [Performance](performance.md).

Technology: Preact and TypeScript in `web/`. Vite builds the UI into `web/dist`, and `go:embed` puts it in the binary. Thus the result is one binary. Git does not keep `web/dist`. The image, the release binaries and `make build` build the UI first. A binary from a plain `go build` shows a page that tells how to build the UI. The files in `assets/` have a content hash in their names: browsers keep them for one year. The API compresses large answers with gzip. A GET answer has an ETag: when the UI polls and nothing changed, the API sends 304 and no body.

Help: a card shows only its title, its state, its fields and its actions. The ⓘ button next to a title opens a short explanation. A **Docs** bar at the bottom of the popup opens its doc. A lock icon marks a field from the config file: to change it, edit the file and reload the config. Reference data, such as the paths of the OTLP/HTTP receiver or the topic rules of Kafka, is also in the ⓘ popup. It is not in the form.

Theme: **dark, light or auto**. Auto follows `prefers-color-scheme`. A button in the header changes the theme: auto, then light, then dark. Its icon shows the current theme, and its tooltip tells the next one. `localStorage` keeps the selection. Each theme has its colors in CSS custom properties. The charts use the same variables.

The **Live** switch in the header stops the polling of all pages. It does not stop the traffic. Its dot is green while the pages refresh. It shows a red **Paused** while the pages do not refresh. The pages read the API again every few seconds.

You can set the UI listen address (`ui.listen` or `--ui-listen`). By default it is `127.0.0.1:8080`, because captured data can contain sensitive attributes. For remote access, set [UI sign-in](ui-auth.md).

## API

The REST API is in `/api/v1`, with JSON. The UI uses only this API. `GET /api/v1/openapi.json` gives the full [OpenAPI schema](openapi.md). Errors have the form `{"error": "..."}` with an HTTP status code. The main routes:

- Stats: `GET /stats/overview`, `GET /stats/{signal}`, `GET /stats/{signal}/attributes`, `POST /stats/{signal}/reset`, `GET /stats/{signal}/history` and `DELETE /stats/history` ([stats history](stats-history.md)), `GET /meta/{signal}`
- Request records: `GET` and `DELETE /requests/{signal}`
- Captures: `GET` and `POST /captures`, `GET`, `PUT` and `DELETE /captures/{id}`, `POST /captures/{id}/{pause|resume|clear}`, `GET /captures/{id}/items` and `GET /captures/{id}/rows` (filters: `q`, `trace_id`, `service`, `name`, `status`, `errors`, and `from` and `to` as RFC 3339 times of capture; paging: `limit`, `before`, `after`; the answer has `rate`, `rate_limit`, `notes` and `raw_horizon`), `GET /captures/{id}/groups`, `GET /captures/{id}/stream` (server-sent events; see [Item feed](item-feed.md)), `GET /captures/{id}/items/{seq}`, `GET /captures/{id}/export` (JSON lines; `?seq=` for some items), `GET /captures/{id}/bundle` and `POST /captures/import` ([capture bundles](bundles.md)), `POST /captures/diff` ([capture diff](capture-diff.md)), `POST /contracts/check` and `GET /contracts/registry` ([telemetry contracts](contracts.md)), `POST /compare` ([compare destinations](compare-destinations.md)), `GET /storage` (what the [store](storage.md#data-in-the-store) holds, the [raw retention](retention.md) and the [stats history](stats-history.md))
- Traces: `GET /traces/{traceId}` (the items of a trace from the live tails and all captures)
- Span metrics: `POST /traces/spanmetrics` ([span-metrics preview](span-metrics.md))
- Profiles: `GET /profiles/functions` (the function table of the captured profiles), `GET /profiles/flame` (the flame graph, of all items or of one item)
- Receivers, destinations and the config file: see [configuration](configuration.md#api)
- Transforms and sampling: `GET` and `PUT /processors`, `POST /processors/preview`, `GET` and `PUT /sampling`, `POST /sampling/simulate`
- Checks and detectors (each `GET` and `DELETE` of a detector takes an optional `?signal=`; without it, the call applies to all signals): `GET` and `DELETE /checks`, `GET` and `PUT /limits`, `GET` and `DELETE /cardinality`, `GET /cardinality/metric`, `GET` and `DELETE /clockskew`, `PUT /clockskew/settings`, `GET` and `DELETE /map`, `GET` and `DELETE /duplicates`, `PUT /duplicates/settings`, `GET` and `DELETE /pii`, `POST /pii/redact`
- Send tools: `GET /compose/templates`, `GET /compose/template`, `POST /compose/from-capture`, `POST /compose/send`, `GET /compose/results`, `GET` and `POST /replays`, `GET /replays/{id}`, `POST /replays/{id}/stop`, `GET` and `POST /loads`, `GET /loads/{id}`, `POST /loads/{id}/stop`
- Lint: `POST /lint/collector` (optional `target` release and `validate`), `GET /lint/collector/targets`, `POST /lint/ottl`
- Collector config: `GET /collector-config`
- OpAMP: `GET /opamp/agents`, `GET /opamp/agents/{id}`, `PUT /opamp/agents/{id}/config`, `POST /opamp/agents/{id}/restart`. See [OpAMP agents](opamp.md).
- Settings: `GET` and `PUT /settings`, `GET /config`

Outside `/api/v1`: `/livez`, `/readyz`, the metrics path (default `/metrics`), the optional reload endpoint, and `/auth/` for the sign-in.
