# Changelog

Each release's GitHub Release description is its section here
([docs/RELEASING.md](docs/RELEASING.md#release-notes)). The application's
sections are headed `## app MAJOR.MINOR.PATCH` and the chart's
`## chart MAJOR.MINOR.PATCH`, newest first, below `## Unreleased`.
The 0.0.x releases are in [docs/changelog-0.0.md](docs/changelog-0.0.md), and the
releases 0.1.0 to 0.1.6 in [docs/changelog-0.1.md](docs/changelog-0.1.md).

## Unreleased

### New

- The Cluster page has a **Refresh** button and an **Auto-refresh** list
  (off, or 10s to 15m; 30s by default), and shows the time of its data. It
  offers no interval that is shorter than the heartbeat of the processes,
  because a faster refresh shows nothing new. `GET /api/v1/cluster` has that
  heartbeat interval as `status_interval_ns`.

### Changed

- **Cluster** (Main) and **Health** (standalone) are now the first tab of
  the top bar. Overview stays the page that opens by default.

### Fixes

- The buttons of the top bar have one height, and their icons are in the
  middle.
- The Cluster page shows `stale` in yellow and `offline` in red: in the
  health filter, the tiles and the tables.
- The text of a table row is on one line, also with a smaller font. The
  focus ring of a tab is not cut.
- The labels of a chart axis start in line with the title of the card. The
  axis ends nearer to the peak, and the throughput has round values with
  their unit, such as 30 KiB/s.
- On Main, the page does not flicker when you select another process in
  **Cluster › Logs and metrics** or another ingestor in **Pipeline**. The
  last content stays, and cannot change, until the new one is there.

## chart 0.2.0

### What changed for you

- The chart deploys OTEL SwissKnife 0.2.0 and the MCP server 0.2.0. The
  default stays `mode: standalone`, with one pod.

### New

- `mode: distributed`: one release deploys Main, the ingestors and the
  analyzers, each with its own Deployment, Service and ConfigMap, from one
  `sharedStorage` block. `main`, `ingestor` and `analyzer` set the config,
  the Secrets and the pod settings of each role. `ingestor.replicas` and
  `analyzer.replicas` set the number of pods. See
  `examples/distributed/values.yaml`.
- `ingestor.headlessService`: a headless Service for the `dns` resolver of
  the Collector `loadbalancing` exporter.
- `service.metricsPort` (9464): the metrics and the probes of the ingestors
  and the analyzers, which have no UI port.

## app 0.2.0

This release adds a distributed setup, for traffic that is too much for one
process. The standalone process stays the default, with all its features.

### What changed for you

- **Look for secrets in saved config files**: when a config file had YAML
  aliases or merge keys (`<<`), a save from the UI wrote the values of its
  `${env:VAR}` and `${file:/path}` references into the file as plain text.
  A save now keeps the references. If you saved such a file, look for
  secrets in it and in its `.bak` copy, and replace the secrets that you find
  ([docs/configuration.md](docs/configuration.md#save-to-the-file)).
- **Load-balanced destinations**: after the update, some traces or services
  go to a different backend than before. The balancer now spreads keys that
  are almost the same, such as `service-1` and `service-2`, over all
  backends. Before, some backends could get nothing.
- **SQLite capture store**: the database migrates in place at the first
  start. Back it up first: 0.1.9 starts with the new database, but does not
  show its captures. One database is for one instance only.
- **File and S3 capture stores**: each process now writes its own partition
  of a capture. The proxy still reads the old layout
  ([docs/storage.md](docs/storage.md)).
- **Grafana dashboards** are now in one folder for each setup:
  `dashboards/standalone/`, `dashboards/distributed/` and
  `dashboards/mcp/`. Change the paths of your provisioning
  ([docs/dashboards.md](docs/dashboards.md)).
- **The OTLP data and the health of SwissKnife are on different pages**:
  Overview and the signal pages show only the OTLP data. The new **Health**
  page, the last tab of the top bar, shows the state, memory, storage, own
  logs and own metrics of SwissKnife. A red dot on the tab shows a problem.
  New route `GET /api/v1/health` and MCP tool `get_health`
  ([docs/health.md](docs/health.md)).
- **Distributed setup built from `main` before this release**: a bucket
  policy for each role must also allow the new prefix `recent/v1/`, and
  Main needs delete access to `live/v1/<tenant>/`. Remove `storage.type`,
  `storage.s3`, `storage.sqlite_path` and the `storage` encryption settings:
  the captures are now in `shared_storage`. `analyzer.max_partitions` is now
  only a limit.

### New

- **Distributed setup**: `runtime.role` (or `--role`) sets the role of a
  process ([docs/roles.md](docs/roles.md)):
  - `standalone` (the default) is the complete app in one process.
  - `ingestor` receives and forwards the data. It answers the client only
    after the request is in the raw archive
    ([docs/ingest.md](docs/ingest.md)).
  - `analyzer` reads the archive, saves the captures and runs the checks and
    detectors. The analyzers share the work by themselves, and take over
    the work of one that stops ([docs/analyzer.md](docs/analyzer.md)).
  - `main` has the UI, the API and MCP for the complete setup.
  - The roles share only one S3 bucket, or a folder for tests. The archive
    is compressed, and AES-256-GCM or S3 encryption is available
    ([docs/shared-storage.md](docs/shared-storage.md)).
- **Main works as the standalone app** ([docs/cluster.md](docs/cluster.md)):
  - The traffic, captures, live tails, findings, answers of the backends and
    stats history of all processes are in one place.
  - The **Cluster** page shows the health of each process, the partitions
    and the events that wait.
  - You can change receivers, destinations, transforms, sampling, detectors
    and logs from Main. Each process checks a change before Main publishes
    it, and applies all of it or nothing. Each change has an audit record.
  - Send, load, replay, compare and test run on an ingestor that you select.
- **Two demos** ([docs/demo.md](docs/demo.md)): a
  [standalone](https://standalone.otel-swissknife.interesting.services) and a
  [distributed](https://distributed.otel-swissknife.interesting.services)
  setup. The old demo address sends you to the standalone one.
- Self-metric groups `checks` (schema and semantic-convention problems by
  rule), `ingest`, `analyzer` and `cluster`, with rows in the dashboards.
- `telemetry.metrics.prometheus.listen` (or `--metrics-listen`) moves the
  metrics to their own port.
- `s3.sse` and `s3.sse_kms_key_id` turn on S3 server-side encryption.
- Each process has an identity: `storage.instance_id`, or a generated id.
  A captured item shows the process that stored it (`stored_by`).

### Fixed

- **Command-line flags stay in force** after a reload or a save of the
  config. Before, a reload moved the receivers to the addresses of the file
  and removed the `--forward` destinations, and a restart after a save could
  send the data two times ([docs/config-reload.md](docs/config-reload.md)).
- **Edit of a second capture or destination**, while the form of the first
  one was open, showed the data of the first one, and **Save** wrote it over
  the second one.
- **Large integers**, such as 64-bit ids and times in nanoseconds, keep all
  their digits in the items, the Composer and an imported bundle.
- **Edit filter** keeps a list of values, and works for a capture of the
  config file. The queue, timeout and retries of a black hole are saved.
- **Sampling**: a head sampling value that is not a number, such as `10%`,
  dropped all traces, and is now refused. A change on the Sampling page no
  longer resets `num_traces` and the `hash_salt` of a policy.
- A change of a disabled Kafka or black hole destination no longer switches
  it on. The UI can change destinations with `/`, `?`, `#` or `%` in the name.
- A reload where two receivers swap their ports no longer fails. A receiver
  change that fails shows its error.
- **Collector config generator**: a `$` in a statement or a policy is now
  written as `$$`, because the Collector expands it. A note tells when
  receivers have TLS, tokens or CORS, which the config does not have.
- The item list has no gap when new items arrive after you loaded older ones.
- An HTTP redirect of a destination is an error. Before, it looked like a
  success.
- Items with NaN or infinity values no longer make a list fail.
- Profiles from a Collector show their service name.
- Kafka destinations try again after a connection error, and a failed change
  of a receiver keeps the old one running.
- Prometheus staleness markers no longer become normal values.
- The rates are correct for events that arrive out of order, and the stats
  history keeps its rows after a storage outage.
- The trace view shows spans that share one id. The pipeline simulation
  reports failed sends after a transform or sampling step.
- A slow destination no longer lets a load or a replay fill the memory.
- `--data-dir` works with `storage.type: sqlite`, and a save keeps a config
  file that is a symbolic link.
- **Less memory for stored captures**: an item from the store needs about a
  third of the memory, and loads faster.
- **Smaller MCP server**: the binary is about 16 MB (before: 32 MB).
- **Safer config changes**: edits and reloads apply one at a time. A reload
  that fails part-way puts the previous settings back. With autosave, edits
  at the same time no longer lose each other. **Save to config file** also
  keeps the settings of the duplicate detector.
- **Clear of a capture is final**: the items no longer come back after a
  restart. A capture that you delete during a save stays deleted.
- S3 capture stores with more than 1000 objects load completely.
- Prometheus remote write: a small request with a crafted native histogram
  could use all the memory. A request now has at most 4,194,304 histogram
  buckets.
- Jaeger gRPC: the spans of two hosts of one service in one request keep
  their own resource attributes.
- Zstd over HTTP: a receiver with a `max_request_mib` below 8 accepts the
  small bodies of clients that stream. A body that is too large gets the
  status 413, not 400.
- An error text of a backend that is not UTF-8 no longer changes its status
  (for example 503) to 500.
- A partial success that rejects no items does not make a destination
  `failing`.
- A replay that you stop does not count the stopped send as an error, and
  the load generator refuses a very large `duration_s`.
- The top bar and the sidebar keep their place on all pages and on phones.
  A short page no longer has an empty strip at the right of the header.
  Screen readers read error banners at once, and **Send a sample** and
  **Test a Collector** no longer scroll sideways at 320 px.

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
