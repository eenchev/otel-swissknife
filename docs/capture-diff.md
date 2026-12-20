# Capture diff

This document tells how to compare two captures, or two time windows of captured items.

## Purpose

After a change to an SDK, a Collector or a transform, the data can change too. An attribute can go missing. A new attribute can add many series. The capture diff shows these changes.

Use it to compare:

- the data before a deploy and the data after the deploy (two time windows of one capture),
- the data of two services, two environments or two Collector versions (two captures).

## How it works

You select side **A** (the baseline) and side **B**. Each side is a capture or a live tail, with an optional time window. The proxy reads the items of each side and compares them. Both sides must have the same signal.

The diff shows three lists:

| List | Contents |
|---|---|
| Names | The span names, metric names, log severities or profile sample types that only one side has. For metrics, also the metrics with a different number of series. For a name that both sides have, the item attribute keys that only one side has. |
| Attributes | The attribute keys (resource, scope or item level) that only one side has, and the keys with a different number of distinct values. |
| Scopes | The instrumentation scopes (name and version) that only one side has. |

Each row has a change:

- **missing in B**: A has it, B does not have it.
- **new in B**: B has it, A does not have it.
- **changed**: both sides have it, with a different cardinality. The delta is B minus A.

A series is one set of resource and data point attributes of a metric. The diff counts a maximum of 10000 distinct values for each key and 10000 series for each metric. A count with `+` has more. Each list shows a maximum of 500 rows.

The diff uses the items in memory. It does not change the captures. A time window is in capture time (the time that the proxy received the item), not in the item timestamp.

Distinct values change with the number of items. A longer window usually has more distinct values. Compare windows of a similar length.

## UI

1. Open a signal page.
2. Open **Insights** and select the **Capture diff** lens.
3. For **A**, select a capture or the live tail. Optionally, set a time range with the time range button (see [UI and API](ui-and-api.md)).
4. For **B**, do the same.
5. Click **Compare**.

An empty time is no limit. To compare before and after a deploy, select the live tail for A and B. Set **To** of A and **From** of B to the time of the deploy.

## API

`POST /api/v1/captures/diff` compares two sides. Example body:

```json
{
  "signal": "metrics",
  "a": {"capture": "tail-metrics", "to": "2026-12-17T10:00:00Z"},
  "b": {"capture": "tail-metrics", "from": "2026-12-17T10:00:00Z"}
}
```

- `capture` is a capture ID or a live tail (`tail-traces`, `tail-metrics`, `tail-logs`, `tail-profiles`). It is necessary.
- `source` is `memory` (the default) or `store` (the [capture store](storage.md)).
- `from` and `to` are RFC 3339 times. A time that is not set is no limit. `from` must be before `to`.
- `signal` is optional. When you set it, both captures must have this signal.

An unknown capture gives the error 404. Two captures with different signals give the error 400.

The answer has `a` and `b` (the number of items, names, scopes and keys of each side), `name_kind`, and the lists `names`, `attributes` and `scopes`. `truncated` is true when a list has more than 500 rows.

## MCP

The [MCP server](mcp.md) has the read tool `diff_captures`. Its arguments are `a`, `b` and `signal`, as in the API body.

## Example

See [examples/capture-diff](../examples/capture-diff).
