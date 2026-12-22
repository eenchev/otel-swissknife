# Changelog

Each release's GitHub Release description is its section here
([docs/RELEASING.md](docs/RELEASING.md#release-notes)). The application's
sections are headed `## app MAJOR.MINOR.PATCH` and the chart's
`## chart MAJOR.MINOR.PATCH`, newest first, below `## Unreleased`.
The 0.0.x releases are in [docs/changelog-0.0.md](docs/changelog-0.0.md), and the
releases 0.1.0 to 0.1.6 in [docs/changelog-0.1.md](docs/changelog-0.1.md).

## Unreleased

### What changed for you

- **The OTLP data and the health of SwissKnife are on different pages**:
  Overview and the signal pages show only the OTLP data, on Main too. The
  last tab of the top bar shows SwissKnife itself: the new **Health** page
  (state, uptime, memory, storage, own logs and metrics), or **Cluster** on
  Main, which now also has the ingestor and analyzer tables, the state of
  the findings, and the logs and metrics of each process. These were on
  Overview, Insights and Settings before. A red dot on the tab shows a
  problem. New route `GET /api/v1/health` and MCP tool `get_health`
  ([docs/health.md](docs/health.md)).
- **Answers of the backends on Main**: the captured items on Main now show
  the answer of each destination, also in the filters, the bundles and
  the MCP tools. Before, they had none. The ingestors write the answers
  to the raw archive each `ingest.results_interval` (default 1s), and a
  client never waits for this. When an answer does not arrive in 5
  minutes, the state is `unknown`
  ([docs/ingest.md](docs/ingest.md#delivery-results)).
- **Live tail on Main**: the live tails on Main show a sample of the
  newest items of all analyzers, some seconds old. The previews, the
  simulations, the span metrics and the flame graph use them as on a
  standalone process. New settings `analyzer.tail`. With one policy for
  each role on the bucket, allow the new prefix `recent/v1/`
  ([docs/cluster.md](docs/cluster.md#live-tails-on-main)).
- **Send and load from Main are captured**: a Composer send, a load or a
  replay on the proxy route of an ingestor now goes through the raw
  archive. Captures, checks and detectors on Main see it, as on a
  standalone process.
- **Stop the correct run on Main**: when two ingestors have a load or a
  replay with the same number, Stop in the UI stopped the run of the first
  ingestor. It now stops the run that you selected. In the API and the MCP
  tools, a stop without `instance` gets 409 in this case.
- **Analyzers on slow storage**: with many partitions and slow storage
  calls, an analyzer could use all its time to look for free partitions and
  process nothing. The look now has a limit and continues in the next step.
- **MCP instructions for each role**: an agent that connects to Main now
  learns how to work with the instances, the live tail and the settings
  ([docs/mcp.md](docs/mcp.md)).
- **Current hour on Main**: the top lists of the stats history on Main
  have the current hour, and not only the hours that ended.
- **Imported bundles on Main**: an imported bundle stays on Main and no
  longer comes back empty after a restart.
- **Smaller and cheaper shared storage**: the raw archive is compressed
  with zstd, often to about a tenth. The analyzers and Main read the next
  segment by its key and list rarely: an idle setup makes about a fifth of
  the list calls. The retention now also removes the payload objects
  of large events, and also runs with `analyzer.compaction.disabled`
  ([docs/shared-storage.md](docs/shared-storage.md#number-of-storage-calls)).
- **Less memory for stored captures**: an item that the proxy loads from the
  store (on Main, or after a restart) needs about a third of the memory, and
  loads faster. It decodes the details of an item when you open it or
  search in it.
- **Distributed setup on slow or busy storage**: the analyzers read and
  commit in parallel, compact beside their steps and start the next step
  at once when they have a backlog. Before, a latency of some 10 ms for
  each S3 call was enough to let them fall behind, and compaction and
  retention did not end. A capture save that took longer than a step
  stopped the checkpoints for good; now a save writes only the new items
  and the leases stay valid. Main reads each capture segment one time,
  not at each refresh. The default of `analyzer.read_parallelism` is now
  8 ([docs/analyzer.md](docs/analyzer.md#steps)).
- **Service names, logs and metrics of all processes from Main**: Main
  publishes `service_attributes` for all ingestors and analyzers. The
  Cluster page of Main changes the log level, the OTLP export and the
  self-metric groups of each process
  ([docs/cluster.md](docs/cluster.md#own-logs-and-metrics-of-each-process)).
- **Replay from Main as in the standalone role**: a replay can repeat
  until stopped, and shows the capture that you selected. The ingestor
  stops it when Main is gone
  ([docs/cluster.md](docs/cluster.md#runs-on-an-ingestor)).
- **Config of each instance on Main**: the detail of an ingestor or an
  analyzer shows its live config (redacted) and can reload its config
  file. The Collector config page makes a config from the selected
  ingestor ([docs/cluster.md](docs/cluster.md#config-of-an-instance)).
- **Safer config changes**: edits, a reload and the settings of Main now
  apply one at a time. A reload that fails part-way puts the previous
  settings back, and a later save does not write over your edited file.
  With autosave, edits at the same time no longer lose each other in the
  file. **Save to config file** and autosave now also keep the settings
  of the duplicate detector
  ([docs/config-reload.md](docs/config-reload.md#reload-the-config)).
- **Clear errors on Main**: where Main cannot do what a standalone
  process does, it now says so and tells what to do. Before, the Arrow
  sizes, the Collector config and the service attributes gave a wrong
  answer
  ([docs/cluster.md](docs/cluster.md#what-main-cannot-do)).
- **Full Overview on Main**: the Overview of Main shows the signal cards,
  the destinations, the answer mode and the receivers, as the one of a
  standalone process, with the sums of all ingestors.
- **Arrow sizes and clears on Main**: Main shows the OTel Arrow sizes of
  all ingestors, and **Clear** works for them, for the data flow map and for
  the request list. It hides the old data on Main only
  ([docs/cluster.md](docs/cluster.md#reset-on-main)).
- **Receivers and destinations from Main**: in the distributed setup, the
  **Pipeline** page of Main (and the same API routes and MCP tools as in
  the standalone role) now changes the receivers and the destinations of
  the selected ingestor: switch them on or off, change all fields that are
  not locked, and add, change or remove a black hole. The page shows if
  the ingestor applied or rejected the change
  ([docs/cluster.md](docs/cluster.md#receivers-and-destinations-of-an-ingestor)).
- **Durable findings**: in the distributed setup, the findings of the
  analyzers (checks, PII, duplicates, clock skew, cardinality) are in
  `shared_storage`, one snapshot for each partition. A restart, a lease
  takeover or a new analyzer keeps them and counts no event two times.
  Each partition has its own detectors with a share of the row caps, so
  the total memory stays bounded. After a claim, the duplicate window of
  the partition starts empty; new metrics count the commits, the window
  resets and the replayed segments. Main shows only the committed
  findings, with the age of the oldest snapshot and a warning for each
  partition that is stale, missing or bad. New route
  `GET /api/v1/cluster/findings` and MCP tool `list_finding_snapshots`
  ([docs/analyzer.md](docs/analyzer.md#durable-findings)).
- **Redact works on Main**: in the distributed setup, **Redact** on a PII
  finding (and the MCP tool `redact_pii`) reported success, but no
  ingestor got the step. It now publishes the step to all ingestors and
  shows which of them applied it
  ([docs/pii.md](docs/pii.md#ui)).
- **No settings change without its audit**: Main now stores a new version
  of the settings and its audit in one write. When the audit record
  fails, Main writes it later, and the next publish waits for it. A lost
  answer of the storage no longer shows a published version as an error
  or as a conflict. **Publish anyway** works only for the settings and
  the version that the preflight checked. The preflight reads the running
  instances again, so an instance that just started or restarted must
  answer, and an instance with an unreadable status too. An older
  ingestor or analyzer rejects settings that it does not know. A config
  reload during an apply is no longer lost
  ([docs/cluster.md](docs/cluster.md#publish-and-audit)).
- **No wait for instances without settings from Main**: a publish of
  cluster-wide settings no longer waits for an ingestor or analyzer with
  `shared_storage.disable_settings`. The Settings page shows it as
  `disabled` ([docs/cluster.md](docs/cluster.md#preflight)).
- **Findings survive storage trouble**: an unclear answer of the shared
  storage to a findings commit no longer deletes the committed snapshot.
  An analyzer that loses its lease and takes it again counts the events
  after its last commit. Main no longer shows a partition as `missing`
  when it reads during a commit. One unreadable segment stops only its
  own stream, and a payload with a bad checksum counts as one bad event
  ([docs/analyzer.md](docs/analyzer.md#durable-findings)).
- **No silent loss of findings**: a replay after a crash no longer counts
  events twice in the findings when it takes more than one commit. A
  damaged or missing snapshot is now visible on Main, in the commit
  record and in the new metric
  `otel_swissknife_analyzer_findings_lost_total`, and a damaged snapshot
  stays for 7 days. When a commit record is gone, the newest snapshot
  applies. A slow storage no longer stops the checkpoints, and a lost
  answer to a lease renewal no longer costs the lease. A partition is
  `stale` when one of its streams stands still, and no longer when an
  event arrives after a quiet time
  ([docs/analyzer.md](docs/analyzer.md#lost-findings)).
- **Steady top bar**: the sidebar starts below the top bar on all pages
  and all screen sizes, also on phones, where it covered the top bar. ☰,
  the name and the signal tabs keep their place when you change pages; ☰
  is grey on a page with no sidebar. On a phone, ☰ and the links of the
  top bar also close the open sidebar.
- **Main stays fast when the shared storage does not**: one slow or failed
  read no longer makes all API calls of Main wait in a queue. Main answers
  with the last view and reads again later, and a browser that closes its
  request no longer stops the read for the others
  ([docs/cluster.md](docs/cluster.md#health)).
- **Reset on Main**: on Main, Reset counters and Clear of the detectors
  work again, as a logical reset of what Main shows. The counters show
  the change since the reset (a baseline per ingestor boot); the
  findings last seen before a clear are hidden. The ingestors, the
  analyzers, the stats history and the self-metrics keep their data. The
  pages tell what a reset does not change; a clear does not resolve an
  issue. Settings editors only
  ([docs/cluster.md](docs/cluster.md#reset-on-main)).
- **Smaller MCP server**: the `otel-swissknife-mcp` binary is half the
  size (about 16 MB, before 32 MB). It no longer contains the SQLite, S3
  and capture code, which it never used.
- **Detector settings on Main**: on Main, the Backend limits, the
  duplicate window and the clock-skew thresholds publish a new version of
  the settings of the analyzers, which run the checks and detectors.
  Each running analyzer checks it first (preflight), applies it all or
  nothing and reports applied or rejected; the Cluster settings tab shows
  each analyzer. `GET /api/v1/limits` on Main shows the limits of the
  analyzers, and the Simulation stage uses them. New routes
  `/api/v1/cluster/analyzer-settings` and MCP tools; the desired settings
  view lists `instances` (was `ingestors`)
  ([docs/cluster.md](docs/cluster.md#settings-of-the-analyzers)).
- **Captures on Main**: with two or more analyzers, Main could open the
  wrong item, skip items in a page and drop the newest ones, because each
  analyzer counts its items separately. Main now gives each item its own
  `seq` (`stored_by.seq` is the one in the store). Imported bundles no
  longer lose their items on Main, the item list is never empty for a
  moment during a refresh, and a save of an analyzer during the read no
  longer hides its items ([docs/cluster.md](docs/cluster.md)).
- **Preflight of cluster settings**: before Main publishes cluster-wide
  settings, each running ingestor checks them on its own config and code,
  without applying them. Main publishes only when all of them say ok (or
  an editor publishes anyway, which the audit records). A failed check
  names the ingestors and why; new `shared_storage.preflight_timeout`
  (default 10s) ([docs/cluster.md](docs/cluster.md#preflight)).
- **Status of the backend**: an error text that is not UTF-8 no longer
  changes the status of the backend (for example 503) to 500.
- **Edit the pipeline on Main**: on Main, the Transforms and Sampling
  pages and the answer mode work as in standalone. A change publishes a
  new version of the cluster-wide settings, which all ingestors apply
  (same editors, checks and audit as **Cluster** > **Settings**). Before,
  the answer mode changed only Main, which forwards nothing.
- **Captures on Main with file storage**: a refresh of Main no longer fails
  when an analyzer removes an old segment at the same moment.
- **Clear of a capture is final**: the items no longer come back after a
  restart, or on Main at the next refresh. A capture that changed its
  signal does not load the items of the old signal, and a capture that
  you delete during a save stays deleted.
- **Bad events on Main**: each analyzer publishes its last 10 bad
  (skipped) events with the event id, the source ingestor and the error,
  never the payload. The analyzer detail on the Cluster page lists them
  ([docs/cluster.md](docs/cluster.md)).
- **Fixes of a bug review**:
  - A small remote-write request with a crafted native histogram could
    use all the memory of the proxy. A request now has at most 4,194,304
    histogram buckets, and the proxy refuses more with an error.
  - Jaeger gRPC: the spans of two hosts of one service in one request
    keep their own resource attributes.
  - Zstd over HTTP: a receiver with a `max_request_mib` below 8 accepts
    the small bodies of clients that stream. A body that is too large
    gets the status 413, not 400.
  - A partial success that rejects no items is a warning. It does not
    make the destination `failing`.
  - A replay that you stop does not count the stopped send as an error.
  - The load generator refuses a very large `duration_s`.
- **Long lists in the shared storage**: the analyzer retention, the live
  records on Main and the capture store read all pages of a listing. Before,
  they read only the first 1000 keys, so the checkpoints of more than 1000
  ingestor boots in one partition, or more than 1000 live records, were not
  seen.
- **Pipeline simulation on Main**: the simulation on Main starts from the
  pipeline of the selected ingestor (`?instance=`). Before, Main used its
  own empty pipeline, so the draft had no destinations and the current
  result showed nothing useful ([docs/cluster.md](docs/cluster.md#pipeline-on-main)).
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
- **Item identity**: the identity of the process that stored a captured
  item is now `stored_by` (`tenant_id`, `instance_id`, `boot_id`), not
  the top-level `tenant_id`, `ingestor_id` and `boot_id`. In a distributed
  setup this is the analyzer; `request.source` is the ingestor that
  received the item ([docs/storage.md](docs/storage.md)).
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
- **Even load balancing**: a load-balanced destination now spreads keys
  that are almost the same, such as `service-1` and `service-2`, over all
  backends. Before, some backends could get nothing. After the update, a
  trace or a service can go to a different backend than before.
- **Command-line flags stay in force**: a reload or a save of the config
  keeps the flags, such as `--grpc-listen` and `--forward`. Before, a reload
  moved the receivers to the addresses of the file and removed the
  `--forward` destinations. After a save, a start with the same `--forward`
  no longer adds the destination a second time
  ([docs/config-reload.md](docs/config-reload.md)). `--data-dir` works with
  `storage.type: sqlite`, and Main started with `--role main` can save its
  config. A save keeps a config file that is a symbolic link.
- **Fixes in the UI**:
  - **Edit** of a second capture or destination, while the form of the
    first one was open, showed the data of the first one. **Save** wrote it
    over the second one.
  - **Edit filter** of a capture with a list of values (`values`) removed
    the list.
  - The queue, the timeout and the retries of a black hole are saved.
  - Large integers, such as 64-bit ids and times in nanoseconds, keep all
    their digits in the items, the Composer and an imported bundle.
  - A page no longer shows the old state for some seconds after a change.
  - **Edit & resend** no longer opens the item that was selected before.
  - The trace view shows the client and the server span of a call that
    share one span id, and spans that are their own ancestors.
- **Secrets stay references with YAML aliases**: a save of a config file
  with YAML aliases or merge keys (`<<`) wrote the values of its
  `${env:VAR}` and `${file:/path}` references into the file as plain text.
  It now keeps the references. If you saved such a file from the UI,
  look for secrets in it and in its `.bak` copy
  ([docs/configuration.md](docs/configuration.md#save-to-the-file)).
- **Fixes of settings and forms**:
  - A head sampling value that is not a number, such as `10%`, dropped all
    traces. The UI, and the config file for `.nan`, now refuse it.
  - A change on the Sampling page no longer resets `num_traces` and the
    `hash_salt` of a policy.
  - A change of a disabled Kafka or black hole destination no longer
    switches it on.
  - Destinations with `/`, `?`, `#` or `%` in the name can be changed,
    tested, switched and removed in the UI.
  - A receiver change that fails shows its error and keeps the form open.
  - A reload where two receivers swap their ports no longer fails.
  - The item list has no gap when new items arrive after you loaded older
    ones.
- **Collector config generator**: a `$` in a statement, a condition or a
  sampling policy is now written as `$$`, because the Collector expands
  it. A note tells when receivers have TLS, tokens or CORS, which the
  config does not have
  ([docs/collector-config-generator.md](docs/collector-config-generator.md)).
- **Fixes of the pre-release round**: a Kafka source and the Jaeger agent
  UDP receiver of an ingestor share the commits of the archive, so they
  are no longer limited to about 5 records each second. Main does not
  select an ingestor with `disable_commands`, and a command survives a
  short storage failure and runs at most one time. The folder store no
  longer fails a write when another process removes an empty folder. A
  link to a tab of the Cluster page works when the page is open
  ([docs/ingest.md](docs/ingest.md), [docs/cluster.md](docs/cluster.md#commands-from-main)).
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
  [Send from Main](docs/cluster.md#commands-from-main).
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

### Demo

- A second demo shows a distributed setup: Main, two ingestors and two
  analyzers, at <https://otel-swissknife-distributed.interesting.services>
  ([demo](docs/demo.md#the-distributed-demo)).
- The demos show the same orders, versions and pods in all signals, and
  only one order in eight fails. All captures and all rows of the lists
  open, and a detail has the same times as its row.
- Fix: **Edit filter** did nothing for a capture that has no "any" rules,
  for example each capture of a config file.
- A row of the tables, the headings and the field labels line up on all
  pages, and the data flow has the same counts as the tables next to it.
- Fix: the note about the findings snapshots on Main asked for a wrong
  address, so it never showed. A standalone process no longer asks for it.
- Fix: a short page no longer has an empty strip at the right of the header,
  where the scroll bar of a long page is.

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
