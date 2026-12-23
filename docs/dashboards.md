# Grafana dashboards

The folder [`dashboards/`](../dashboards/) contains Grafana dashboards for the self-metrics of the proxy. The proxy shows these metrics on `/metrics` (see [Operations](operations.md)). Each folder is for one setup:

| File | Contents |
|---|---|
| [`standalone/otel-swissknife.json`](../dashboards/standalone/otel-swissknife.json) | The `standalone` role: all groups of a standalone process. |
| [`distributed/main.json`](../dashboards/distributed/main.json) | The `main` role of a distributed setup ([roles](roles.md)): the pipeline of all ingestors and analyzers ([Pipeline metrics on Main](self-metrics.md#pipeline-metrics-on-main)) and the state of the cluster. |
| [`distributed/ingestor.json`](../dashboards/distributed/ingestor.json) | The health of the ingestors: the process, the durable ingestion and its storage. |
| [`distributed/analyzer.json`](../dashboards/distributed/analyzer.json) | The health of the analyzers: the process, the archive processing and its storage. |
| [`mcp/otel-swissknife-mcp.json`](../dashboards/mcp/otel-swissknife-mcp.json) | The MCP server (all setups): tool calls by tool and result, call duration percentiles, refused requests, and requests by method and protocol version (see [MCP server](mcp.md)). |

The `job` and `instance` variables of a proxy dashboard show only the processes of its role (`otel_swissknife_role`), also when you select **All**.

## Rows

Each row is one self-metric group (see [Self-metrics](self-metrics.md)). The title of a row starts with the name of its group. If you turn off a group, collapse its row or remove it. The `core` and `destinations` rows are open. The other rows are collapsed.

A dashboard has only the rows of the groups that its role has:

| Dashboard | Rows |
|---|---|
| standalone | All rows, but not `ingest`, `analyzer`, `cluster`, `leader_election`, `shared_storage` and `control_plane` |
| main | All rows, but not `persistence`, `ingest` and `analyzer` |
| ingestor | `core`, `runtime`, `persistence`, `ingest`, `shared_storage`, `control_plane` |
| analyzer | `core`, `runtime`, `persistence`, `analyzer`, `shared_storage`, `control_plane` |

## Detected problems

The proxy shows the problems that it finds as metrics, when their group is on:

| Problem | Metric | Group |
|---|---|---|
| Schema and semantic-convention problems (missing `service.name`, wrong types, deprecated or bad names, invalid ids) | `otel_swissknife_check_issues_total{signal, rule, level}` | `checks` |
| Data over a backend limit | `otel_swissknife_limit_violations_total{signal, rule}` | `limits` |
| High cardinality | `otel_swissknife_cardinality_over_limit{rule, metric, attribute}` | `cardinality` (off by default) |
| Clock skew | `otel_swissknife_clock_skew_items_total{signal, kind}` | `clock_skew` |
| Personal data or secrets | `otel_swissknife_pii_findings_total{signal, kind}` | `pii` |
| Duplicate items | `otel_swissknife_duplicate_items_total{signal}` | `duplicates` |

The labels have a fixed set of values: no service names, attribute keys or values. The one exception is the group `cardinality`: it has the names of metrics and attribute keys, in at most 100 series. A contract check (`otel-swissknife contract`, or the contract API on a capture) runs on request, not on the live data, so it has no metric.

| Row | Panels |
|---|---|
| `core` (always on) | Version, requests not inspected, and the role and version of each process |
| `runtime` | Goroutines, memory, CPU, allocations, GC cycles, uptime |
| `received` | Received items, rejected requests by reason and by signal, requests by transport, items, bytes and error items by signal, profile requests and bytes |
| `destinations` | Failed and dropped requests, sent requests, retries, sent, failed and rejected items, failed items % per destination and in total, queue depth, average latency, batches, destination health, injected faults |
| `destination_histograms` (off by default) | p50, p95 and p99 of the send latency, p50 and p95 of the payload size and of the items for each request, and the send attempts, bytes and items. Needs the group `destination_histograms` (see [Destination stats](destination-stats.md)). |
| `transforms` | Items, dropped items and errors of each transform and filter step |
| `captures` | Matched items and buffered items for each capture |
| `sampling` | Spans kept and dropped by the head and tail samplers, tail-sampled traces, traces that wait for a decision. Needs the `sampling` section (see [Sampling](sampling.md)). |
| `checks` | Schema and semantic-convention problems by rule and level, and by signal (the Checks tab). |
| `limits` | Limit violations by rule and by signal. Needs the `limits` section (see [Backend limits](limits.md)). |
| `cardinality` (off by default) | Metrics with too many series and attributes with too many values, by name. Needs the group `cardinality` and the [cardinality limits](limits.md#cardinality-limits). |
| `clock_skew` | Items ahead of the proxy clock, and late items, by signal |
| `pii` | PII findings by kind and by signal |
| `duplicates` | Duplicate items and the duplicate ratio, by signal |
| `pipeline_map` | Active services, by signal |
| `arrow` | Arrow bytes and OTLP bytes, the size ratios, the Arrow batches and the receiver streams. Needs `receivers.arrow` or a destination of type `arrow`. |
| `ingest` | Accepted events and failures by source protocol, the commit wait, the time of each stage of a segment write, offloaded payloads, the archive segments, retries and backpressure, the pending bytes and the source offset commits. Only the `ingestor` role has these metrics. See [distributed ingestion](ingest.md). |
| `analyzer` | Handled, duplicate and bad events, the processing lag of each analyzer, the leases held and lost, the processed, compacted and expired segments, and the failed steps. Only the `analyzer` role has these metrics. See [analyzer processing](analyzer.md). |
| `cluster` | The processes by role and health, the oldest heartbeat, the partitions and the leased partitions, the pending events and bytes, the oldest pending event, the analyzers behind the capture catalog and the read errors. Only the `main` role has these metrics. See [cluster status](cluster.md#metrics). |
| `leader_election` | The replica of Main that leads, the new leaders, the age of the lease and the failed requests for it. Needs `cluster.leader_election.enabled`. See [high availability](high-availability.md#metrics). |
| `persistence` | Saves to the capture store by result, and the writes and the size of the [stats history](stats-history.md) |
| `shared_storage` (off by default) | Requests by operation and result, errors, duration percentiles, bytes and requests in flight. Needs the group `shared_storage`. |
| `control_plane` (off by default) | Runs and failures of the periodic tasks, the age of the last good run, the commands, the preflight checks and the published settings. Needs the group `control_plane`. |
| `api` (off by default) | API requests by area and status code, errors and duration percentiles. Needs the group `api`. |
| `opamp` | Connected and disconnected agents, and the OpAMP messages. Needs `opamp.server.listen`. |
| `opamp_client` (off by default) | The connection to the OpAMP server, the managed sections, the configs by result and the failed connections. Needs `opamp.client` and the group `opamp_client`. See [OpAMP client](opamp-client.md#metrics). |

To hide a row that you do not use, collapse it and save the dashboard. To remove a row, open the row menu and select **Remove**.

## Variables

- `datasource`: the Prometheus data source.
- `job` and `instance`: the scrape targets of the role. The default is all targets of the role.
- `destination`: the destinations (standalone and Main). The default is all destinations.
- `process` (**Ingestor or analyzer**, on the dashboard of Main only): the `instance_id` of the pipeline metrics. The default is all processes. The duplicate ratio always uses the received items of all ingestors.

The MCP dashboard has `job` and `instance` variables for the scrape targets of the MCP server. Its `runtime` row needs `metrics.groups.runtime: true` in the MCP config.

## Install

1. Make Prometheus scrape `/metrics` of the proxy. In a distributed setup, scrape each process. If the metrics path has [authentication](self-metrics.md#authentication-of-the-metrics-path), give Prometheus the credentials.
2. In Grafana, select **Dashboards > New > Import**.
3. Upload a JSON file from the folder of your setup in `dashboards/`.

Alternatively, use Grafana provisioning with `foldersFromFilesStructure: true`: each folder of `dashboards/` becomes a Grafana folder. The Docker Compose demonstration ([`examples/docker-compose/`](../examples/docker-compose/compose.yaml)) does this. It starts Prometheus and Grafana. Open http://localhost:3000 to see the dashboards.

The dashboards use the Prometheus names. If you export the self-metrics over OTLP, the names use dots and have no `_total` suffix. Then the queries do not agree.

## Tests

`internal/selftel/dashboards_test.go` runs in CI with the other Go tests. It checks these items:

- Each file is valid JSON and has a unique `uid`, a title, a description, the `otel-swissknife` tag and a `datasource` variable.
- The first panel is a row. Each row has a unique title. An open row holds no panels.
- Each panel has a known type, a position in the 24-column grid and a unique ID. Each query uses `${datasource}` and `[$__rate_interval]`.
- The variables `job` and `instance` have no custom value for **All**. Thus **All** selects only the processes in the list, not each program that Prometheus scrapes.
- A sum of rates has a unit per second (`ops`, `reqps` or `Bps`), and other queries do not. Each stat panel sets its color thresholds.
- Each metric name in a query exists in the code. The test turns on all opt-in metrics. The MCP dashboard uses only the metrics of the MCP server, and the other dashboards use only the metrics of the proxy.
- Each metric that the code exports is in a dashboard.
- Each row of the source has the title `<group>: ...`. Its panels use only the metrics of that group and of `core`. Each group has a row.
- The files in `standalone/` and `distributed/` are the output of the generator (`internal/dashgen/dashgen_test.go`). Each has only the rows of its role, without gaps or overlaps.

Thus a new metric fails the test until a dashboard shows it.

## Keep the dashboards up to date

When a change adds, removes or renames a self-metric, update the dashboards in the same pull request:

1. Edit the source, [`internal/dashgen/source.json`](../internal/dashgen/source.json). It has one row for each group. Add the panels to the row of the group of the metric. For a new group, add a new row, collapsed, with the title `<group>: ...` (see [Self-metrics](self-metrics.md#add-a-metric)), and add the group to the roles that have it in `internal/dashgen/dashgen.go`.
2. Run `make dashboards`. It writes the files in `standalone/` and `distributed/`. Do not edit these files.
3. Put the metrics of the MCP server in `mcp/otel-swissknife-mcp.json`.
4. Update the tables of rows in this document.
5. Run `go test ./internal/selftel/ ./internal/dashgen/`.
