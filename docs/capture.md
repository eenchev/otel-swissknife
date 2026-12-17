# Capture: filters, sampling and retention

This document is part of the [OTEL swissknife design](DESIGN.md). The section numbers agree with the design index. The mark **[guess]** shows an assumption that is not yet confirmed.

## 3. Filter model

A **capture** is a session with a name, a filter and limits. Many captures can run at the same time. The proxy applies a filter to each item (span, data point or log record). The filter can use the resource and the scope of the item.

```yaml
captures:
  - name: checkout-errors
    signal: traces
    match:                       # all conditions ANDed
      - { field: resource.service.name, op: eq, value: checkout }
      - { field: status.code, op: eq, value: ERROR }
      - { field: attributes.http.route, op: regex, value: "^/api/pay" }
    any:                         # optional OR-group
      - { field: duration, op: gt, value: 2s }
    limits: { max_items: 10000, max_bytes: 50MiB, ttl: 1h, stop_when_full: false }
    sampling: { mode: trace, percent: 10 }   # see 3a
```

Fields:

- All signals: `resource.<key>`, `scope.name`, `scope.version`, `attributes.<key>`.
- Traces: `name`, `kind`, `status.code`, `trace_id`, `span_id`, `parent_span_id`, `duration`, `event.name`.
- Metrics: `metric.name`, `metric.type` (gauge, sum, histogram, exp_histogram, summary), `metric.unit`, `value` (only gauge and sum).
- Logs: `severity_number`, `severity_text`, `body` (as a string), `trace_id`, `event_name`.

Operators: `eq`, `neq`, `in`, `regex`, `prefix`, `contains`, `exists`, `not_exists`, `gt`, `gte`, `lt`, `lte`.

The proxy compiles rules one time. It compiles the regular expressions and finds the field accessors before the matching starts. Thus a match is a fast function call. The UI has a form editor and a text form. The text form uses a small expression language, for example `resource.service.name == "checkout" && status.code == ERROR` **[guess: v1 can have only the form; OTTL needs large contrib dependencies]**.

Option for traces: "keep whole trace". When one span of a trace matches, the proxy also keeps the other spans of that trace that arrive in a time window (default 30 s) **[guess, possible for v2]**.

Two built-in captures always run, in addition to the named captures **[guess]**:
- A **live tail** for each signal: the last N items (default 1000), with no filter. Thus the debug screens show data immediately.
- A **schema view**: all different metric names (with type and unit), span names, log severities and attribute keys that the proxy sees, with counts. The rule editor uses it for autocomplete. It also tells you if an attribute arrives at all.

This small rule language is used, not OTTL, because it is easy to show as a UI form and fast to apply. OTTL conditions can be an advanced mode in a later version.

## 3a. Capture sampling (decided)

A filter can match too much data, for example all spans of a busy service. Thus each capture has an optional `sampling` block. The proxy applies it after the filter matches. Sampling changes only the **captured** data. Forwarding and stats always see 100% of the data. In the capture form, the sampling fields are below the conditions, in **Sampling (optional)**. Click it to show them.

| Mode | Configuration | Behavior |
|---|---|---|
| `percent` | `percent: 5` | Keeps each matching item with a probability of 5%. |
| `trace` | `percent: 10` | Keeps 10% of the **traces**. A hash of `trace_id` selects them. Thus a kept trace keeps all its matching spans, and the logs with that trace ID, across requests and services. |
| `rate` | `per_second: 50`, `burst: 200` | Token bucket: a maximum of N items per second goes into this capture. |
| `per_key` | `key: metric.name`, `max_per_key: 20`, `window: 1m` | Keeps a maximum of N items for each different value of a field in each time window. The field can be a metric name, series attributes, `resource.service.name` or a span name. Thus one key with much data cannot hide the other keys. |
| `first` | `max_items_per_request: 100` | Sets the maximum number of matching items from one (bulk) request. |

- You can use modes together. For example, `trace` and `rate` keep 10% of traces, but never more than 50 spans per second. The proxy applies them in this sequence: per-request limit, percent or trace, per_key, rate.
- Each capture shows the matched count, the kept count and the real sample ratio. Thus you know how much data the proxy did not keep. Each kept item contains its sample ratio. Use it to calculate the real counts.
- You can change the sampling of a running capture in the UI. There is a slider for the percentage and fields for the other settings.
- The live tail also has a global percent or rate setting for very busy proxies **[guess]**.

## 4. Buffers and retention

- By default, the proxy keeps captured data in memory (decided). Each capture has a ring buffer with a limit for the item count and the bytes. When the buffer is full, the proxy removes the oldest items. If `stop_when_full` is set, the capture stops.
- Optional persistence on disk (decided), for each capture (`persist: true`) or for all captures (`storage.dir`):
  - Each capture has segment files that the proxy only appends to (`<dir>/<capture>/<seq>.seg`). Each record is protobuf with a length prefix. A record contains the matched items with their resource and scope, or a request record. A new segment starts at 64 MiB. Retention by total bytes and by age deletes full old segments.
  - Each segment has a small index file (time range, trace IDs, services). If the index file is missing, the proxy reads the segment at start and makes the index again.
  - After a restart, the saved captures and their filters come back. The proxy fills the memory ring from the newest segments.
  - In Kubernetes, use an `emptyDir` (it stays after a container restart) or a PVC. In Docker, use a volume.
  - **[guess]** The proxy uses its own segment files, not SQLite or bbolt. They need no CGO, appends are fast, and export is easy. Examine this decision again if the browser needs more complex queries on disk data.
- A global memory limit applies to all captures (default 512 MiB) **[guess]**. Above this limit, the proxy refuses new captures.
- A stored item is one span, data point or log record. The proxy puts it with its resource and scope into a small OTLP proto message with one item. It also keeps the request ID and the time of receipt. The proxy de-duplicates resources and scopes by hash. Thus thousands of spans from one service share one copy. The export keeps the original data, and the disk segments are plain OTLP.
- Each capture has small indexes for the browser: by trace ID, service name, span or metric name and severity. Items are also in time sequence.
- You can export a capture as OTLP JSON (download). You can import an OTLP JSON file as a capture, to edit and resend it (3b).
