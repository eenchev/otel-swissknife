# Backend limits

This document tells how the proxy finds data that is over the limits of a backend.

## Purpose

Backends reject data that is too large. For example, a backend can reject a request that is too large, an attribute value that is too long or a metric with too many labels. Usually the backend sends only an error code, or it drops the item and tells nobody. The proxy can find these problems before the backend rejects the data.

## How it works

1. You set the limits of your backend in the `limits` section of the config, or in the UI.
2. The proxy examines each request and each item on the inspection workers. The check does not slow down the forwarding.
3. The proxy shows each problem in the **Checks** lens of **Insights** on each signal page, with the level **limit**. The row shows the largest size or count that the proxy saw.
4. The self-metric `otel_swissknife_limit_violations_total{signal, rule}` counts the problems.

The proxy does not change or drop the data. It only shows the problems. To remove or shorten the data, use [Transforms and filters](transforms-and-filters.md).

The checks examine the data as the proxy received it, before the transforms and filters. One set of limits applies to all destinations. If you send data to more than one backend, set the lowest limit of each type.

## Limits

A limit of 0, or a limit that is not set, is off. All limits are off by default.

| Key | Rule | What the proxy compares with the limit |
|---|---|---|
| `max_request_size` | request too large | The size of the export request, after decompression. Use a size such as `4MiB` or `4194304`. |
| `max_attribute_name_length` | name too long | The length of each attribute key, in bytes. |
| `max_attribute_value_length` | value too long | The length of each string or bytes value, in bytes. For an array or a map, the proxy uses the encoded size. |
| `max_attributes` | too many attributes | The number of attributes on a resource, a span or a log record. |
| `max_metric_labels` | too many labels | The number of attributes on a metric data point. |
| `max_log_body_size` | log body too large | The size of the body of a log record. Use a size such as `256KB`. |

The name and value checks apply to the resource attributes and to the attributes of each span, data point and log record.

Prometheus-type backends add labels to each series, for example `__name__`, `job` and `instance`. Thus, set `max_metric_labels` to the limit of the backend minus these added labels.

## Example values

These are the default limits of some backends. The defaults can change between versions. Always compare them with the documentation of your backend version.

| Backend | Limits |
|---|---|
| Grafana Mimir | Label names per series: 30. Label name: 1024 bytes. Label value: 2048 bytes. |
| Grafana Loki | Labels per stream: 15. Label name: 1024 bytes. Label value: 2048 bytes. Log line: 256 KB. |
| gRPC servers | Received message: 4 MiB, unless the server sets a different value. |

The [limits example](../examples/limits/config.yaml) uses these values.

## Configuration

```yaml
limits:
  max_request_size: 4MiB
  max_attribute_name_length: 1024
  max_attribute_value_length: 2048
  max_attributes: 128
  max_metric_labels: 27
  max_log_body_size: 256KB
```

## UI

The **Destinations** stage of the **Pipeline** page has a **Backend limits** form. Type a value and click **Apply**. Click **Simulate this change** to test the limits on captured data first. The proxy uses the new limits for the next data. To keep the limits after a restart, save the config file in **Settings**, or turn on `config.autosave`. A reload of the config file (SIGHUP or the reload endpoint) sets the limits of the file again.

## API

- `GET /api/v1/limits` gives the current limits.
- `PUT /api/v1/limits` sets the limits. The body has the keys of the table above. A key that is not in the body is off. A negative value gives the error 400.
- `GET /api/v1/checks?signal=traces` gives the problems. A limit problem has `"level": "limit"` and the field `max`.

## MCP

The [MCP server](mcp.md) has the tools `get_limits` and `set_limits`. `set_limits` is a write tool. It is not available when `read_only: true`. `get_checks` also gives the limit problems.
