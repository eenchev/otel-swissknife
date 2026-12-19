# Span-metrics preview

This document tells how to see the metrics that the Collector `spanmetrics` connector makes from your spans, before you deploy the connector.

## Purpose

The `spanmetrics` connector makes RED metrics from spans: the rate of calls, the errors and the duration. Each set of dimension values is one series. Too many dimensions, or a dimension with many values, make too many series. The metrics backend then becomes slow and expensive.

The preview uses the captured spans. It shows the series, the counts and the duration percentiles. It also gives the connector YAML for your settings.

The chart above the view shows the span duration (p50, p95, p99) of each second of the last 5 minutes, for all spans that the proxy received. See [rate chart](rate-chart.md).

## How it works

The proxy reads the spans of a traces capture or of the traces live tail. You can set a time window. The proxy then does the same steps as the connector:

1. It gets the dimension values of each span.
2. It puts the spans with the same values into one series.
3. It counts the calls and puts each duration into a histogram bucket.

The metric names are `<namespace>.calls` and `<namespace>.duration`. The default namespace is `traces.span.metrics`.

The default dimensions are `service.name`, `span.name`, `span.kind` and `status.code`. The values have the connector format, for example `SPAN_KIND_SERVER` and `STATUS_CODE_ERROR`.

An error is a call with the status code `STATUS_CODE_ERROR`. The connector has no separate error metric. Your queries filter the calls by `status.code`.

The connector also uses the resource attributes as a key. It makes one time series for each resource key and each series. The preview counts the resource keys of each series. The total is **time series per metric**.

## Settings

| Setting | Description |
|---|---|
| Namespace | The prefix of the metric names. Empty is `traces.span.metrics`. |
| Histogram | `explicit` (the default) or `exponential`. |
| Unit | `ms` (the default) or `s`. |
| Buckets | The explicit bucket bounds in the unit, separated by commas. Empty is the connector defaults: 2ms, 4ms, 6ms, 8ms, 10ms, 50ms, 100ms, 200ms, 400ms, 800ms, 1s, 1400ms, 2s, 5s, 10s, 15s. |
| Max size | The number of exponential buckets. Empty is 160. |
| Default dimensions | Clear a dimension to remove it (`exclude_dimensions`). |
| Extra dimensions | One per line: `name` or `name=default`. The proxy looks for the attribute in the span first, then in the resource. If no value is found, the series gets the default. Without a default, the series does not have this dimension. |
| Resource key attributes | The resource attributes of the resource key (`resource_metrics_key_attributes`). Empty is all resource attributes. |

## Result

The table has one row for each series, with the most calls first. Each row shows:

- the dimension values (`–` is a dimension that the series does not have),
- the calls, the errors and the error rate,
- p50, p95 and p99 in the unit,
- the buckets that have spans.

The percentiles are estimates from the buckets, as a metrics backend calculates them. A value in the last bucket (above the highest bound) shows as the highest bound.

The table shows a maximum of 200 rows. The counts are of all series.

A warning shows when:

- there are more than 1000 time series for each metric,
- a dimension has more than 100 distinct values,
- the capture samples spans. The counts are then lower than the counts of the Collector.

Below the table is the connector YAML. It has only the settings that are not the defaults, and the two pipelines that use the connector.

## UI

1. Open **Traces**.
2. Click **Span metrics** in the sidebar.
3. Select a capture or the live tail. Optionally, set a time range with the time range button (see [UI and API](ui-and-api.md)).
4. Change the settings.
5. Click **Preview**.

## API

`POST /api/v1/traces/spanmetrics` gives the preview. Example body:

```json
{
  "capture": "tail-traces",
  "from": "2026-12-17T10:00:00Z",
  "settings": {
    "dimensions": [{"name": "http.route"}, {"name": "deployment.environment", "default": "unknown"}],
    "exclude_dimensions": ["span.kind"],
    "histogram": {"type": "explicit", "unit": "ms", "buckets": [5, 50, 500]}
  },
  "limit": 100
}
```

- `capture` is a traces capture ID. Empty is `tail-traces`.
- `source` is `memory` (the default) or `store` (the [capture store](storage.md)).
- `from` and `to` are RFC 3339 times. A time that is not set is no limit.
- `settings` has `namespace`, `dimensions`, `exclude_dimensions`, `histogram` (`type`, `unit`, `buckets`, `max_size`) and `resource_metrics_key_attributes`.
- `limit` is the maximum number of rows. The default is 200.

An unknown capture gives the error 404. A capture of a different signal, or incorrect settings, give the error 400.

The answer has the metric names, `dimensions`, `bounds`, the totals (`spans`, `calls`, `errors`, `series_count`, `time_series`), `series`, `warnings` and `yaml`.

## MCP

The [MCP server](mcp.md) has the read tool `preview_span_metrics`. Its arguments are as in the API body.

## Limits

- The preview does not make the `events` metric, the self-time metric or exemplars.
- It does not use `glob` dimensions, `calls_dimensions` or `histogram.dimensions`.
- It does not add `collector.instance.id`. This attribute does not change the number of series of one Collector.

## Example

See [examples/span-metrics](../examples/span-metrics).
