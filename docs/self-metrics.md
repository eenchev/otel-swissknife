# Self-metrics

The proxy makes metrics about itself. It shows them on `/metrics` in Prometheus format, and it can push them over OTLP (see [Operations](operations.md)). The Grafana dashboards in `dashboards/` show them (see [Grafana dashboards](dashboards.md)).

The metrics are in groups. You can turn each group on or off. A group that is off is not on `/metrics` and is not in the OTLP export. Use this to make fewer series in your metrics backend.

## Groups

| Group | Default | Metrics |
|---|---|---|
| `core` | Always on | Build info, the runtime role (`otel_swissknife_role`), the revision of the [settings from Main](cluster.md#revisions) (`otel_swissknife_settings_revision_info`, ingestors and analyzers), received requests, items, bytes and error items, rejected requests by reason, requests not inspected, profile requests and bytes |
| `runtime` | On | `go_goroutines`, `go_memstats_*`, `go_gc_cycles_total`, `process_cpu_seconds_total`, `process_start_time_seconds`, `process_resident_memory_bytes` (Linux only) |
| `destinations` | On | Sent, failed and dropped requests and items, retries, queue depth, latency, batches, `otel_swissknife_destination_health`, `otel_swissknife_destination_injected_faults_total` |
| `destination_histograms` | Off | Send latency, payload size and items per request histograms. This group is the only switch of the histograms: when it is on, the proxy keeps them, shows them in the UI and puts them in the self-metrics (see [Destination stats](destination-stats.md)). |
| `transforms` | On | `otel_swissknife_processor_items_total`, `otel_swissknife_processor_dropped_items_total`, `otel_swissknife_processor_errors_total` |
| `captures` | On | Matched and buffered items of each capture, the feed rate of each capture (`otel_swissknife_capture_feed_rate`, items/s of the last 10 s; see [Item feed](item-feed.md)), saves to the [capture store](storage.md) by result (`otel_swissknife_capture_store_saves_total`), the rows written to the [stats history](stats-history.md) by result (`otel_swissknife_stats_history_writes_total`) and its size by step (`otel_swissknife_stats_history_bytes`) |
| `sampling` | On | Spans and traces that the head and tail samplers kept or dropped |
| `checks` | On | Schema and semantic-convention problems by signal, rule and level (`otel_swissknife_check_issues_total`; see [Detected problems](dashboards.md#detected-problems)) |
| `limits` | On | Items and requests over a backend limit |
| `clock_skew` | On | Items ahead of the proxy clock, and late items |
| `pii` | On | Values that look like personal data or secrets |
| `duplicates` | On | Items that the proxy received again in the duplicate window |
| `pipeline_map` | On | Services that sent items in the last minute |
| `arrow` | On | OTel Arrow bytes, batches and receiver streams |
| `ingest` | On | Ingestor role only: accepted and failed events by source protocol, the commit wait, archive segments, retries, backpressure and source offset commits (see [distributed ingestion](ingest.md)) |
| `analyzer` | On | Analyzer role only: handled, duplicate and bad events, processed, compacted and expired segments, leases, lost leases, failed steps and the processing lag (see [analyzer processing](analyzer.md)) |
| `cluster` | On | Main role only: the processes by role and health, the heartbeat age, the archive backlog and the capture catalog sync (see [cluster status](cluster.md#metrics)) |
| `opamp` | On | OpAMP agents and messages |

A group shows only the metrics of the features that you use. For example, the `sampling` group has no series if there is no `sampling` section.

The `core` group is always on. The dashboards and the readiness checks need it.

## Configuration

```yaml
self_metrics:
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
- **Reload**: a config reload applies the `self_metrics` section of the file (see [Config reload](config-reload.md)).

## Metrics in this group set

These metrics and labels are new in version 0.0.6:

| Metric | Labels | Function |
|---|---|---|
| `otel_swissknife_rejected_requests_total` | `signal`, `reason` | Requests that the proxy refused. The label `reason` is new. It is `decode` (the body is not valid), `too_large` (over the size limit) or `unauthenticated` (no valid receiver token). |
| `otel_swissknife_destination_health` | `destination`, `protocol`, `state` | 1 for the current state of the destination (`ok`, `failing`, `idle` or `disabled`), 0 for the other states. |
| `otel_swissknife_destination_injected_faults_total` | `destination`, `protocol`, `kind` | Faults that fault injection added: `error`, `timeout` or `partial` (see [Fault injection](fault-injection.md)). |
| `otel_swissknife_processor_items_total` | `processor`, `type`, `signal` | Items that a transform or filter step saw. |
| `otel_swissknife_processor_dropped_items_total` | `processor`, `type`, `signal` | Items that a filter step dropped. |
| `otel_swissknife_processor_errors_total` | `processor`, `type`, `signal` | Statement and condition errors of a step. |

The memory of the captures is in the Go heap. Use `go_memstats_heap_inuse_bytes` to see it.

## Dashboards

The dashboards are in one folder for each setup: `standalone/`, and `distributed/` with one dashboard for each role. A dashboard has one row for each group of its role, in the order of the table above. The title of a row starts with the name of its group, for example `runtime: Go runtime and process`. If a group is off, collapse its row or remove it. The `core` and `destinations` rows are open. The other rows are collapsed.

A test makes sure that each row uses only the metrics of its group and of `core` (see [Grafana dashboards](dashboards.md#tests)).

## Add a metric

1. Start the metric name with the prefix of its group. `internal/selftel/groups.go` gives the group of a name by its prefix. A name with no known prefix is in `core`.
2. For a new group, add it to `MetricGroups` in `internal/config/selfmetrics.go`, add its prefix, and add a row to the dashboard source (`internal/dashgen/source.json`, then `make dashboards`).
3. Add a panel to the row of the group, and update this document.
