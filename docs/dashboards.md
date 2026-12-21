# Grafana dashboards

The folder [`dashboards/`](../dashboards/) contains Grafana dashboards for the self-metrics of the proxy. The proxy shows these metrics on `/metrics` (see [Operations](operations.md)).

## Dashboards

| File | Contents |
|---|---|
| [`otel-swissknife.json`](../dashboards/otel-swissknife.json) | The self-metrics of the proxy, with one row for each feature area. |
| [`otel-swissknife-mcp.json`](../dashboards/otel-swissknife-mcp.json) | The self-metrics of the MCP server: tool calls by tool and result, call duration percentiles, refused requests, and requests by method and protocol version (see [MCP server](mcp.md)). |

## Rows

Each row is one self-metric group (see [Self-metrics](self-metrics.md)). The title of a row starts with the name of its group. If you turn off a group, collapse its row or remove it. The `core` and `destinations` rows are open. The other rows are collapsed.

| Row | Panels |
|---|---|
| `core` (always on) | Version, received items, rejected requests by reason, requests not inspected, requests by transport, items, bytes and error items by signal, profile requests and bytes |
| `runtime` | Goroutines, memory, CPU, allocations and GC cycles, uptime |
| `destinations` | Failed and dropped requests, sent requests, retries, sent, failed and rejected items, failed items % per destination and in total, queue depth, average latency, batches, destination health, injected faults |
| `destination_histograms` (off by default) | p50, p95 and p99 of the send latency, the payload size and the items for each request. Needs the group `destination_histograms` (see [Destination stats](destination-stats.md)). |
| `transforms` | Items, dropped items and errors of each transform and filter step |
| `captures` | Matched items and buffered items for each capture, saves to the capture store by result, and the writes and the size of the [stats history](stats-history.md) |
| `sampling` | Spans kept and dropped by the head and tail samplers, tail-sampled traces, traces that wait for a decision. Needs the `sampling` section (see [Sampling](sampling.md)). |
| `limits` | Limit violations by rule and by signal. Needs the `limits` section (see [Backend limits](limits.md)). |
| `clock_skew` | Items ahead of the proxy clock, and late items, by signal |
| `pii` | PII findings by signal and kind |
| `duplicates` | Duplicate items and the duplicate ratio, by signal |
| `pipeline_map` | Active services, by signal |
| `arrow` | Arrow bytes and OTLP bytes, the size ratios, the Arrow batches and the receiver streams. Needs `receivers.arrow` or a destination of type `arrow`. |
| `ingest` | Accepted events and failures by source protocol, the commit wait, offloaded payloads, the archive segments, retries and backpressure, the pending bytes and the source offset commits. Only the `ingestor` role has these metrics. See [distributed ingestion](ingest.md). |
| `analyzer` | Handled, duplicate and bad events, the processing lag of each analyzer, the leases held and lost, the processed, compacted and expired segments, and the failed steps. Only the `analyzer` role has these metrics. See [analyzer processing](analyzer.md). |
| `opamp` | Connected and disconnected agents, and the OpAMP messages. Needs `opamp.listen`. |

To hide a row that you do not use, collapse it and save the dashboard. To remove a row, open the row menu and select **Remove**.

## Variables

- `datasource`: the Prometheus data source.
- `job` and `instance`: the scrape targets of the proxy. The default is all targets.
- `destination`: the destinations. The default is all destinations.

The MCP dashboard has `job` and `instance` variables for the scrape targets of the MCP server.

## Install

1. Make Prometheus scrape `/metrics` of the proxy.
2. In Grafana, select **Dashboards > New > Import**.
3. Upload a JSON file from `dashboards/`.

Alternatively, use Grafana provisioning. The Docker Compose demonstration ([`examples/docker-compose/`](../examples/docker-compose/compose.yaml)) does this. It starts Prometheus and Grafana. Open http://localhost:3000 to see the dashboards.

The dashboards use the Prometheus names. If you export the self-metrics over OTLP, the names use dots and have no `_total` suffix. Then the queries do not agree.

## Tests

`internal/selftel/dashboards_test.go` runs in CI with the other Go tests. It checks these items:

- Each file is valid JSON and has a unique `uid`, a title, a description, the `otel-swissknife` tag and a `datasource` variable.
- The first panel is a row. Each row has a unique title. An open row holds no panels.
- Each panel has a known type, a position in the 24-column grid and a unique ID. Each query uses `${datasource}` and `[$__rate_interval]`.
- Each metric name in a query exists in the code. The test turns on all opt-in metrics. The MCP dashboard uses only the metrics of the MCP server, and the other dashboards use only the metrics of the proxy.
- Each metric that the code exports is in a dashboard.
- Each row of the proxy dashboard has the title `<group>: ...`. Its panels use only the metrics of that group and of `core`. Each group has a row.

Thus a new metric fails the test until a dashboard shows it.

## Keep the dashboards up to date

When a change adds, removes or renames a self-metric, update the dashboards in the same pull request:

1. Add the panels to the row of the group of the metric. For a new group, add a new row, collapsed, with the title `<group>: ...` (see [Self-metrics](self-metrics.md#add-a-metric)).
2. Put the metrics of the MCP server in `otel-swissknife-mcp.json`.
3. Update the table of rows in this document.
4. Run `go test ./internal/selftel/`.
