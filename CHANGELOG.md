# Changelog

Each release's GitHub Release description is its section here
([docs/RELEASING.md](docs/RELEASING.md#release-notes)). The application's
sections are headed `## app MAJOR.MINOR.PATCH` and the chart's
`## chart MAJOR.MINOR.PATCH`, newest first. The changes
that are not released yet are in [changes/](changes/README.md).
The 0.0.x releases are in [docs/changelog-0.0.md](docs/changelog-0.0.md), and the
releases 0.1.0 to 0.1.6 in [docs/changelog-0.1.md](docs/changelog-0.1.md).

## chart 0.5.0

### What changed for you

- The chart deploys OTEL SwissKnife 0.5.0 and the MCP server 0.5.0.
- **This release does not read the captures that an older release stored.** To
  keep a capture, export it as a bundle before you upgrade. See the notes of
  [app 0.5.0](https://github.com/eenchev/otel-swissknife/releases/tag/v0.5.0).

## app 0.5.0

### What changed for you

- **This release does not read the captures that an older release stored.** The
  `file`, `s3` and `sqlite` stores and the cluster keep the captured items in a
  new binary format. The proxy logs a warning and leaves the old data in place.
  To keep a capture, export it as a bundle before you upgrade, and import it
  after. To free the space, delete the old `captures/` folder or prefix, or the
  SQLite file, which also has the stats history
  ([docs/storage.md](docs/storage.md#move-data-to-another-store-or-version)).
- Distributed setup: update Main, the ingestors and the analyzers together. The
  events and the stored captures have a new format.
- The default of `ingest.segment.max_age` is now `50ms`, not `200ms`. The
  ingestors answer faster and write more objects, which can increase the cost of
  the bucket. To write fewer objects, set a larger value
  ([docs/performance.md](docs/performance.md#latency-and-cost)).

### New

- The proxy decodes OTLP protobuf requests faster, in all roles.
- Stored captures load more than 2 times faster.

Distributed setup:

- Ingestors answer about 3 times faster and take 2 to 4 times more requests in
  our load test. The durability is the same: a request gets its answer only
  after the commit
  ([docs/performance.md](docs/performance.md#ingestion-before-and-after)).
- Analyzers process 1.4 to 1.9 times more items on the same CPU in our load
  test, for all four signals. They use all their CPU cores
  ([docs/performance.md](docs/performance.md#analyzers-before-and-after)).
- In addition, analyzers inspect the received bytes without copies. This takes
  about 25% to 35% less CPU for each span, data point and log record
  ([docs/performance.md](docs/performance.md#inspection-without-copies)).
- `limits.max_items` is now the limit of a capture in the whole cluster: Main
  shows the newest items of all analyzers together, not up to that number from
  each analyzer. A refresh of Main is about 3 times faster with 24 analyzers
  ([docs/cluster.md](docs/cluster.md#limit-of-a-capture)).
- Main uses about a third less memory for stored captures.
- Events and payload objects with OTLP protobuf data are smaller.
- The metric `otel_swissknife_ingest_archive_stage_duration_seconds` and a panel
  in the ingestor dashboard show where the time of a segment write goes
  ([docs/ingest.md](docs/ingest.md#status-and-metrics)).

### Fixed

- The duplicate detector also finds log and metric duplicates whose attributes
  or fields are in a different order
  ([docs/duplicates.md](docs/duplicates.md#how-it-works)).

Distributed setup:

- A burst of large requests no longer gets `503` answers when the storage is
  fast. Full segments of an ingestor now go to all partitions, not to one.
- A full capture with `stop_when_full: true` shows its first items, as in the
  standalone role. Before, it showed the newest items of all analyzers.
- Ingestors no longer look for problems in the requests. The analyzers already
  do this, and only their results were shown.

## chart 0.4.0

### What changed for you

- The chart deploys OTEL SwissKnife 0.4.0 and the MCP server 0.4.0.
- **Change `config` in your values before you upgrade.** It has the new
  config format of the app, and 0.4.0 does not start with the old keys. The
  table is in the notes of
  [app 0.4.0](https://github.com/eenchev/otel-swissknife/releases/tag/v0.4.0).
- The leader election settings of Main are now in
  `main.config.cluster.leader_election`.
- `mcp.metrics.disabled: true` is now `mcp.metrics.enabled: false`.

## app 0.4.0

### What changed for you

- **Old config files stop working: change yours before you upgrade.** The
  config file has a new, more consistent format, and the proxy does not start
  with an old key. The error names the key and its line. The API uses the same
  new names ([docs/configuration.md](docs/configuration.md)).

  | Old | New |
  |---|---|
  | `disabled: true` | `enabled: false`, in all sections |
  | `runtime.role` | `role` |
  | `storage.instance_id` | `instance_id` |
  | `config` | `config_file` |
  | `capture.tail_size`, `capture.request_log_size` | `buffers.tail_items`, `buffers.requests` |
  | `self_metrics.groups` | `telemetry.metrics.groups` |
  | `telemetry.logs.otlp_disabled: true`, also in `telemetry.metrics` | `telemetry.logs.otlp.enabled: false` |
  | `opamp.listen`, `tokens`, `tls`, `max_agents`, `forget_after` | the same keys in `opamp.server` |
  | `opamp.client.enabled: true` | not necessary: `opamp.client.endpoint` turns on the client |
  | `max_request_mib: 16` | `max_request_size: 16MiB` |
  | `cors.max_age: 600` | `cors.max_age: 10m` |
  | `loadbalance` | `load_balance` |
  | `retry.initial`, `max`, `max_elapsed` | `retry.initial_interval`, `max_interval`, `max_elapsed_time`, as in the Collector |
  | `batch.enabled: true` | not necessary: a `batch` section is on |
  | `batch.max_bytes` | `batch.max_size` |
  | `contracts.registry` | `contracts.registries` |
  | `encryption_key`, `previous_encryption_keys`, `encryption_allow_plaintext` | `encryption.key`, `encryption.previous_keys`, `encryption.allow_plaintext` |
  | `leader_election` | `cluster.leader_election` |
  | `shared_storage.status_interval`, `settle_time`, `show_gone` | the same keys in `cluster` |
  | `shared_storage.command_poll`, `disable_commands: true` | `cluster.commands.poll_interval`, `cluster.commands.enabled: false` |
  | `shared_storage.settings_editors`, `traffic_editors`, `preflight_timeout`, `disable_settings: true` | `cluster.settings.editors`, `traffic_editors`, `preflight_timeout`, `enabled: false` |

- In the config of the MCP server, `metrics.disabled: true` is now
  `metrics.enabled: false`.
- A config from an OpAMP server sets the metric groups in
  `telemetry.metrics.groups`. The section `self_metrics` is gone.
- Distributed setup with one S3 policy for each role: let the ingestors and
  the analyzers read `resets/v1/<tenant>/history.json`
  ([docs/cluster.md](docs/cluster.md#remove-the-stats-history)).
- Import the Grafana dashboards again. In `job` and `instance`, **All** now
  means all processes of the role of the dashboard
  ([docs/dashboards.md](docs/dashboards.md)).

### New

- **Items** and **Requests** use the full width of the page. The detail opens
  next to the list only when you select a row, and has a **✕** button
  ([docs/ui-and-api.md](docs/ui-and-api.md)).
- The UI is tidier on desktop and phone: smaller transform steps, shorter
  forms, a thousands separator in counts and short durations (`2m`).
- Main can remove the stats history of all ingestors and analyzers, with
  `DELETE /api/v1/stats/history` or the MCP tool `delete_stats_history`.
- `GET /api/v1/sampling` on Main shows the sampling counters of all
  ingestors, added up.
- The dashboards show the role and the version of each process, and the
  rejected requests and the PII findings by signal. **Destination health** is
  a timeline with the names of the states.
- `make perf` measures a standalone process and a cluster under load
  ([docs/performance.md](docs/performance.md#load-measurements)).

### Fixed

- **Prometheus remote write works with a real Prometheus server.** 0.3.0
  refuses each request that has the header `Content-Encoding: snappy` with
  400 ([docs/protocol-bridges.md](docs/protocol-bridges.md)).
- The inspection no longer makes the forwarding of large requests slower, and
  the search for sensitive data is about 5 times faster.
- The inspection queue has a limit of 64 MiB too. Before, thousands of large
  requests could use all the memory. Requests over the limit are forwarded
  and count as **Not inspected** ([docs/health.md](docs/health.md)).
- A settings change or a reload that does not change the sampling no longer
  sets the sampling counters to zero, and no longer decides the waiting traces
  too early.
- The **Simulation** stage also reads the headers, the backend answers and the
  receive time of items that come from the storage.
- The Composer, a replay and a compare put items with equal resources and
  scopes in one group and keep their order.
- The answer to a stop of a load or a replay tells `stopped`, not `running`.
- The removal of the stats history also removes the counts of the last minute.
- An open request stays open when newer requests push it out of the list.
- The **Version** tile on the Health page shows a short commit, and the full
  commit on hover.
- The error for a wrong key in the config file shows the line and the key.
- Dashboards: with **All** selected, a dashboard no longer shows the processes
  of other roles or the Go metrics of other programs. Wrong units, axes and
  colors are corrected, and all panels use the **Destination** variable.
- `process_cpu_seconds_total` is now the CPU time of the process (Linux and
  macOS). Before, it changed only when the garbage collector ran.

Distributed setup:

- The duplicate detector also finds copies in different partitions or
  analyzers, and copies before and after a restart or a takeover
  ([docs/analyzer.md](docs/analyzer.md#duplicate-window)).
- The cardinality pages of Main count each metric series and attribute value
  one time ([docs/cluster.md](docs/cluster.md#findings-on-main)).
- Main shows the answer of the destination for all items after a takeover of
  a partition. Items of a request that the ingestor refused show `error`, and
  no longer stay `pending`
  ([docs/ingest.md](docs/ingest.md#delivery-results)).
- On Main, a failed action gives the same status code and error text as the
  standalone role. The ingestor is in the new field `ingestor`.
- On Main, a load or a replay shows in the list immediately after its start
  and its stop.
- On Main, a backend compare can take 2 minutes and does not stop the other
  commands of that ingestor. Items that are too large for the command count as
  skipped.
- Main shows the destination histograms of all ingestors when the self-metric
  group `destination_histograms` is on.
- On Main, the duplicate ratio of one analyzer has data in the dashboard.
- The Collector config that Main makes has the note about the captures.

## chart 0.3.0

### What changed for you

- The chart deploys OTEL SwissKnife 0.3.0 and the MCP server 0.3.0.
- The MCP config of the chart now has a role for each token. An older image
  in `mcp.image.tag` cannot read it.
- In `mode: distributed`, set `sharedStorage.partitions` before the first
  start, to the largest number of analyzers that you plan. You cannot change
  it later for the same storage
  ([docs/roles.md](docs/roles.md#how-many-instances)).

### New

- An example for each deployment flavor, listed in the chart README: one pod
  with files, SQLite or S3, a distributed setup with static keys or with AWS
  IAM roles, ingestors on each node, a sidecar, an Ingress and a Gateway.
- `main.replicas`: more than one Main with a leader election. The Service of
  Main sends only to the leader.
- `main.enabled`, `ingestor.enabled` and `analyzer.enabled`: leave a role out
  of the release, for one release for each role or cluster.
- `ingestor.kind: DaemonSet`: one ingestor on each node.
- `serviceAccount` in `main`, `ingestor` and `analyzer`: a role gets its own
  ServiceAccount, for example with its own IAM role.
- `httpRoute`: the UI on a Gateway API Gateway. The paths of `ingress` and
  `httpRoute` can also go to the `mcp` and `opamp` ports.
- `service.extraSpec`: more fields of the Service spec, for example
  `internalTrafficPolicy` or `loadBalancerSourceRanges`.
- `serviceMonitor.authorization` and `serviceMonitor.basicAuth` for a metrics
  path with authentication. The ServiceMonitor and the probes use HTTPS when
  `telemetry.metrics.prometheus.tls` is set.
- `mcp.tokensSecret.readKeys`, `mcp.basicAuth`, `mcp.oauth.roles` and
  `mcp.oauth.userClaim` set the roles of the MCP clients.
- `mcp.logs`, `mcp.metrics.groups` and `mcp.metrics.tokensSecret`.

## app 0.3.0

### What changed for you

- **Distributed setup: scrape the pipeline metrics from Main.** Main now
  exports the metrics of the telemetry (received requests, destinations,
  transforms, sampling, captures and detected problems) for all ingestors and
  analyzers, with the label `instance_id`. The ingestors and the analyzers
  export only the metrics of their own health. Scrape all roles, and change
  the alerts that read the pipeline metrics from an ingestor or an analyzer.
  Update all roles together
  ([docs/self-metrics.md](docs/self-metrics.md#pipeline-metrics-on-main)).
- **Import the Grafana dashboards again.** Their rows and queries changed
  ([docs/dashboards.md](docs/dashboards.md)).
- **Set the partition count before the first start of a distributed setup.**
  At most one analyzer works on each partition of `shared_storage.partitions`
  (default 8), and you cannot change the count later for the same storage
  ([docs/roles.md](docs/roles.md#how-many-instances)).
- Two self-metric groups are new because they were split: `received` (was in
  `core`) and `persistence` (was in `captures`). Both are on by default. If
  you turned `captures` off, turn `persistence` off too.
- The MCP server lists only the tools that its client can use. To change the
  cluster through MCP, add the user of the MCP server (for example
  `basic:mcp`) to `shared_storage.settings_editors` and `traffic_editors`
  ([docs/mcp.md](docs/mcp.md#tools-and-rights)).
- The MCP server gives each client a role, `read` or `write`. Tokens and OAuth
  clients without a role keep `write`
  ([docs/mcp-roles.md](docs/mcp-roles.md)).
- **Cluster** (Main) and **Health** (standalone) are now the first tab of the
  top bar. Overview stays the page that opens by default.
- **Cluster › Settings** shows a revision for the settings of each instance,
  in place of a version pair ([docs/cluster.md](docs/cluster.md#revisions)).
  On Main, `POST /api/v1/pii/redact` answers `revision` in place of `version`.
- `GET /api/v1/cluster/partitions` and the MCP tool `list_partitions` give at
  most 10 streams for each partition. `?partition=N` gives all streams of one
  partition.
- When you switch `persist` off for a capture, the next save removes its
  stored copy. Before, the capture came back at the next start
  ([docs/storage.md](docs/storage.md)).
- Stored captures are about 27% smaller. Release 0.2.0 reads them too, but
  0.1.x does not.
- The proxy sets the Go memory limit to 90% of the memory limit of its
  container. Set `GOMEMLIMIT` to use another value.

### New

- **Highly available Main**: with `leader_election.enabled`, one replica leads
  and the standbys take over in 2 to 11 seconds. `GET /leaderz` tells a load
  balancer which one serves the UI
  ([docs/high-availability.md](docs/high-availability.md)).
- **Config from an OpAMP server**: with `opamp.client.enabled`, SwissKnife
  gets a part of its config over the standard protocol. A config is applied
  all or nothing, and the managed settings are read-only in the UI, the API
  and MCP. In a distributed setup, Main is the agent for the complete
  cluster. The Agents page can send a config to another SwissKnife. Off by
  default ([docs/opamp-client.md](docs/opamp-client.md)).
- **High cardinality check**: set `limits.max_metric_series` and
  `limits.max_attribute_values`. A finding names the metric and the attribute
  that causes the series. The opt-in metric
  `otel_swissknife_cardinality_over_limit` is for alerts
  ([docs/limits.md](docs/limits.md#cardinality-limits)).
- **Cluster diagram**: Cluster › Health shows Main, the ingestors, the
  analyzers and the shared storage, with their state and last heartbeat.
  Processes that went away stay for `shared_storage.show_gone` (default 1h)
  ([docs/cluster.md](docs/cluster.md#diagram)).
- **Pipeline in the Data flow map**: the switch **Include OTEL Pipeline**
  shows the transforms, filters and sampling of each signal, and the items
  that each step dropped
  ([docs/pipeline-map.md](docs/pipeline-map.md#pipelines)).
- **MCP sign-in**: basic auth with a list of users, roles from a claim of the
  OAuth token, and SAML through an identity provider, with a Keycloak example
  ([docs/mcp-roles.md](docs/mcp-roles.md#saml)). The MCP server logs each
  change with the tool and the client.
- **Self-metrics**: the opt-in groups `shared_storage`, `control_plane`, `api`,
  `leader_election` and `opamp_client`, each with its own dashboard row, and
  `otel_swissknife_settings_revision_info` on the ingestors and the analyzers
  ([docs/self-metrics.md](docs/self-metrics.md#groups)).
- **Protected metrics**: the metrics path of all roles and of the MCP server
  can have authentication, and the metrics listener can have HTTPS and mTLS.
  Off by default
  ([docs/self-metrics.md](docs/self-metrics.md#authentication-of-the-metrics-path)).
- **Logs**: the MCP server has `logs.level` and `logs.format`. The lines of
  the distributed roles name their role and instance. The level `debug` shows
  each API request, periodic task and command.
- The Cluster page has a **Refresh** button and an **Auto-refresh** list.
- Less work on large setups: an ingestor writes fewer and larger segments,
  and a refresh of Main does not grow with the partitions times the
  ingestors. `analyzer.compaction.parallelism` (default 2) sets how many
  partitions an analyzer compacts at the same time
  ([docs/analyzer.md](docs/analyzer.md#configuration)).
- Less CPU and memory for compression and for OTLP/JSON.

### Fixed

- A change of `encryption_key` now writes all stored data again at the start,
  also the captures of older starts and the stats history. Before, you could
  not read them after you removed the old key
  ([docs/storage.md](docs/storage.md#encryption)).
- A stored item no longer keeps the status `pending` after a restart when the
  answer of the destination came after the save. Without an answer, the
  status is `unknown`.
- A SQLite database without `data_dir` no longer grows at each restart: the
  retention removes the items of older starts. SQLite also keeps the counters
  of a capture without items.
- The file store waits for the disk at each write, and removes the temporary
  files of a write that did not finish.
- The stats history has the rows of the hours in which the proxy stopped.
- A metrics or reload path that SwissKnife uses itself, such as `/livez`,
  gives a clear error at the start. Before, the process stopped with a panic.
- The step editor (Pipeline › Transforms) no longer breaks the page when you
  choose the Profiles signal.
- In a distributed setup, the Duplicates and Clock skew views show the
  settings that the analyzers use, and Duplicates shows the number of items
  in memory.
- An analyzer with a long backlog on a very slow storage could stop to make
  progress.
- The Cluster page no longer fails with a timeout when many ingestors and
  partitions make the read of the backlog longer than 30 seconds.
- With `log-format json`, an error that stops the start and the errors of the
  own OTLP export are JSON too.
- On Main, the page does not flicker when you select another process in
  **Cluster › Logs and metrics** or another ingestor in **Pipeline**.
- In the diagrams, a box that you drag stays under the pointer when new data
  comes. **Fit** puts the boxes back.
- The Cluster page shows `stale` in yellow and `offline` in red.
- The buttons, tables and chart axes are aligned better.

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
