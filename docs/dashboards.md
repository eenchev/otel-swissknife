# Grafana dashboards

The folder [`dashboards/`](../dashboards/) contains Grafana dashboards for the self-metrics of the proxy. The proxy shows these metrics on `/metrics` (see [Operations](operations.md)).

## Dashboards

| File | Contents |
|---|---|
| [`otel-swissknife.json`](../dashboards/otel-swissknife.json) | The self-metrics of the proxy, with one row for each feature area. |
| [`otel-swissknife-mcp.json`](../dashboards/otel-swissknife-mcp.json) | The self-metrics of the MCP server: tool calls by tool and result, call durations and refused requests (see [MCP server](mcp.md)). |

## Rows

Each feature area has its own row. You can collapse a row, or remove it, as one unit. Rows for opt-in features are collapsed by default.

| Row | Metrics | Default |
|---|---|---|
| Overview | Version, received items, rejected, failed and dropped requests | Open |
| Receivers | Requests by signal and transport, items, bytes, error items, rejected requests, requests not inspected. Kafka and the protocol bridges show as transports. | Open |
| Destinations | Sent, failed and dropped requests, retries, items, queue depth, average latency, batches sent | Open |
| Destination stats | p50, p95 and p99 of the send latency, the payload size and the items for each request | Collapsed. Needs `destination_stats.histograms: true` and `export: true` (see [Destination stats](destination-stats.md)). |
| Captures | Matched items and buffered items for each capture | Collapsed |
| Sampling | Spans kept and dropped by the head and tail samplers, tail-sampled traces, traces that wait for a decision | Collapsed. Needs the `sampling` section (see [Sampling](sampling.md)). |
| Clock skew | Items ahead of the proxy clock, and late items, by signal | Collapsed |
| PII | PII findings by signal and kind | Collapsed |
| Duplicates | Duplicate items and the duplicate ratio, by signal | Collapsed |
| Pipeline map | Active services, by signal | Collapsed |
| OTel Arrow (opt-in: receivers.arrow, type: arrow) | Arrow bytes and OTLP bytes (plain and zstd), the size ratios and the Arrow batches, by side and destination, and the open and refused receiver streams | Collapsed |
| Profiles | Export requests of profiles by transport, profile bytes | Collapsed |
| OpAMP agents (opt-in: opamp.listen) | Connected and disconnected agents, and the OpAMP messages | Collapsed |
| Backend limits | Limit violations by rule and by signal | Collapsed. Needs the `limits` section (see [Backend limits](limits.md)). |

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

Thus a new metric fails the test until a dashboard shows it.

## Keep the dashboards up to date

When a change adds, removes or renames a self-metric, update the dashboards in the same pull request:

1. Add the panels to the row of the feature. If the feature is new, add a new row. If the feature is opt-in, collapse the row and write the configuration key in the row title.
2. Put the metrics of the MCP server in `otel-swissknife-mcp.json`.
3. Update the table of rows in this document.
4. Run `go test ./internal/selftel/`.
