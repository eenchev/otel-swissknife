# Self-metrics

The proxy makes metrics about itself. It shows them on `/metrics` in Prometheus format, and it can push them over OTLP (see [Operations](operations.md)). The Grafana dashboards in `dashboards/` show them (see [Grafana dashboards](dashboards.md)).

The metrics are in groups. You can turn each group on or off. A group that is off is not on `/metrics` and is not in the OTLP export. Use this to make fewer series in your metrics backend.

## Groups

| Group | Default | Metrics |
|---|---|---|
| `core` | Always on | Build info, the runtime role (`otel_swissknife_role`), the revision of the [settings from Main](cluster.md#revisions) (`otel_swissknife_settings_revision_info`, ingestors and analyzers), requests not inspected |
| `runtime` | On | `go_goroutines`, `go_memstats_*`, `go_gc_cycles_total`, `process_cpu_seconds_total`, `process_start_time_seconds`, `process_resident_memory_bytes` (Linux only) |
| `received` | On | Received requests, items, bytes and error items, rejected requests by reason, profile requests and bytes |
| `destinations` | On | Sent, failed and dropped requests and items, retries, queue depth, latency, batches, `otel_swissknife_destination_health`, `otel_swissknife_destination_injected_faults_total` |
| `destination_histograms` | Off | Send latency, payload size and items per request histograms. See [Destination stats](destination-stats.md). |
| `transforms` | On | `otel_swissknife_processor_items_total`, `otel_swissknife_processor_dropped_items_total`, `otel_swissknife_processor_errors_total` |
| `captures` | On | Matched and buffered items of each capture, the feed rate of each capture (`otel_swissknife_capture_feed_rate`, items/s of the last 10 s; see [Item feed](item-feed.md)) |
| `sampling` | On | Spans and traces that the head and tail samplers kept or dropped |
| `checks` | On | Schema and semantic-convention problems by signal, rule and level (`otel_swissknife_check_issues_total`; see [Detected problems](dashboards.md#detected-problems)) |
| `limits` | On | Items and requests over a backend limit |
| `cardinality` | Off | The metrics and the attributes over a [cardinality limit](limits.md#alert), with their names (`otel_swissknife_cardinality_over_limit`) |
| `clock_skew` | On | Items ahead of the proxy clock, and late items |
| `pii` | On | Values that look like personal data or secrets |
| `duplicates` | On | Items that the proxy received again in the duplicate window |
| `pipeline_map` | On | Services that sent items in the last minute |
| `arrow` | On | OTel Arrow bytes, batches and receiver streams |
| `persistence` | On | Not on Main: saves to the [capture store](storage.md) by result (`otel_swissknife_capture_store_saves_total`), the rows written to the [stats history](stats-history.md) by result (`otel_swissknife_stats_history_writes_total`) and its size by step (`otel_swissknife_stats_history_bytes`) |
| `ingest` | On | Ingestor role only: accepted and failed events by source protocol, the commit wait, archive segments, retries, backpressure and source offset commits (see [distributed ingestion](ingest.md)) |
| `analyzer` | On | Analyzer role only: handled, duplicate and bad events, processed, compacted, expired and archived segments, missed records of the [Kafka log](kafka-log.md), leases, lost leases, failed steps and the processing lag (see [analyzer processing](analyzer.md)) |
| `cluster` | On | Main role only: the processes by role and health, the heartbeat age, the archive backlog and the capture catalog sync (see [cluster status](cluster.md#metrics)) |
| `leader_election` | On | Main role with `cluster.leader_election.enabled` only: which replica leads, the age of the lease, the new leaders and the failed requests (see [High availability](high-availability.md#metrics)) |
| `shared_storage` | Off | Distributed roles only: the requests to the [shared storage](shared-storage.md) by operation and result, their duration, the bytes and the requests in flight |
| `control_plane` | Off | Distributed roles only: the periodic tasks, the commands of Main, the preflight checks and the published settings (see [Control plane](#control-plane)) |
| `api` | Off | Standalone and Main only: the requests to the HTTP API by area, method and status code, and their duration |
| `opamp` | On | OpAMP agents and messages |
| `opamp_client` | Off | Standalone and Main with `opamp.client` only: the connection to the OpAMP server, the configs by result and the number of managed sections (see [OpAMP client](opamp-client.md#metrics)) |

A group shows only the metrics of the features that you use. For example, the `sampling` group has no series if there is no `sampling` section.

The `core` group is always on. The dashboards need it.

A new group is off by default when it is not necessary for a usual setup. Each group has its own row on the dashboards.

## Pipeline metrics on Main

In a [distributed setup](roles.md), the ingestors and the analyzers export only the metrics of their own health. Main exports the metrics of the telemetry that they handle. Thus one scrape of Main gives the full pipeline.

| Process | Groups |
|---|---|
| Ingestor | `core`, `runtime`, `persistence`, `ingest`, `shared_storage`, `control_plane` |
| Analyzer | `core`, `runtime`, `persistence`, `analyzer`, `shared_storage`, `control_plane` |
| Main, for all ingestors | `received`, `destinations`, `destination_histograms`, `transforms`, `sampling`, `arrow` |
| Main, for all analyzers | `captures`, `checks`, `limits`, `cardinality`, `clock_skew`, `pii`, `duplicates` |
| Main | `core`, `runtime`, `pipeline_map`, `cluster`, `leader_election`, `shared_storage`, `control_plane`, `api`, `opamp`, `opamp_client` |
| Main that is a [standby](high-availability.md#metrics) | `core`, `leader_election`, `runtime` |

- Each pipeline metric on Main has the label `instance_id`: the ingestor or the analyzer that counted it. To get the value of the cluster, use `sum without (instance_id)`. The metric `otel_swissknife_active_services` of the group `pipeline_map` has no such label, because Main merges the maps. The metric of the group `cardinality` has no such label too, because Main merges the findings.
- Main reads the counters from the live records in the shared storage. Thus the values are some seconds old: `status_interval` plus the time of one read.
- The counters are of the ingestors and the analyzers. When Main starts again, it shows the same values: there is no counter reset. While Main is down, there is a gap in the metrics, but no counts are lost.
- When an ingestor or an analyzer starts again, its counters start at 0, as each Prometheus counter does. When it is offline, its series go away.
- **Reset** in the UI of Main does not change the metrics ([Reset on Main](cluster.md#reset-on-main)). One exception: **Clear** in the Checks lens also removes the series of the group `cardinality`.
- To turn a pipeline group off, change the groups of Main. The groups of the ingestors and the analyzers have no effect on it.

Scrape all processes: Main for the pipeline, and each ingestor and analyzer for its health.

## Control plane

| Metric | Labels | Function |
|---|---|---|
| `otel_swissknife_control_tasks_total` | `task`, `result` | Runs of the periodic tasks, for example `status`, `settings`, `commands`, `capture_catalog`, `stats_history` and `live_record`. |
| `otel_swissknife_control_task_duration_seconds` | `task` | A histogram of the duration of the tasks. |
| `otel_swissknife_control_task_last_success_timestamp_seconds` | `task` | The time of the last good run. An alert on its age finds a process that does not get new settings or captures. |
| `otel_swissknife_control_commands_total` | `kind`, `status` | The [commands of Main](cluster.md#commands-from-main): sent on Main, run on the other processes. |
| `otel_swissknife_control_command_duration_seconds` | `kind` | A histogram of the duration of the commands. On Main, it contains the wait for the answer. |
| `otel_swissknife_control_preflights_total` | `result` | The [preflight](cluster.md#preflight) checks that the process made. |
| `otel_swissknife_control_settings_publishes_total` | `role`, `result` | The settings that Main published. |

## Shared storage and API

| Metric | Labels | Function |
|---|---|---|
| `otel_swissknife_shared_storage_requests_total` | `op`, `result` | `result` is `ok`, `not_found`, `conflict`, `canceled` or `error`. The answers `not_found` and `conflict` are normal. |
| `otel_swissknife_shared_storage_request_duration_seconds` | `op` | A histogram of the duration of the requests. |
| `otel_swissknife_shared_storage_bytes_total` | `direction` | The object bytes: `read` or `written`. |
| `otel_swissknife_shared_storage_in_flight_requests` | | The requests that run now. |
| `otel_swissknife_api_requests_total` | `area`, `method`, `code` | The requests to the API. `area` is the first part of the path after `/api/v1/`. An item stream is `stream`, and an unknown path is `other`. |
| `otel_swissknife_api_request_duration_seconds` | `area` | A histogram of the duration of the requests. An item stream is open for as long as its page, thus the dashboards do not show the area `stream`. |

## Authentication of the metrics path

By default, the metrics path has no authentication. Set `telemetry.metrics.prometheus.auth` to protect it. The setting is the same in all roles, on the UI port and on a separate listener:

```yaml
telemetry:
  metrics:
    prometheus:
      listen: 0.0.0.0:9464
      auth:                            # one or the two
        tokens: ["${file:/secrets/metrics/token}"]   # bearer tokens, 16 characters or more
        basic:
          users:
            - { username: prometheus, password: "${PROM_PASSWORD}" }   # or password_hash (bcrypt)
      tls:                             # only with listen
        cert_file: /secrets/metrics-tls/tls.crt
        key_file: /secrets/metrics-tls/tls.key
        client_ca_file: /secrets/metrics-tls/ca.crt   # optional: mTLS
        client_cert: optional                         # require (default) or optional
```

- A scrape without valid credentials gets 401. After too many wrong passwords, the same limit as for the [UI sign-in](ui-auth.md#basic-auth) applies.
- The credentials open only the metrics path. The users of `ui.auth` cannot read it, and the scraper cannot use the API.
- `/livez` and `/readyz` stay open for the probes. With `client_cert: require`, each client of the listener needs a certificate, also the probes: use TCP probes then. With `client_cert: optional` and without `auth`, the metrics path needs the certificate and the probes do not.
- The metrics on the UI port use the TLS settings of `ui.tls`.
- A change of these settings needs a restart.

The scrape configuration of Prometheus:

```yaml
scrape_configs:
  - job_name: otel-swissknife
    scheme: https
    authorization: { credentials_file: /etc/prometheus/osk-token }
    static_configs:
      - targets: [main:8080, ingestor-1:9464, analyzer-1:9464]
```

The metrics path of the MCP server has its own setting ([MCP server](mcp.md#metrics)).

## Configuration

```yaml
telemetry:
  metrics:
    groups:
      runtime: false                 # no go_ and process_ metrics
      destination_histograms: true   # off by default
```

Set only the groups that you want to change. The proxy refuses an unknown group and `core: false`.

## Change the groups while the proxy runs

- **UI**: open **Health** > **Logs and metrics** → **Self-metrics** (on Main: **Cluster** > **Logs and metrics**). Use the switch of a group. The change has an effect at once. If autosave is on, the proxy also saves it to the config file (see [Configuration](configuration.md)).
- **API**: `GET /api/v1/self-metrics` gives each group of the role of the process (the other groups have no series there) with `name`, `default`, `always`, `help` and `enabled`. `PUT /api/v1/self-metrics` with `{"groups": {"runtime": false}}` replaces the settings. A group that is not in the body goes back to its default.
- **MCP**: the tools `get_self_metric_groups` and `set_self_metric_groups` (see [MCP server](mcp.md)).
- **Distributed setup**: Main can change the groups of [each process](cluster.md#own-logs-and-metrics-of-each-process).
- **Reload**: a config reload applies the `telemetry.metrics.groups` of the file (see [Config reload](config-reload.md)).

## Metrics in this group set

These metrics and labels are new in version 0.0.6:

| Metric | Labels | Function |
|---|---|---|
| `otel_swissknife_rejected_requests_total` | `signal`, `reason` | Requests that the proxy refused. The label `reason` is new. It is `decode` (the body is not valid), `too_large` (over the size limit) `unauthenticated` (no valid receiver token) or `ingest` (an ingestor could not write the request to the shared storage). |
| `otel_swissknife_destination_health` | `destination`, `protocol`, `state` | 1 for the current state of the destination (`ok`, `failing`, `idle` or `disabled`), 0 for the other states. |
| `otel_swissknife_destination_injected_faults_total` | `destination`, `protocol`, `kind` | Faults that fault injection added: `error`, `timeout` or `partial` (see [Fault injection](fault-injection.md)). |
| `otel_swissknife_processor_items_total` | `processor`, `type`, `signal` | Items that a transform or filter step saw. |
| `otel_swissknife_processor_dropped_items_total` | `processor`, `type`, `signal` | Items that a filter step dropped. |
| `otel_swissknife_processor_errors_total` | `processor`, `type`, `signal` | Statement and condition errors of a step. |

The memory of the captures is in the Go heap. Use `go_memstats_heap_inuse_bytes` to see it.

## Dashboards

The dashboards are in one folder for each setup: `standalone/`, and `distributed/` with one dashboard for each role. A dashboard has one row for each group of its role, in the order of the first table. The title of a row starts with the name of its group, for example `runtime: Go runtime and process`. If a group is off, collapse its row or remove it. The `core` and `destinations` rows are open. The other rows are collapsed.

A test makes sure that each row uses only the metrics of its group and of `core` (see [Grafana dashboards](dashboards.md#tests)).

## Add a metric

1. Start the metric name with the prefix of its group. `internal/selftel/groups.go` gives the group of a name by its prefix. A name with no known prefix is in `core`.
2. For a new group, add it to `MetricGroups` in `internal/config/selfmetrics.go`, add its prefix, and add a row to the dashboard source (`internal/dashgen/source.json`, then `make dashboards`).
3. Add a panel to the row of the group, and update this document.
