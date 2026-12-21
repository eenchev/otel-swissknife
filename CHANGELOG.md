# Changelog

Each release's GitHub Release description is its section here
([docs/RELEASING.md](docs/RELEASING.md#release-notes)). The application's
sections are headed `## app MAJOR.MINOR.PATCH` and the chart's
`## chart MAJOR.MINOR.PATCH`, newest first, below `## Unreleased`.
The 0.0.x releases are in [docs/changelog-0.0.md](docs/changelog-0.0.md).

## Unreleased

### What changed for you

- Each process has an identity: `storage.instance_id` (or a generated
  id, kept in `<data_dir>/instance-id`) and a new boot id at each start.
  The log shows them at startup. Each captured item in the API has
  `tenant_id`, `ingestor_id` and `boot_id`.
- The file and S3 stores keep each capture in partitions:
  `captures/<id>/<instance_id>/<boot_id>/`. A process writes only its own
  partition and never changes the partition of another instance. A
  load combines all partitions of a capture. `GET /api/v1/storage` and
  the MCP tool `get_storage` show each partition.
- SQLite keeps the same partitions in its tables. One database is for
  one instance only.
- The retention removes only whole partitions of this instance (older
  boots) and the data from before partitions.
- **Distributed ingestion** (`ingest.role`, off by default): in the
  `ingestor` role, every receiver (OTLP/gRPC, OTLP/HTTP protobuf and
  JSON, OTel Arrow, Kafka, Zipkin, Jaeger, Prometheus remote write) puts
  each request into one versioned ingress event and publishes it to an
  internal Kafka (`otel-swissknife.ingress.v1.<signal>`, `acks=all`,
  idempotent). The client gets OK only after the broker acknowledged the
  event; if Kafka fails, it gets a retryable error. The event keeps the
  original payload, the canonical OTLP data and the source identity. A
  `worker` archives the events (S3 or a folder), then inspects and
  captures them with the identity of the ingestor, and commits after the
  archive write. See [distributed ingestion](docs/ingest.md).
- The Kafka receiver commits its offsets only after each record is in
  the internal Kafka (ingestor role). In the standalone role it commits
  automatically, as before.
- `GET /api/v1/ingest`, the MCP tool `get_ingest_status`, the
  self-metrics group `ingest` and the dashboard row `ingest`.
- Requests that the boundary refused count as rejected with the reason
  `ingest`.

### Upgrade

- The proxy reads the old layout `captures/<id>/manifest.json` and the
  old SQLite schema. SQLite migrates in place at the first start (schema
  version 2). Back up the database first: an older release cannot read
  the new schema.

## chart 0.1.9

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.9 and the MCP server 0.1.9.
- `persistence.enabled` now keeps the stats history too, next to the
  captures.

### Breaking changes

- A `config` with the old `capture.data_dir`, `capture.retention` or
  `capture.storage` keys does not start. Move them to the new top-level
  `storage` section (see the app 0.1.9 notes).

## app 0.1.9

### What changed for you

- On phones and tablets, the switches keep their shape (a little
  larger for a finger). Before, a touch screen made them square and cut
  the knob.
- **Stats history**: the proxy keeps the statistics of each signal in 1m
  steps for 7 days and in 1h steps for 90 days, also after the raw items
  expire. The 1h steps also keep the top services, names, pipeline-map
  flows and metric series. The history goes in the same store as the
  captures (file, SQLite, S3, or memory). See
  [stats history](docs/stats-history.md).
- The rate chart has a time range: the live 5 minutes, or the last hour,
  24 hours, 7 days or 30 days from the history. A grey area shows the
  time before the raw retention. **Breakdown** shows the top names and
  services of the range.
- At the end of the item list, a note tells when the older items expired.
- API: `GET /api/v1/stats/{signal}/history` and
  `DELETE /api/v1/stats/history`. `GET /api/v1/storage` also gives the
  raw retention and the size of each step of the history. The item
  answers have `raw_horizon`.
- MCP: the tools `get_stats_history` and `delete_stats_history`.
- Self-metrics: `otel_swissknife_stats_history_writes_total` and
  `otel_swissknife_stats_history_bytes` (group `captures`), with panels in
  the Grafana dashboard.

- Capture filter operators show as words in the form: is, is not, is
  one of, matches regex, does not match regex, starts with, and more.
  The new operator `not_regex` (does not match regex) matches when no
  value matches.
- The capture form switch is now **keep in the capture store after a
  restart** (file, SQLite or S3). It is disabled when no store is set.
  `GET /api/v1/meta/{signal}` has the new field `persist`.
- The log list has a **Trace** column, and the trace id and span id of
  a log record link to the trace.
- **Data flow** zoom: the zoomed map fills the whole card, and you can
  move it to each edge. Before, it was cut at the Fit width.
- The ⚙ menu order is **Send a sample**, **Test a Collector**,
  **Pipeline**, **Agents**, **Settings**.
- Demo: a capture filter for each signal with few items each second
  (**checkout flow**, **payment logs**, **orders placed**, **payment
  profiles**), so its list always shows the items. Most demo traces now
  have logs: each step sends 8 traces with their logs, with the same ids,
  services and times.
- Captures: the code keeps the capture **definition** (filter, sampling,
  limits, `paused`, `persist`) apart from the **session** that runs it
  (items, counters, sampling state). The configuration and the stored
  data do not change. The capture answers of the API and MCP have a new
  `version`, which increases at each change of the definition. Pause and
  resume are changes of the definition. See
  [capture](docs/capture.md#definitions-and-sessions) and the
  [design note](docs/distributed-capture.md) (future, not supported).

### Breaking changes

- The store settings move from `capture` to a new top-level `storage`
  section. `capture.data_dir` and `capture.save_interval` are now
  `storage.data_dir` and `storage.save_interval`. `capture.retention` is
  now `storage.raw`. The keys of `capture.storage` (`type`, `s3`,
  `sqlite_path`, the encryption keys) go directly into `storage`. The
  proxy does not start with the old keys ([storage](docs/storage.md#migration)).
- `storage.raw.max_age` now also removes old raw items from memory: from
  the captures and the live tails, but not from imported captures. The
  default is 24h (it was 7d, for the store only).

## chart 0.1.8

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.8 and the MCP server 0.1.8.
- A destination `endpoint` in `config` must not have a query or a
  fragment. Put API keys in `headers` (see the app 0.1.8 notes).

## app 0.1.8

### What changed for you

- The sidebar slides in and out over the edge of the page, and has the
  full height of the window on all pages. The page takes its new width at
  once, so charts and tables do not move during the slide. ☰ slides the
  page with the sidebar.
- A chart folds and unfolds without a flash: only the parts that come in
  fade in.
- **Data flow** zoom: the map zooms in its card of a fixed size, smoothly,
  around the middle (**−**, **+**) or the pointer (Ctrl/⌘ + wheel, pinch).
  Drag the zoomed map to move it. The page does not jump, and the boxes
  keep their places.
- Phones: a smaller logo in the top bar, in line with the row of signals.
- **Items**: **⋯ › Columns…** hides or shows the columns of the list. The
  browser keeps them for each signal.
- The label of each **Copy** button is in the middle of the button.
- Demo: the logs of a trace are in its services and its time, and the
  Trace tab of such a log shows the spans. The logs with no trace have no
  trace id.

### Security

- `GET /api/v1/config` and the MCP tool `get_live_config` show receiver
  `tokens` as `<redacted>`.
- The Composer shows all header values of a destination as `<redacted>`,
  also in the reproduce command.
- Request records, captures and bundles also redact received header values
  that look like credentials, and more header names
  ([security](docs/security.md#secrets)).
- A destination endpoint must not contain a query or a fragment. Put API
  keys in `headers`.
- The API cannot change a destination from the config file into a black
  hole.
- Without `--config`, **Save** writes only to a path relative to the
  working directory.
- The demo Worker stops reading a chunked request body at 64 KiB.

### Demo

- Each client of the demo can send 600 Worker requests each minute.
  More get a 429. The demo cannot make a bill on the Workers free plan
  ([demo](docs/demo.md)).

## chart 0.1.7

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.7 and the MCP server 0.1.7.
- To read the service from another resource attribute, set
  `config.service_attributes` (see the app 0.1.7 notes).

## app 0.1.7

### What changed for you

- The ⚙ menu names **Send a sample** and **Test a Collector**.
- **Service attributes** (`service_attributes`, **Settings › Service name**,
  `PUT /api/v1/settings`): read the service from another resource attribute
  for apps that do not set `service.name`. `service.name` stays the last
  fallback. See [service attributes](docs/service-attributes.md).
- The **Data flow** map is smaller, with **−**, **+** and **Fit** under it
  and Ctrl/⌘ + wheel zoom. A dragged box stays inside the map.
- All checkboxes are square switches (auto-refresh, autosave, self-metric
  groups, destination signals, the row picks of the item list and more).
- The **Response** choice sits at the right of its panel head, next to the
  corner action.
- The sidebar opens and closes smoothly when you change pages; the top bar
  does not move. The chart folds and unfolds smoothly.
- **Edit** and **Add black hole** open the destination form right under the
  table, in view.
- Fixed: errors of Sampling, Limits and PII showed an extra `Error:`; Clear
  and Reset of some panels failed with no message.
- Demo: a refused change shows only the yellow notice (no red box), the
  notice has a ✕, and the check clicks every change button.

## chart 0.1.6

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.6 and the MCP server 0.1.6.
- Chart: `jaeger.enabled` opens the Jaeger agent UDP receivers (6831
  compact, 6832 binary) on the pod and the Service, and writes their listen
  addresses into the config.
- Chart: `initContainers`, for example to put a Collector binary in a volume
  for `--otelcol-validate`.
- Chart: the install notes show the OTel Arrow, Jaeger, OpAMP and MCP
  addresses when they are on. The chart README tells how to use the newer
  features (protocol bridges, Kafka, capture storage, contract registries,
  Collector validate, config reload) in Kubernetes.

## app 0.1.6

### What changed for you

- The demo moves to <https://otel-swissknife.interesting.services>. The
  next demo deploy removes the old domain `otel-swissknife.evgeni.dev`.
- Text search over captured items is about 50 times faster: each item
  keeps its search text. Finding an item by seq is a binary search, and
  a search no longer holds up new items.
- The UI shares one request between parts of a page that poll the same
  path, and polls a slow endpoint less often.
- Overview, **Data flow**: the signal, role and value lists are one
  joined control. The flows change only when you pick a value. Each
  signal badge has its own colour dot; green is for status only.
- The settings cog right of the theme button has **Send**, **Pipeline**,
  **Agents**, **Collector** and **Settings**. Only a signal page has a
  sidebar, and ☰ shows or hides it, also on a wide screen.
- In-app dialogs over a dimmed page replace the confirm, alert and prompt
  popups of the browser.
- The last corner action of each panel sits flush right. **Items**:
  **+ New capture filter** and ⋯ are at the top right.
- An open dropdown keeps its options while the page polls, so it does not
  change under the pointer.
- The header switch says **Live**. The Fields hint of the capture form
  has no empty first entry. Replay: **loop until stopped** is in the
  row of check boxes.
- Demo: the controls that change the proxy at once (the **Response**
  switch, the Settings toggles) look off and say "Not available in the
  demo". Each refused change shows a notice under the demo bar, so a
  click never seems to do nothing. The demo also shows the Weaver
  registry, the own metrics over OTLP and a capture of JSON log bodies.
- Faster with captures on: the proxy makes the JSON of a captured item
  only when you read it. A 100-span request takes 103 µs instead of
  268 µs, and the inspection queue drops 5% instead of 20% of the requests
  at full load with one worker. The proxy starts one inspection worker for
  each CPU (at least 2).
- The forwarder encodes a request once for all destinations, joins the
  bytes of a batch without a new encoding, and decodes the result of the
  transforms only for a destination that needs it (JSON, Kafka JSON, load
  balancing).
- API: a `GET` answer has an ETag, and an unchanged answer is `304` with no
  body. Large answers and the UI files are compressed with gzip. Browsers
  keep the UI files under `assets/` for one year (their names change with
  each build).
- UI: a page polls again only after the last answer, waits while its tab
  is hidden, and does not draw the page again when the answer is the
  same.
- `web/dist` is no longer in git. The image, the release binaries and
  `make build` build the UI (Node). A binary from a plain `go build` shows
  a page that tells how to build the UI.
- `cmd/otlpgen` is now `otel-swissknife loadgen` (same flags). See
  [operations](docs/operations.md#test-traffic).
- Config: `destination_stats` is removed. The self-metric group
  `self_metrics.groups.destination_histograms` is now the only switch of
  the destination histograms (UI, API and self-metrics).
- Capture store: the proxy no longer reads the `<id>.json` capture format
  from before the segments. Load such a capture with 0.1.5 one time to
  move it to segments.
- API: the checks and the PII findings use the same shape as the other
  detectors: `GET` and `DELETE /api/v1/checks` and `/api/v1/pii` take an
  optional `?signal=`, and each row has its `signal`. `/checks/{signal}`
  and `/pii/{signal}` are removed. `DELETE` of `/clockskew`, `/duplicates`
  and `/map` also takes `?signal=`, and the Insights page clears only the
  signal that it shows. The MCP tools follow.
- Removed: the old UI links. `#/map`, `#/lint`, `#/send`, `#/destinations`,
  `#/processors`, `#/traces?tab=sampling`, the old Insights tab names
  (`?tab=pii`, `?tab=cardinality` and the others) and the Send modes
  `resend` and `load` no longer open their new place.

### New

- Item list at high rates ([docs/item-feed.md](docs/item-feed.md)): the
  list gets short rows on a live stream (server-sent events), with a poll
  as fallback, and loads the full item only when you open it. Above
  `ui.list_rate_limit` (default 50 items/s) the list shows the largest
  groups of the last minute (click one to filter) and an optional
  snapshot. The counters and charts still count every item. New filters:
  service and name, shown as chips.
- API: `GET /captures/{id}/rows`, `/groups` and `/stream`; `after`,
  `service` and `name` on the item lists; `rate`, `rate_limit` and
  `notes` in the answers; `export?seq=` for some items. MCP:
  `get_capture_rows` and `get_capture_groups`. Self-metric
  `otel_swissknife_capture_feed_rate` with a dashboard panel.

### Fixed

- Batching: requests of profiles that came with their protobuf bytes were
  joined as bytes. The second request then kept the indices of its own
  dictionary, so the backend got wrong strings and stacks. Now the proxy
  merges the profiles and shifts the indices.
- Demo: the requests that the app sends in the background (the JSON of an
  open item, the remote config lint of an agent, a lint while you type)
  no longer show the "Not available in the demo" notice. The notice
  replaces the red error box of the app, so a refused change shows only
  the yellow notice.
- The warning for an open Jaeger agent UDP receiver no longer tells you to
  set tokens or TLS, which UDP receivers cannot have.

### Dependencies

- Go modules: opamp-go 0.26.0, go-jose 4.1.9, jsonschema-go 0.4.4,
  franz-go kmsg 1.15.3 and newer indirect modules.
- Web and demo npm packages: newest minor and patch versions. The web
  stays on TypeScript 6, because typescript-eslint does not support
  TypeScript 7 yet.
- GitHub Actions: golangci-lint-action 10.0.0, setup-oras 2.0.5.
  Dependabot now also updates the npm packages of demo/.
- New Collector releases: the weekly `otelcol-update` workflow adds each
  new release to the conformance versions, the compatibility catalog and
  the field schema. It merges its pull request when CI passes
  ([Collector compatibility](docs/collector-compatibility.md#update-policy)).

## chart 0.1.5

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.5 and the MCP server 0.1.5. The
  values do not change, so you can upgrade without changes.

## app 0.1.5

### What changed for you

- Settings: the new card **Own logs and OTLP export** changes the log level
  and the console format (text or JSON),
  turns the OTLP export of the own logs and metrics on or off, and sets the
  metrics interval, at once. The export targets stay as the config file has
  them. New config keys `telemetry.logs.otlp_disabled` and
  `telemetry.metrics.otlp_disabled`; API `GET`/`PUT /api/v1/self-telemetry`;
  MCP `get_self_telemetry` and `set_self_telemetry`. **Reload from file**
  applies these settings too. See docs/operations.md.
- Filters and contracts: the new operator `json` matches a JSON object or
  array, such as a log body `{"msg":"ok"}` or a map body. A contract rule
  with `expect: [{field: body, op: json}]` and `severity: warning` warns
  about logs that are not JSON (docs/contracts.md#structured-logs,
  examples/contracts/json-logs.yaml). The UI logs contract example and the
  demo show it.
- A simpler UI. **Pipeline**, **Agents** and **Settings** are in the
  **Configure** group of the sidebar. The sidebar runs to the bottom of
  the page. The second level of a page (Send, Insights lenses, Pipeline
  stages) is always one row of tabs, which scrolls sideways on phones. Pages with no signal show no signal
  views. The tail-sampling settings and policies are in
  **Pipeline › Sampling**, and the backend limits form is in
  **Pipeline › Destinations**.
- One dry run: **Pipeline › Simulation**. The Transforms "Test on
  captured items" panel and the Traces "Tail sampling" view are gone.
  **Transforms**, **Sampling** and **Destinations** each have
  **Simulate this change**, which opens the simulation with that draft.
  The simulation result shows the decision of each trace and the item
  changes of each signal.
- **Send** has two tabs: **Compose** and **Replay**. In Compose,
  **Start from** gives a template, the newest items of a capture (this was
  the Resend tab) or a saved draft. **Once** or **Load** chooses how to
  send: Load is the load generator (this was the Load tab), with the same
  route and target. Old `mode=resend` and `mode=load` links still work.
- Insights: two groups of lenses, **Detectors** and **Run a check**. The
  **Compare** lens is now **Capture diff**, and **Backends** is now
  **Compare backends**. The cardinality explorer is in **Breakdown** of
  metrics. Insights has no rate chart, and only **Items** has stat tiles.
- Items: one capture picker on top of the list (for example
  "Live tail · 1000/1000 kept") replaces the Capture filters card. Its main
  action is **Edit filter** (**+ New capture filter** on a live tail), and
  the other actions are in **⋯**. Span metrics, Flame graph, Replay,
  Compose and Simulation use the same picker. The flame graph can now show
  any profiles capture. Trace id, backend answer and errors only are in
  one **Filters** menu next to the search.
- Each signal view shows its chart as one row with the key numbers and a
  small line. **Chart** shows the full chart (with the stat tiles on
  Items), and **Fold** folds it again. The browser keeps the choice.
- A **● N unsaved changes** pill in the top bar shows when the running
  config differs from the config file. It links to Settings, where
  **Save to config file** is. It replaces the banner on Destinations and
  the "save in Settings" hints. All stage editors have one **Apply**
  button (before: Apply & restart, Apply to the pipeline, Apply to
  forwarding).
- The **Pause** button is now a **Live updates** switch with a green dot
  (red **Paused** when off). It pauses the pages only, never the traffic.
- Pipeline › Receivers: each receiver is a short card with its state and
  key settings. **Edit** opens the form, and **Stop** or **Start** is in
  **⋯**.
- Collector page: **Generate from this proxy** or **Paste my config**.
  The notes on what the Collector does not do in the same way are a
  folded list above the editor, not comments in the YAML. The editor has
  a fixed height.
- Transform steps: **Move up**, **Move down** and **Remove** are in the
  **⋯** menu of each step. **Discard changes** shows only with changes.
- Number fields have their unit inside, and an empty field means no
  limit, so no label says "0 = …". Replay has a **loop until stopped**
  box in place of Passes 0.
- Requests: the client and the user agent are on one line, with a search
  and a **Filters** menu like Items.
- Overview › Captures: the live tails of all signals are one row; the
  capture filters follow.
- Settings has no OpAMP server card: the Agents page shows the server.
- Overview: the flow table shows the top 5 flows (**Show all** shows the
  rest). Destinations are a short status list.
- Settings: the self-metric groups are in two columns. **Save to config
  file** is the main action; Discard, Download and /metrics are in **⋯**.
- Span metrics: the rarely used settings are in a closed **Advanced**
  section.
- Requests: the list shows 50 records, with **Load 50 older requests**.
  `GET /api/v1/requests/{signal}?status=…&limit=N` now gives the newest N records
  with that answer (before, it filtered only the newest N records).

- Self-metrics: the group `destination_histograms` now turns the destination
  histograms on and off at once, from the UI or the API. Before, it needed
  `destination_stats.histograms: true` at startup. **Reload from file** now
  applies `destination_stats.histograms` too.
- Collector lint: a field schema of about 240 core and contrib components
  (Collector 0.167.0) finds unknown keys (with "did you mean"), wrong value
  types, bad durations and values out of the permitted list, at their
  lines. The schema comes from the Collector's own `config.schema.yaml`
  files (`make schema`); the proxy does not import the Collector. See
  docs/collector-lint.md.
- Collector lint: start the proxy with `--otelcol-validate PATH` of a real
  Collector binary, and `POST /api/v1/lint/collector` with
  `"validate": true` (MCP `lint_collector_config` `validate`) also runs
  `otelcol validate`. It finds unknown keys and bad values in all
  components, at their lines. Env refs stay text and the Collector gets an
  empty environment. On the Collector page, the box **Validate with
  otelcol** (shown only with the flag) turns it on, and a note shows the
  binary. The proxy stops at startup if the binary is not a Collector. See
  docs/collector-lint.md.
- Contracts in CI: `otel-swissknife contract run -contract c.yaml -- make
  test` starts an OTLP receiver (HTTP or gRPC), points
  `OTEL_EXPORTER_OTLP_ENDPOINT` of the command to it, and checks all
  telemetry that the command sends. New output formats `markdown` and
  `sarif` (GitHub code scanning), `-report FORMAT:FILE` to write more
  formats in one run, and `-baseline FILE` to fail only for new problems.
  The repository is now a GitHub Action (`uses: eenchev/otel-swissknife`)
  that writes the result to the job summary. See docs/contracts-ci.md.
- Contracts and Weaver registries: a `registry` rule can now check spans
  against a span definition (`span: http.client.request`): the kind and
  the required attributes. `recommended: true` also reports missing
  recommended attributes. The registry loader reads span groups, span
  types and span refinements, and the local dependencies of
  `manifest.yaml` (or `registry_manifest.yaml`) with their `imports`.
  With `-registry-download`, the CLI also downloads remote registries:
  archives and GitHub repositories, such as
  `https://github.com/open-telemetry/semantic-conventions@v1.46.0[model]`.
  CI loads the latest semantic-conventions release (`make semconv-latest`).
- Contracts: `include:` adds the rules of shared rule packs (contract
  files only). `contract check` now reads OTLP protobuf files, also
  length-prefixed and zstd files of the Collector file exporter (set
  `-signal` or put the signal in the file name). New `contract fixture`
  writes files or a capture as an OTLP/JSON fixture, with `-redact`.
- Pipeline simulation: a load balancer with `loadbalance.dns` now shows
  its split. The simulation uses the backends that the live load balancer
  has resolved, and the draft can give other answers in the new `resolve`
  section. Batches now split by the `forward_headers` of the destination,
  with the headers of the captured requests, as in the batcher. A note
  tells when a forwarded header is redacted in the capture.
- Pipeline simulation: the queue, the workers and the retries of each
  destination. The simulation replays the requests at their receive
  times, with the answers of the fault injection or of the capture. It
  shows the attempts, the retried sends, the requests that a full queue
  drops, the sends that fail in the end and the longest delay. The draft
  template now has `timeout`, `queue`, `retry` and `faults`.
- New: telemetry contracts. Write rules for your telemetry in a YAML file:
  required, forbidden and allowed attributes, value types, expected names
  and units, cardinality limits and a minimum item count. Check the rules
  in CI with `otel-swissknife contract check`. It reads capture bundles
  and OTLP/JSON files, or downloads a capture from a running proxy
  (basic auth with `-username`, optional mTLS with `-cert-file` and
  `-key-file`). It
  writes text, JSON or JUnit XML, and exits with 1 when a contract fails.
  The API `POST /api/v1/contracts/check` and the MCP tool `check_contract`
  check a capture of the proxy. In the UI, open **Insights** >
  **Contracts** on a signal page. See docs/contracts.md and
  examples/contracts.
- New: contract rules can check items against a Weaver registry of
  semantic conventions, for example the OpenTelemetry semantic
  conventions: deprecated attributes, value types, enum values, metric
  instruments and units, and required attributes. Use `registry: {paths,
  strict}` in a rule. For the API, UI and MCP, set `contracts.registry`
  in the proxy config. `GET /api/v1/contracts/registry` and the MCP tool
  `get_contract_registry` show the loaded registry. In the UI,
  **Registry rule** adds a registry rule, and the Contracts lens shows
  the registry of the proxy.
- Span-metrics preview: parity with the Collector spanmetrics connector
  v0.167.0. New options: glob dimensions, `calls_dimensions`,
  `histogram.dimensions`, `histogram.disable`, the self-time metric
  (`histogram.self_time`), the events metric (`events`) and exemplars.
  The default dimension `collector.instance.id` is new, and spans without
  `service.name` are dropped, as in the connector. The Span metrics page
  shows the new options and a table for each metric. `make
  spanmetrics-parity` compares the preview with the real connector in CI.
  docs/span-metrics.md lists the options that the preview does not
  support.
- Span-metrics preview: four more connector options.
  `aggregation_cardinality_limit` shows the overflow series
  (`otel.metric.overflow=true`) for each resource key.
  `include_instrumentation_scope` adds the scope name and version.
  `enable_metrics_sampling_method` adds `sampling.method`. Spans with a
  sampling threshold (`ot=th:` in the trace state) now count as more than
  1, as in the connector. The preview also accepts
  `add_resource_attributes`. The Span metrics page has the fields
  **Scope dimensions**, **Cardinality limit** and **Options**. The timing
  and cache options stay unsupported by design.
- New: compare destinations. `POST /api/v1/compare` and the MCP tool
  `compare_destinations` send the same captured items to 2 to 8
  configured destinations, one attempt per request, and compare the
  answers: accepted and rejected items, codes, errors and latency, with a
  list of the differences. In the UI, open **Insights** > **Backends** on
  a signal page. See docs/compare-destinations.md.
- New OTLP conformance suite. CI tests each receiver transport, payload
  form, compression and signal, the refused requests, partial success and
  retries. It also sends data through real Collectors of several versions.
  The support matrix is in [docs/conformance.md](docs/conformance.md).
- New **Simulation** tile on the **Pipeline** page. It runs captured data
  through a draft pipeline and through the live one: transforms and
  filters, sampling, routing, load balancing, batching and backend limits.
  It shows the counts and the reasons of each stage and destination, and
  sends no data. API `POST /api/v1/pipeline/simulate`, MCP tools
  `simulate_pipeline` and `get_pipeline_draft`. See
  [docs/pipeline-simulation.md](docs/pipeline-simulation.md).
- New: check a Collector config for one Collector release. On the
  Collector page, select a distribution (otelcol, otelcol-contrib,
  otelcol-k8s or otelcol-otlp) and a version in "Check for". The lint
  then finds components that the release does not have, old component
  names, the stability per signal, and removed options. The catalog
  covers the latest release and 10 releases before it (now 0.157.0 to
  0.167.0) and needs no Collector binary. API: `target` in
  `POST /api/v1/lint/collector` and `GET /api/v1/lint/collector/targets`.
  MCP: `target` of `lint_collector_config` and `list_collector_targets`.
  See docs/collector-compatibility.md and
  examples/collector-compatibility.
- Capture storage for large captures. The `file` and `s3` stores now keep
  each capture as a manifest and immutable gzip segments. A save writes
  only the new items, a read of a time range reads only its segments, and
  expired segments are removed. Captures in the old `<id>.json` format
  load and move to segments at their next save. New optional encryption
  (AES-256-GCM) with `capture.storage.encryption_key`, key rotation with
  `previous_encryption_keys`. The retention size now counts the items
  before compression. See docs/storage.md.
- New: `GET /api/v1/storage` and the MCP tool `get_storage` show what the
  capture store holds: the type, encryption, and the items, segments,
  size and time range of each stored capture. The new metric
  `otel_swissknife_capture_store_saves_total` (group `captures`) counts
  the saves by result, with a dashboard panel.
- The OpenAPI schema declares the sign-in (basic auth and the session
  cookie), the server, the license, and the 4XX and 5XX error answers.
  CI lints the schema (`make openapi-lint`).
- On a phone, the Insights lens row scrolls the selected lens into view.
- On a narrow screen, **Regenerate** and **Copy** of the Collector page
  wrap together.

### Fixed

- A capture id cannot start with a dot. Before, the ids `.` and `..`
  were valid, and a persisted capture with the id `..` wrote its files
  outside the capture folder of `capture.data_dir`.
- The file and S3 stores refuse a manifest that names a segment of
  another capture or a path outside the store. Before, a changed
  manifest could make a save delete a file outside the store.
- Only one destination comparison (`POST /api/v1/compare`) runs at a
  time. A second request gets 409 Conflict.
- A downloaded Weaver registry (`-registry-download`) can only depend on
  its own folders or on other remote registries. Before, its manifest
  could name a local folder outside the download, and a sub folder such
  as `[../..]` could leave the archive.
- The demo bar stays on top of the command palette.
- A Weaver registry path that is a symbolic link to a folder, such as a
  mounted volume, loads. Before, the proxy found no definitions in it.
- The new example `examples/contracts/semconv-latest.yaml` checks spans
  against the downloaded OpenTelemetry semantic conventions.

## chart 0.1.4

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.4 and the MCP server 0.1.4.
- New values `mcp.oauth.issuer`, `.resource`, `.audience` and `.scopes`:
  the MCP sidecar accepts OAuth 2.1 access tokens. The other values do not
  change, so you can upgrade without changes.
- New value `mcp.allowedHosts`: the MCP sidecar accepts only these `Host`
  names (DNS rebinding protection). Set
  `config.ui.allowed_hosts` for the ingress host of the UI.
- Fix: with `mcp.noAuth: true` and no `mcp.tokensSecret`, the MCP sidecar
  did not start.

## app 0.1.4

### What changed for you

- The **From** and **To** fields of the item lists are now one time range
  button. It shows the range, for example **Last 15 minutes** or
  `17 Dec 08:30:00 → now`. Click it to open a panel with quick ranges and a
  calendar. On a phone, the panel opens as a sheet at the bottom of the
  screen, with large buttons.
- A quick range applies at once. **Last 5 minutes** to **Last 24 hours**
  move with the time: with auto-refresh, the list always shows the last
  minutes. **Today** and **Yesterday** are also quick ranges.
- For a custom range, choose the first day and then the last day on the
  calendar, set the times, and click **Apply**. Type only the digits of a
  time: the colons come by themselves, so the number keyboard of a phone
  works.
- Capture diff and the span metrics preview use the same picker.
- On a 360 px phone, the top buttons wrap, so the theme button stays on
  the screen.
- The MCP server uses the MCP protocol version `2026-07-28` (the newest).
  The HTTP transport is stateless: it has no sessions, and a GET to the MCP
  path gets 405. Clients of the older versions still connect.
- Tool results that are JSON objects are also `structuredContent`. A tool
  refuses arguments that it does not know.
- The MCP server can accept OAuth 2.1 access tokens of an authorization
  server (`auth.oauth`, chart `mcp.oauth`). It shows the protected resource
  metadata at `/.well-known/oauth-protected-resource`.
- The MCP server sends the trace context of a request (`traceparent` in
  `_meta`) to the proxy, and gives cache hints for its lists.
- The new metric `otel_swissknife_mcp_requests_total` counts the requests by
  method and protocol version. The MCP dashboard shows it.
- Load balancing: when DNS removes an endpoint, the requests that use it
  finish before the proxy closes it. Before, such a request could fail.
- Load balancing: a proxy retry of a split request sends only the items of
  the endpoints that failed. Before, the endpoints that accepted their
  items got them again (duplicates).
- Batching: a batch is never larger than `max_items`. A request that is
  larger than a limit goes alone in its batch, whole.
- Retries: gRPC `RESOURCE_EXHAUSTED` is retried only with a `RetryInfo`
  delay, as the OTLP specification tells. A stop of a destination ends its
  retries at once and answers each queued request.
- Storage: a read of a stored capture (file or S3 object) stops at
  `capture.retention.max_size` + 16 MiB; a larger capture is skipped with a
  warning. When the metadata alone is over `max_size`, the captures stay
  without items, with a warning.
- DNS rebinding protection: on a loopback address, the OTLP/HTTP receiver
  and the OpAMP server also refuse a `Host` that is not a loopback name.
  New `ui.allowed_hosts` and MCP `allowed_hosts` keep only your names on
  other addresses.
- A receiver on `localhost` or another loopback address is no longer a
  yellow **Unauthenticated** warning, and it logs no warning.

## chart 0.1.3

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.3 and the MCP server 0.1.3. The
  values do not change, so you can upgrade without changes.

## app 0.1.3

### What changed for you

- The corner actions of a panel, for example **Manage**, **Reset** and
  **Clear**, stay at the top right on a phone. Legends, filters and the
  Response choice go to the next row.
- The **Captures** panel of Overview has a **Manage** action.
- The Kafka and OTLP/HTTP receiver texts are in the ⓘ popup of the title,
  not in an inline **Details** section. The Kafka destination form has the
  same popup.
- **Esc** closes the open item, request or agent detail.

### Fixed

- The item counts of the destination table stay on one line.
- The **Target** list of **Send** names a black hole "backend (black hole)",
  not "backend (blackhole )".
- A gRPC backend that throttles with a `RetryInfo` delay: the proxy now
  waits that delay before it retries, and gives the delay to gRPC clients
  as `RetryInfo`. Before, the delay was lost.
- `Retry-After` to HTTP clients is rounded up to whole seconds. A delay
  under one second was sent as `0`.
- An item list `limit` over 1000 gives 1000 items. Before, it gave 100.
- A byte chart with no traffic shows each axis value once.
- A long span or metric name in the **Breakdown** top tables gets an
  ellipsis. The count and the percent stay in the card.

## chart 0.1.2

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.2 and the MCP server 0.1.2. The
  values do not change, so you can upgrade without changes.

## app 0.1.2

### What changed for you

- The **From** and **To** time fields are now text fields in the style of
  the UI, not the date picker of the browser. Type `YYYY-MM-DD HH:MM:SS`,
  or only `HH:MM` for today. **Quick range** sets the last 5 minutes to
  24 hours.
- After 10 wrong basic-auth passwords in one minute, a client address gets
  `429 Too Many Requests` for the rest of that minute.

### New

- [examples/protocol-bridges](examples/protocol-bridges/config.yaml):
  Zipkin, Jaeger and Prometheus remote write into OTLP.

### Fixed

- Basic auth takes the same time for an unknown user name as for a wrong
  password, thus the answer time does not show which user names exist.
- The Kafka receiver does not decode a message of more than 16 MiB. It
  counts the message as rejected (`too_large`).
- The duplicate detector keeps `max_items` also during one large request.
- Capture diff and the span metrics preview use the same time fields as
  the item list.
- On a narrow screen, the latency, payload and batch-size table keeps each
  value and its unit on one line.
- The panel of the selected capture does not repeat the name of the
  capture, which the capture card above it already shows.
- On a touch screen, the flame graph shows the full height of each frame
  label, and the ⋯ menu of an item stays on the line of **Edit & resend**.

## chart 0.1.1

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.1 and the MCP server 0.1.1. The
  values do not change, so you can upgrade without changes.

## app 0.1.1

### What changed for you

- Nothing; you can upgrade without changes.

### Fixed

- On a narrow screen, **← Back to the list** is a thin row at the top of
  an open agent, item or request. It uses less space, and it stays on top
  while the detail scrolls.
- The demo bar stays visible when an agent, item or request is open on a
  narrow screen.

## chart 0.1.0

### What changed for you

- The chart deploys OTEL SwissKnife 0.1.0 and the MCP server 0.1.0. The
  values do not change, so you can upgrade without changes.

## app 0.1.0

### What changed for you

- The proxy lints an OpAMP remote config before it sends it to an agent.
  A config with lint errors gets HTTP 422 with the errors, and the proxy
  does not send it. In the UI, **Apply** is off while the config has lint
  errors. Warnings do not stop the send. This applies to the UI, the API
  and the MCP tool `set_opamp_remote_config` ([docs/opamp.md](docs/opamp.md)).
- Env refs in an OpAMP remote config (`${env:VAR}`, `${VAR}`,
  `${VAR:-default}`) are for the remote Collector. The proxy sends them as
  they are: it does not expand them from its own environment, and the lint
  does not check if they are set.

### Added

- The demo shows the Kafka receiver and the **Agents** (OpAMP) page. A new
  demo feed (`cmd/demofeed`) runs a Kafka broker with made-up messages and
  fake OpAMP agents while CI records the demo (docs/demo.md).

### Fixed

- The item list does not flicker or move when you pick a From or To time.
  The list loads only the last time that you pick, it ignores late answers
  to an older search, and it keeps its height when fewer items match.
- The payload size percentiles of a destination show whole bytes
  (`950 B`). Before, a small size showed all its decimals.
- The links in a sentence (the banners and the small hints) are
  underlined, so you can see them without their colour.
- **Agents**: **Restart** is in the header of the agent detail, next to
  the health pill. The column "Can take" is now **Capabilities**. Its pills
  stay on one line when there is room, and the `config` pill has enough
  contrast.
- The `primary` and `faults` badges of a destination do not overlap in a
  narrow Name column.
