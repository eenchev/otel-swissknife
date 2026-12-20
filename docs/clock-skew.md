# Clock-skew detector

This document tells how the proxy finds services whose clocks do not agree with the clock of the proxy.

## Purpose

When the clock of a host is incorrect, the backend shows its data at the wrong time. Spans can show before their parents, metrics can be missing from a dashboard, and some backends reject data that is too old or in the future. The detector compares the time of each item with the time when the proxy received it.

## How it works

The proxy examines each item on the inspection workers. The check does not slow down the forwarding. The time of an item is:

- the end time of a span,
- the time of a metric data point,
- the time of a log record, or its observed time when the log record has no time.

The **offset** is the receive time minus the item time. Usually the offset is a small positive value: the time that the data needs to arrive. The proxy keeps one row for each signal and service, with the number of items and the smallest, average and largest offset.

| Status | Meaning |
|---|---|
| **ahead** | An item has a time later than the receive time plus `future_tolerance`. The clock of the service is ahead, or the clock of the proxy is behind. |
| **late** | An item has a time earlier than the receive time minus `max_delay`. The clock of the service is behind, or the data waited in a queue or a retry. |
| **ok** | No item is over a threshold. |

Each signal keeps a maximum of 500 rows. The proxy only counts the items of more services. Items without a time are counted, but not in a row.

## UI

Open **Insights** on a signal page and select the **Clock skew** lens. The table shows the most suspect services first. The newest, average and oldest offsets show "ahead" for a time in the future and "old" for a time in the past. Change the thresholds and click **Apply**. Click **Clear** to forget the rows. To keep the thresholds after a restart, save the config file in **Settings**.

## Configuration

```yaml
clock_skew:
  future_tolerance: 2s   # default 2s
  max_delay: 5m          # default 5m
```

## API

- `GET /api/v1/clockskew?signal=traces` gives the settings and the rows. Without `signal`, it gives the rows of all signals. The offsets are in milliseconds.
- `PUT /api/v1/clockskew/settings` sets `future_tolerance` and `max_delay`. A value that is not set gets the default. A negative value gives the error 400.
- `DELETE /api/v1/clockskew` forgets the rows. With `?signal=traces`, it forgets only the rows of that signal.

## MCP

The [MCP server](mcp.md) has the read tool `get_clock_skew`, and the write tools `set_clock_skew_settings` and `reset_clock_skew`.

## Metrics

`otel_swissknife_clock_skew_items_total{signal, kind}` counts the items that are `ahead` or `late`. **Clear** does not reset it. The **Clock skew** row of the [Grafana dashboard](dashboards.md) shows it.
