# Changelog

Each release's GitHub Release description is its section here
([docs/RELEASING.md](docs/RELEASING.md#release-notes)). The application's
sections are headed `## app MAJOR.MINOR.PATCH` and the chart's
`## chart MAJOR.MINOR.PATCH`, newest first, below `## Unreleased`.
The 0.0.x releases are in [docs/changelog-0.0.md](docs/changelog-0.0.md), and the
releases 0.1.0 to 0.1.4 in [docs/changelog-0.1.md](docs/changelog-0.1.md).

## Unreleased

### What changed for you

- **Commands from Main**: on Main, **Test** and **Batches** of a
  destination run on one ingestor (`?instance=`, or an ingestor that has
  the destination), as **Send a sample** does. Each command has a kind
  from a closed list, the actor, an expiry and a time limit, and runs at
  most once (the ingestor claims it). Each ingestor keeps an audit record
  of each command for 7 days: `GET /api/v1/cluster/commands`, MCP
  `list_command_audit` ([docs/cluster.md](docs/cluster.md#commands-from-main)).
- **Settings from Main**: Main publishes versioned desired settings of
  the ingestors in the shared storage: cluster-wide defaults (response
  mode, processors, sampling, self-metric groups) and the overrides of
  one ingestor (receivers on or off, destination tuning, faults). Each
  ingestor applies a new version all or nothing and never an older one;
  a rejected version keeps the previous settings. The Cluster page
  (**Settings**) shows applied, pending, rejected or offline for each
  ingestor. Only `shared_storage.settings_editors` can change settings,
  and only `shared_storage.traffic_editors` can switch traffic or inject
  faults; each change has an audit record
  ([docs/cluster.md](docs/cluster.md#settings-from-main)).
- **Load, replay and compare from Main**: on Main, the load generator,
  replay and backend compare run on one ingestor as commands, with the
  destinations of that ingestor. Main puts the captured items (at most
  24 MiB) in the command; a replay from Main needs `loops` 1 to 1000.
  `GET /api/v1/loads` and `/replays` on Main list the runs of all
  ingestors ([docs/cluster.md](docs/cluster.md#runs-on-an-ingestor)).
- **Analyzers rebalance by themselves**: each analyzer holds its fair
  share (partitions / live analyzers, rounded up), so an analyzer that
  joins later gets work without a config change. `analyzer.max_partitions`
  is now only a limit (0: no limit). A change of the live analyzers counts
  after the new `shared_storage.settle_time` (default 1m), so a flapping
  analyzer moves no leases. Main also sends its commands to an ingestor
  boot that runs for the settle time first.
- **Cluster warnings**: the Cluster page and `GET /api/v1/cluster`
  (`warnings`) tell when no ingestor or no analyzer runs, with the events
  that wait in the archive.
- **Cluster stats history**: the history ranges of Main (1 hour and
  more) show the sums of all ingestors, with percentiles from the summed
  histogram buckets. `?instance=<ingestor_id>` (and an ingestor list in
  the UI) shows one ingestor; `missing` names the ingestors that Main
  could not read. Main reads only the segments of the range
  ([docs/cluster.md](docs/cluster.md#cluster-stats-history)).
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
- **Shared storage contracts**: the raw ingress
  archive (immutable segments, completion manifests as commit markers,
  checksums, payload references, partition leases, checkpoints, backlog,
  compaction and retention that never remove pending data) and the
  instance-status registry (versioned snapshots of each process, stale
  and offline detection), on a folder or an S3 bucket with conditional
  writes. See [shared storage](docs/shared-storage.md).
- **Runtime roles** (`runtime.role`, or `--role`): `standalone` (the
  default: the complete app, with no infrastructure), and the
  distributed roles `main` (UI and API only), `ingestor` (receivers and
  forwarding, no UI) and `analyzer` (reads the shared storage, no UI).
  The distributed roles communicate only through `shared_storage` (S3,
  or a folder for tests). A role refuses the settings that it does not
  use. The `ingestor` and `analyzer` roles serve only `/metrics`,
  `/livez` and `/readyz`, on `telemetry.metrics.prometheus.listen`
  (default `0.0.0.0:9464`, or `--metrics-listen`). This listener can also
  move the metrics off the UI port in the other roles. The metric
  `otel_swissknife_role` shows the role. See [roles](docs/roles.md).
- **Distributed ingestion**: in the `ingestor` role, every receiver
  (OTLP/gRPC, OTLP/HTTP protobuf and JSON, OTel Arrow, Kafka, Zipkin,
  Jaeger, Prometheus remote write) puts each request into one versioned
  ingress event and writes it to the ingress archive in the shared
  storage. The client gets OK only after the segment of the event is
  committed; if the storage fails, it gets a retryable error. The event
  keeps the original payload, the canonical OTLP data and the source
  identity. The Kafka receiver of an ingestor commits its offsets only
  after its records are committed. The `ingest` section sets the timeout,
  the event and pending limits and the segment limits. The `ingest`
  metrics group and dashboard row show the counters, and the receivers
  count the rejected reason `ingest`. See
  [distributed ingestion](docs/ingest.md).
- **Analyzer processing**: the `analyzer` role takes the leases of the
  archive partitions, reads the committed segments, inspects and
  captures each event, saves the captures and then moves the
  checkpoints (at least once, with a dedup window). It also compacts
  the processed segments and removes them after `retention.max_age`.
  The `analyzer` section sets the leases, batches, parallel reads,
  checkpoint interval, compaction and retention; `max_partitions` shares
  the partitions between analyzers. New `analyzer` metrics group and
  dashboard row. See [analyzer processing](docs/analyzer.md).
- Fix: the archive retention now also removes the compacted segments of
  a stream that has no original segments left.
- **Cluster status**: each `main`, `ingestor` and `analyzer` process
  publishes a status snapshot (heartbeat, state, role details, no
  secrets) to the shared storage each `shared_storage.status_interval`.
  Main serves `GET /api/v1/cluster`, `/cluster/instances` (pages and
  filters), `/cluster/instances/{instance}` and `/cluster/partitions`
  (leases and backlog), and the MCP tools `get_cluster`,
  `list_instances`, `get_instance` and `list_partitions`. Main marks
  late heartbeats stale or offline. See [cluster status](docs/cluster.md).
- **Cluster page** (Main UI, a top tab after Overview): the summary, the instances (server
  pages, role and health filters, a detail with the role details and a
  note when the state can be old) and the partitions (lease holder and
  stream backlog).
- Main removes the live records that are older than 24 hours, for
  example of an ingestor that got a new id at each start. Main needs
  delete access to `live/v1/<tenant>/`.
- Accessibility: error banners are read at once by screen readers
  (`role="alert"`), icon buttons read only their name, the detail-pane
  handle shows the focus ring, and Send a sample and Test a Collector no
  longer scroll sideways at 320 px. See
  [Accessibility](docs/accessibility.md#check-the-ui).
- **Pipeline on Main**: the Pipeline page of Main shows the receivers,
  transforms, sampling, destinations and backend limits of the selected
  ingestor, read-only (`?instance=` on the GET routes). See
  [Pipeline on Main](docs/cluster.md#pipeline-on-main).
- **Findings on Main**: the detectors of Main (clock skew, duplicates,
  checks, PII, cardinality) show the findings of all analyzers, and the
  Overview of Main has the **Data flow** map of all ingestors. Each
  process adds them to its live record, and Main adds them up. See
  [Findings on Main](docs/cluster.md#findings-on-main).
- **Traffic on Main**: the rate strip, **Requests** and **Breakdown**
  of Main show the traffic of all ingestors. Each ingestor writes its
  stats and its 50 newest requests (headers redacted) to
  `live/v1/<tenant>/<ingestor_id>.json` each `status_interval`, and Main
  adds them up. Each request shows its ingestor. See
  [Traffic on Main](docs/cluster.md#traffic-on-main).
- **Send a sample from Main**: Main writes a command to the shared
  storage, a running ingestor with the destination sends the request
  with its own config destinations and writes the result back
  (`shared_storage.command_poll`, `shared_storage.disable_commands`).
  The Target list of Main shows the destinations of the ingestors. See
  [Send from Main](docs/cluster.md#send-from-main).
- **Main Overview**: in the `main` role, Overview shows the distributed
  setup: the processes by role and health, the partitions, the pending
  events, the ingestors (events/s, failures, pending bytes, failing
  destinations), the analyzers (events/s, lag, bad events, errors,
  partitions) and the captures. The Cluster page summary uses the same
  tiles. Main lists no live tails (it receives nothing); a signal with no
  capture shows "New capture filter". Settings and
  `GET /api/v1/self-metrics` list only the groups of the role.
- **Cluster metrics**: new `cluster` self-metrics group (Main role): the
  processes by role and health, the heartbeat age, the archive backlog
  (partitions, leases, pending events and bytes, oldest pending event),
  the analyzers behind the capture catalog and the read errors, with a
  row in the `main` dashboard. The state on the Cluster page does not
  depend on the self-metric groups. See [cluster status](docs/cluster.md#metrics).
- **Capture definitions from Main**: Main writes its captures to the
  shared catalog (`defs/v1/<tenant>/captures.json`); each analyzer
  applies a new revision as one step (create, change, delete) and shows
  the applied revision in its status. The `analyzer` role refuses a
  `captures` section. Main shows the items that all analyzers saved to
  the shared capture store, in one capture. In the distributed roles,
  the stats history is at `stats/<instance_id>/`. See
  [capture definitions](docs/cluster.md#capture-definitions).
- Fix: a capture store read the manifest of another writer only once, so
  a reader did not see the later saves of that writer.
- The live views of Main refresh at most each 5 seconds, and the Cluster
  page each 10 seconds. Main reads the captures of the analyzers each 10
  seconds. A standalone process keeps the refresh of each view.
- Tests of the distributed setup: many ingestors and analyzers, an
  analyzer that loses the storage, slow and failing storage, a load test
  and a render test of the Cluster page with 500 boots. See
  [tests of the distributed setup](docs/roles.md#tests-of-the-distributed-setup).
- Cluster page on phones: the partitions table hides the lease column and
  fits the screen; the self-metric groups of an instance break between
  words.
- **Dashboards by setup**: `dashboards/standalone/` (the standalone
  dashboard), `dashboards/distributed/` (one dashboard for each of the
  `main`, `ingestor` and `analyzer` roles, with only the rows of the
  groups of the role, and the job and instance variables of the role)
  and `dashboards/mcp/`. `make dashboards` makes them from
  `internal/dashgen/source.json`. Grafana provisioning loads each folder
  as a Grafana folder.
- New self-metric group `checks`:
  `otel_swissknife_check_issues_total{signal, rule, level}` counts the
  schema and semantic-convention problems, next to the limit, clock skew,
  PII and duplicate metrics. See
  [detected problems](docs/dashboards.md#detected-problems).
- **Chart modes**: `mode: standalone` (default, one pod) or
  `mode: distributed`: one release deploys Main, the ingestors and the
  analyzers, each with its own Deployment, Service and ConfigMap, from
  one `sharedStorage` block. `main`, `ingestor` and `analyzer` set the
  config, Secrets and pod settings of each role; `ingestor.replicas` and
  `analyzer.replicas` the pod counts. The ingestors and analyzers get the
  metrics port (9464) and no UI port. The `role` value is removed. See
  `examples/distributed/values.yaml`.
- **Many ingestors behind a load balancer**: `ingestor.headlessService`
  (a headless Service for the `dns` resolver of the Collector
  `loadbalancing` exporter). Each ingestor pod gets its own instance id. An ingestor also keeps its
  `loadbalance` destinations. See
  [load balancing](docs/roles.md#load-balancing) and the Collector config
  in `examples/distributed/collector-loadbalancing.yaml`.
- The overview API (`GET /api/v1/stats/overview`) has the `role`.
- Encryption by config: `shared_storage.encryption_key` (and
  `previous_encryption_keys`, `encryption_allow_plaintext`) encrypts each
  object of the shared storage with AES-256-GCM before upload, as the
  capture store does. `s3.sse` (`AES256` or `aws:kms`) and
  `s3.sse_kms_key_id` turn on S3 server-side encryption, for the shared
  storage and the capture store.
- Analyzer takeover: `analyzer.max_partitions` is now the share while
  all analyzers run. When an analyzer crashes, the others take its
  partitions (up to `partitions / live analyzers`), and give them back
  when it returns. Before, its partitions stayed without a holder and
  their backlog grew.
- Compaction fencing: a new lease holder writes its epoch into the
  compaction state before it changes anything. Before, an old holder
  whose lease expired during a slow storage call could commit a
  compaction whose segment the new holder had just removed, and the
  range was then lost from the archive history.
- Each captured item of the distributed roles has the `event_id` of its
  ingress event. A reader of a capture (Main) keeps the items of each
  event from one analyzer partition only: after a lease takeover, the old
  and the new holder can both save the items of one event, and before,
  Main showed them two times.
- Main refuses to start a replay, a load-generator run or a backend
  compare (400). Main has no destinations: before, a replay ran in its
  own pipeline, sent its requests to nowhere and filled the stats
  history of Main. These runs will go through an ingestor.
- **Capture store in the shared storage.** In the distributed roles, the
  captures are in `shared_storage` under `captures/v1/<tenant>/`, and the
  stats history of each process under `stats/v1/<tenant>/<role>/<instance_id>/`,
  apart from the ingress archive. There is no separate capture store to
  set, thus Main always reads what the analyzers save. An analyzer saves
  all its captures (also without `persist: true`) before it moves a
  checkpoint. `storage.raw` stays the retention of the captured items,
  apart from `analyzer.retention` of the raw archive. A `type: file`
  shared storage logs a "one host" warning.

### Upgrade

- Distributed configs refuse `storage.type`, `storage.s3`,
  `storage.sqlite_path` and the `storage` encryption settings: remove
  them. The captures are now in `shared_storage`; captures of an older
  separate capture store are not read.
- `analyzer.max_partitions` was the share while all analyzers run; now
  the analyzers share by themselves and it is only a limit. Remove it, or
  set it to the most leases that one analyzer may hold.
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
