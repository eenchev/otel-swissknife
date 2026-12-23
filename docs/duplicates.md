# Duplicate detector

This document tells how the proxy finds items that it receives more than one time.

## Purpose

Duplicate data costs money in the backend, and it makes counts and rates incorrect. Usual causes are:

- two exporters or two pipelines that send the same data,
- retries after a timeout, when the first request arrived,
- a loop in a fan-out, or an SDK that exports a batch two times.

The detector shows which services send duplicates, and how many.

## How it works

The proxy examines each item on the inspection workers. The check does not slow down the forwarding. The detector makes a 64-bit hash (xxHash) of each item:

| Signal | The hash contains |
|---|---|
| Traces | The trace ID and the span ID. The detector ignores spans without a span ID. |
| Logs | The resource and the full log record. |
| Metrics | The resource, the metric name and the full data point. |

For logs and metrics, the hash is made from the values, not from the bytes of the sender. Thus the detector also finds the duplicate when two senders write the fields or the attributes in a different order, or when one sends JSON and the other protobuf. The order of the keys in a map value also has no meaning. The order in a list value, and of the buckets of a histogram, has a meaning: another order is another item.

The detector remembers the hashes for `window`. An item with a hash that is in memory is a **duplicate**. The detector keeps the first time of a hash: a duplicate does not make the time longer.

The detector remembers a maximum of `max_items` hashes. When the memory is full, it forgets the oldest hashes before their window ends, also in one large request. The lens then shows the number of hashes that it forgot early. Each hash uses approximately 60 bytes, so 200000 hashes use approximately 12 MiB.

In a distributed setup, the analyzers exchange the hashes, thus the detector also finds the copies that go to different analyzers ([duplicate window](analyzer.md#duplicate-window)). Each analyzer keeps a maximum of `max_items` hashes of its own items and of `max_items` hashes of the others.

The proxy keeps one row for each signal and service, with the number of items and duplicates. **Same request** counts the duplicates that were in the same request as the first item: this usually is an SDK or batch problem. Duplicates in a later request usually come from retries or from two exporters. Each signal keeps a maximum of 500 rows.

A metric that has the same value at the same time from the same resource is a duplicate. Different resources (for example two pods) are not duplicates.

## UI

Open **Insights** on a signal page and select the **Duplicates** lens. The table shows the services with the most duplicates first, with the ratio of duplicates to items and an example name. Change the window and the maximum of items, and click **Apply**. Click **Clear** to forget the hashes and the rows. To keep the settings after a restart, save the config file in **Settings**.

## Configuration

```yaml
duplicates:
  window: 1m          # default 1m
  max_items: 200000   # default 200000
```

## API

- `GET /api/v1/duplicates?signal=traces` gives the settings, the rows, the number of hashes in memory (`remembered`) and the number of hashes forgotten early (`forgotten`). Without `signal`, it gives the rows of all signals.
- `PUT /api/v1/duplicates/settings` sets `window` and `max_items`. A value that is not set gets the default. A negative value gives the error 400.
- `DELETE /api/v1/duplicates` forgets the hashes and the rows. With `?signal=traces`, it forgets only the rows of that signal.

## MCP

The [MCP server](mcp.md) has the read tool `get_duplicates`, and the write tools `set_duplicate_settings` and `reset_duplicates`.

## Metrics

`otel_swissknife_duplicate_items_total{signal}` counts the duplicates. **Clear** does not reset it. The **Duplicates** row of the [Grafana dashboard](dashboards.md) shows it, and the ratio of duplicates to received items.
