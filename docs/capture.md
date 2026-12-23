# Capture: filters, sampling and buffers

A **capture** is a session with a name, a filter and limits. Many captures can run at the same time. The proxy applies the filter of each capture to each item (span, data point or log record). The filter can use the resource and the scope of the item. Captures do not change the forwarded data.

## Filter

```yaml
captures:
  - name: checkout-errors
    signal: traces
    match:                       # all conditions must be true
      - { field: resource.service.name, op: eq, value: checkout }
      - { field: status.code, op: eq, value: ERROR }
      - { field: attributes.http.route, op: regex, value: "^/api/pay" }
    any:                         # optional: at least one condition must be true
      - { field: duration, op: gt, value: 2s }
    limits: { max_items: 10000, stop_when_full: false }
    sampling: { mode: trace, percent: 10 }
    persist: false               # true: keep the capture in the capture store (file, SQLite or S3) after a restart
```

Fields:

- All signals: `service`, `type`, `error`, `resource.<key>`, `scope.name`, `scope.version`, `scope.attributes.<key>`, `attributes.<key>`.
- Traces: `name`, `kind`, `status.code`, `status.message`, `trace_id`, `span_id`, `parent_span_id`, `duration`, `event.name`.
- Metrics: `metric.name`, `metric.type` (gauge, sum, histogram, exp_histogram, summary), `metric.unit`, `metric.temporality`, `value` (only gauge and sum).
- Logs: `severity`, `severity_number`, `severity_text`, `body` (as a string), `event_name`, `trace_id`, `span_id`.

Operators (the UI form shows the text in the second column):

| Operator | UI text | Matches when |
|---|---|---|
| `eq` | is | a value is equal to the value (the default) |
| `neq` | is not | no value is equal to the value |
| `in` | is one of | a value is in the list (`values`, or `value` with commas) |
| `regex` | matches regex | a value matches the regular expression |
| `not_regex` | does not match regex | no value matches the regular expression. A missing field also matches |
| `prefix` | starts with | a value starts with the value |
| `contains` | contains | a value contains the value |
| `exists` | exists | the field has a value |
| `not_exists` | does not exist | the field has no value |
| `gt`, `gte`, `lt`, `lte` | greater than, at least, less than, at most | a number (or a duration such as `250ms`) compares |
| `json` | is JSON | a JSON object or array |

The operator `json` has no value. It matches a JSON object or array: text such as `{"msg":"ok"}`, or a map or list value. Use it for example on `body` of logs.

The proxy compiles the rules one time, before the matching starts. Thus a match is a fast function call. The UI has a form for the rules. The form gets the field names from `GET /api/v1/meta/{signal}` and the attribute keys and values that the proxy saw from `GET /api/v1/stats/{signal}/attributes`.

The rules are a small language, not OTTL, because a UI form can show them and the proxy can apply them fast. To change or remove forwarded data with OTTL, use [transforms and filters](transforms-and-filters.md).

## Live tail

On a signal page, the **capture picker** on top of the item list shows the live tail and each capture with its kept items, for example `Live tail · 1,000/1,000 kept`. Select a capture to see its rules and its items. On the live tail, click **+ New capture filter** to add one. On a capture filter, click **Edit filter**. The other actions are in the **⋯** menu. Span metrics, Flame graph, Replay, Compose and Pipeline simulation use the same picker.

