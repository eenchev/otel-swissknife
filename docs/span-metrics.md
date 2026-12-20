# Span-metrics preview

This document tells how to see the metrics that the Collector `spanmetrics` connector makes from your spans, before you deploy the connector. The preview follows the connector of Collector contrib v0.167.0.

## Purpose

The `spanmetrics` connector makes RED metrics from spans: the rate of calls, the errors and the duration. Each set of dimension values is one series. Too many dimensions, or a dimension with many values, make too many series. The metrics backend then becomes slow and expensive.

The preview uses the captured spans. It shows the series, the counts and the duration percentiles. It also gives the connector YAML for your settings.

The chart above the view shows the span duration (p50, p95, p99) of each second of the last 5 minutes, for all spans that the proxy received. See [rate chart](rate-chart.md).

## How it works

The proxy reads the spans of a traces capture or of the traces live tail. You can set a time window. The proxy then does the same steps as the connector:

1. It gets the dimension values of each span.
2. It puts the spans with the same values into one series.
3. It counts the calls and puts each duration into a histogram bucket.

The metric names are `<namespace>.calls` and `<namespace>.duration`. With the options, the connector also makes `<namespace>.duration_self_time` and `<namespace>.events`. The default namespace is `traces.span.metrics`.

The default dimensions are `service.name`, `span.name`, `span.kind`, `status.code` and `collector.instance.id`. The values have the connector format, for example `SPAN_KIND_SERVER` and `STATUS_CODE_ERROR`. Each Collector has a random `collector.instance.id`. The preview shows `<instance id>`. This dimension does not change the number of series of one Collector.

The connector drops the spans that have no `service.name` resource attribute. The preview also drops them and shows a warning.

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
| Extra dimensions | One row for each dimension (`dimensions`). Type a name or a glob, and optionally a default value. Click **+ dimension** to add a row and **✕** to remove it. The proxy looks for the attribute in the span first, then in the resource. If no value is found, the series gets the default. Without a default, the series does not have this dimension. The page marks a bad row in red and disables **Preview** until you correct it. See [Row checks](#row-checks). |
| Calls only | Dimensions of the calls metric only (`calls_dimensions`). |
| Duration only | Dimensions of the duration and self-time metrics only (`histogram.dimensions`). |
| Metrics | **duration** off sets `histogram.disable`. **self time** sets `histogram.self_time`. **events** sets `events.enabled`. **exemplars** sets `exemplars.enabled`. |
| Event dimensions | The dimensions of the events metric (`events.dimensions`), for example `exception.type`. The proxy looks in the span, then in the event, then in the resource. Necessary when events are on. |
| Exemplars per data point | `exemplars.max_per_data_point`. Empty is 5. |
| Resource key attributes | The resource attributes of the resource key (`resource_metrics_key_attributes`). Empty is all resource attributes. |
| Scope dimensions | Scope names, separated by commas (`include_instrumentation_scope`). A span of one of these scopes gets the dimensions `span.instrumentation.scope.name` and `span.instrumentation.scope.version`. See [Scope dimensions](#scope-dimensions). |
| Cardinality limit | The maximum number of series for each metric and resource key (`aggregation_cardinality_limit`). Empty is no limit. See [Cardinality limit](#cardinality-limit). |
| Options | **sampling.method** sets `enable_metrics_sampling_method`. **resource attributes** sets `add_resource_attributes`. |

A name with `*`, `?`, `[` or `{` is a glob. The dot separates the parts of a key: `*` matches in one part, `**` matches over parts. For example, `k8s.*.name` matches `k8s.pod.name` but not `k8s.pod.label.name`. Each matching span or resource attribute becomes a dimension. A glob cannot have a default. It must not match a default dimension.

### Self time

The self time of a span is its duration without the time of its children. When two children run at the same time, the time counts one time. The connector computes the self time in each batch. It needs the complete trace in the batch. The preview uses all spans of the capture as one batch. A trace with a span ID two times, or a trace with a root span and a span whose parent is not there, gets no self time.

### Scope dimensions

The connector does not use the scope in the series key. When spans of two scopes have the same other dimensions, they go into one series. That series has the scope of its first span. The preview does the same. Thus a scope dimension does not make more series.

### Cardinality limit

With a limit, each resource key can have the given number of series for each metric. A span of a new series after the limit goes into the overflow series. The overflow series has only the dimension `otel.metric.overflow=true`. The preview reads the spans in the sequence of the capture, as the connector reads them in one batch. Use the limit to see which series a backend would lose.

### Sampled spans

A span can have a sampling threshold in its trace state, for example `ot=th:8` (50 %). The connector then counts the span as more than 1: 2 for `th:8`, 4 for `th:c`. The calls, the errors, the histogram counts and the sum use this count. When the count is not a whole number, the connector rounds it at random. The preview rounds it to the nearest whole number. The mean is the same.

With **sampling.method**, each series gets the dimension `sampling.method`: `extrapolated` for a span with a threshold, `counted` for the other spans. This dimension is part of the series key.

### Resource attributes

With the default feature gates of v0.167.0, the connector copies the resource attributes to the metrics. Thus `add_resource_attributes` does not change the series. The preview accepts the option and writes it in the YAML.


### Row checks

The page checks each dimension row as the connector does. It shows the problem below the row:

- A row with a default value must have a name.
- A name or glob cannot have spaces or control characters. OpenTelemetry permits all other characters in attribute names.
- A name cannot be a default dimension (`service.name`, `span.name`, `span.kind`, `status.code`, `collector.instance.id`).
- A name cannot be two times in the same list.
- A glob must close each `[ ]` and `{ }`. In a glob, `*` matches one part between dots, `**` matches all parts, `?` matches one character.
- A glob cannot match a default dimension or a name of the same list.

The API makes the same checks, except the check for spaces.

## Result

The first table has one row for each series of the calls metric, with the most calls first. When the duration metric has the same dimensions, the table also shows the duration. Else the duration has a table of its own. Self time and events also have tables of their own. Each row shows:

- the dimension values (`–` is a dimension that the series does not have),
- the calls, the errors and the error rate,
- p50, p95 and p99 in the unit,
- the buckets that have spans,
- the exemplars, when they are on: links to the traces.

The preview keeps the first exemplars of each series. The connector keeps the first exemplars of each resource key in each flush interval.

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
4. Change the settings. The form shows the frequent settings first: the default dimensions, the extra dimensions and the metric options. The other settings are in the closed **Advanced** section: the namespace, the resource keys, the scopes, the cardinality limit, the histogram, the split dimensions and the connector options. The section is open when one of its fields has a value.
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
- `settings` has `namespace`, `dimensions` (`name`, `default` or `glob`), `calls_dimensions`, `exclude_dimensions`, `histogram` (`disable`, `type`, `unit`, `buckets`, `max_size`, `dimensions`, `self_time`), `events` (`enabled`, `dimensions`), `exemplars` (`enabled`, `max_per_data_point`), `resource_metrics_key_attributes`, `include_instrumentation_scope`, `aggregation_cardinality_limit`, `add_resource_attributes` and `enable_metrics_sampling_method`.
- `limit` is the maximum number of rows. The default is 200.

An unknown capture gives the error 404. A capture of a different signal, or incorrect settings, give the error 400.

The answer has the metric names, `dimensions`, `bounds`, the totals (`spans`, `skipped`, `calls`, `errors`, `series_count`, `time_series`), `series`, the tables `duration`, `self_time` and `events` (when they are on), `warnings` and `yaml`. A table has `metric`, `dimensions`, `series_count`, `time_series` and `series`.

## MCP

The [MCP server](mcp.md) has the read tool `preview_span_metrics`. Its arguments are as in the API body.

## Parity with the connector

`make spanmetrics-parity` sends representative traces to the real connector (v0.167.0) and to the preview with the same settings. The test compares each data point: the dimensions, the count, the sum, the buckets, the number of resource keys and the exemplars. CI runs the test. The test is in [internal/spanmetrics/parity](../internal/spanmetrics/parity) and is a Go module of its own.

The preview supports these options of the connector:

`namespace`, `dimensions` (with `name`, `default` and `glob`), `calls_dimensions`, `exclude_dimensions`, `histogram` (`disable`, `unit`, `explicit.buckets`, `exponential.max_size`, `dimensions`, `self_time`), `events` (`enabled`, `dimensions`), `exemplars` (`enabled`, `max_per_data_point`), `resource_metrics_key_attributes`, `include_instrumentation_scope`, `aggregation_cardinality_limit`, `add_resource_attributes` and `enable_metrics_sampling_method`.

The preview will not support these options. They change when and how long the connector sends the metrics, not which series it makes. The API refuses them:

| Option | Why |
|---|---|
| `aggregation_temporality`, `metrics_flush_interval`, `metrics_expiration`, `series_expiration`, `metric_timestamp_cache_size` | The preview is one snapshot of the capture. It has no flush or expiry. |
| `dimensions_cache_size`, `resource_metrics_cache_size` | These limit the memory of the connector. `dimensions_cache_size` is deprecated: use `aggregation_cardinality_limit`. |
| Feature gates | The preview uses the defaults of v0.167.0. |

Other differences:

- A sampling count that is not a whole number is rounded to the nearest number. The connector rounds it at random (see [Sampled spans](#sampled-spans)).
- The connector puts the self times of all traces of a batch in one list by span ID. Two traces with the same span ID can then get wrong self times. The preview computes each trace by itself.

## Example

See [examples/span-metrics](../examples/span-metrics).