A **live tail** for each signal always runs, in addition to the named captures. It keeps the newest items (`buffers.tail_items`, default 1000) with no filter. Thus the signal pages show data immediately. The live tail drops the oldest items first. To keep data for a longer time, make a capture. The ids `tail-traces`, `tail-metrics`, `tail-logs` and `tail-profiles` are for the live tails only. A capture cannot use them. On Main, the live tail is a [sample from all analyzers](cluster.md#live-tails-on-main).

## Sampling

A filter can match too much data, for example all spans of a busy service. Thus each capture has an optional `sampling` block. The proxy applies it after the filter matches. Sampling changes only the **captured** data. Forwarding and stats always see 100% of the data. In the capture form, the sampling fields are below the conditions, in **Sampling (optional)**. Click it to show them.

| Mode | Configuration | Behavior |
|---|---|---|
| `percent` | `mode: percent`, `percent: 5` | Keeps each matching item with a probability of 5%. |
| `trace` | `mode: trace`, `percent: 10` | Keeps 10% of the **traces**. A hash of `trace_id` selects them. Thus a kept trace keeps all its matching spans, and the logs with that trace ID, across requests and services. |
| rate | `per_second: 50`, `burst: 200` | Token bucket: a maximum of 50 items per second goes into this capture. |
| per key | `key: metric.name`, `max_per_key: 20`, `window: 1m` | Keeps a maximum of 20 items for each different value of a field in each window. Thus one key with much data cannot hide the other keys. |
| per request | `max_items_per_request: 100` | Keeps a maximum of 100 matching items from one (bulk) request. |

- You can use the settings together. For example, `trace` and `per_second` keep 10% of the traces, but never more than 50 spans per second. The proxy applies them in this sequence: per request, percent or trace, per key, rate.
- Each capture shows the matched count and the kept count. Each kept item has its `sample_ratio`. Use it to calculate the real counts.
- You can change the sampling of a running capture in the UI.

## Buffers

- The proxy keeps the captured items in memory. Each capture has a ring buffer with a maximum item count (`limits.max_items`, default 1000, at most 1000000). When the buffer is full, the proxy removes the oldest items. When `stop_when_full` is true, the capture stops and keeps the first items. In a distributed setup, the maximum is for the capture on Main, not for each analyzer ([limit of a capture](cluster.md#limit-of-a-capture)).
- A captured item is one span, data point or log record, with its resource, its scope and a link to its request record. Thus the item shows what each destination answered.
- A capture with `persist: true` stays after a restart. See [capture storage](storage.md) and [retention](retention.md). In the form, the switch **keep in the capture store after a restart** is disabled when no store is set. `GET /api/v1/meta/{signal}` then answers `persist: false`.
- The item list of logs has a **Trace** column. In the log detail, the `trace_id` and `span_id` fields are links to the trace view.
- **Columns…** shows a switch for each column of the item list. The browser keeps the choice for each signal.
- **Export JSONL** downloads the items of a capture as JSON lines (`GET /api/v1/captures/{id}/export`).
- **Export bundle** downloads one file with the items, the filter and stats, with sensitive values masked. **Import bundle** shows the items of such a file again. See [Capture bundles](bundles.md).
- To send captured items again, use **Edit & resend** or [replay](replay.md). See [edit, resend and compose](resend-and-composer.md).

## Definitions and sessions

The code keeps two parts of a capture apart:

- The **definition** tells what to capture: the ID, the name, the signal, the filter rules, the sampling, the limits, the `paused` state and the `persist` policy. It has a `version` that increases by one at each change. A definition has no items and no counters. Thus you can save it, send it to a different proxy and run it there. The configuration file, the API, MCP and the bundles use this format.
- The **session** runs one definition in one proxy. It keeps the ring buffer, the captured items, the matched, stored and skipped counters, the sampling state and the times. A session belongs to one proxy only.

```mermaid
flowchart LR
  C["Config, API, MCP, bundle"] -->|create, update, delete| K["Catalog<br/>definitions + version"]
  K -->|run a copy| S1["Session<br/>ring, counters, sampler"]
  P["Pipeline"] -->|"Offer (Sink)"| M["Manager"]
  M --> S1
  M --> T["Live tails<br/>one session per signal"]
  M -->|"persist: true"| R["persister<br/>retention caps"]
  R --> D[("storage.Store<br/>file, SQLite, S3")]
```

- The `Manager` keeps the definitions in a `Catalog` and runs each definition in its own session. It also keeps the live tails. The live tails are sessions only: each proxy has its own, and Main fills its live tails from the ones of the analyzers.
- When you change a definition and the signal stays the same, the session keeps its items and counters. A smaller `max_items` keeps the newest items. A different signal starts a new, empty session.
- **Pause** and **Resume** change the definition.
- Two managers can run the same definition. Each manager has its own buffers, counters and item sequence numbers. They share no data.
- The pipeline sees only the `Sink` interface (`Offer`). `Offer` does no disk or network operations and takes no lock of the manager.
- The `persister` saves the sessions with `persist: true` to the store. It reads only the definition, the counters and the items of each session. The stored format did not change.
- See [distributed capture: design note](distributed-capture.md) for the next steps.
