# Capture: filters, sampling and retention

Part of the [OTEL swissknife design](DESIGN.md). Section numbers match the design index; **[guess]** marks assumptions still to confirm.

## 3. Filter model

A **capture** is a named session: filter + limits. Many can run at once. Filters are evaluated per item (span, data point, log record), with access to its resource and scope.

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

- Common: `resource.<key>`, `scope.name`, `scope.version`, `attributes.<key>`.
- Traces: `name`, `kind`, `status.code`, `trace_id`, `span_id`, `parent_span_id`, `duration`, `event.name`.
- Metrics: `metric.name`, `metric.type` (gauge, sum, histogram, exp_histogram, summary), `metric.unit`, `value` (gauge/sum only).
- Logs: `severity_number`, `severity_text`, `body` (string form), `trace_id`, `event_name`.

Operators: `eq`, `neq`, `in`, `regex`, `prefix`, `contains`, `exists`, `not_exists`, `gt`, `gte`, `lt`, `lte`.

Rules are compiled once (regex precompiled, field accessors resolved) so matching is a cheap function call. UI offers a form builder plus a text form; text grammar is a small expression language, e.g. `resource.service.name == "checkout" && status.code == ERROR` **[guess: v1 can ship with only the structured form; OTTL was considered but pulls in large contrib dependencies]**.

Trace convenience: "keep whole trace" option. When any span of a trace matches, keep the other spans of that trace that arrive within a window (default 30 s) **[guess, v2 candidate]**.

Besides named captures, two built-ins always run **[guess]**:
- a **live tail** per signal: the last N items (default 1000) with no filter, so the debug screens show something immediately;
- a **schema view**: every distinct metric name (with type/unit), span name, log severity and attribute key seen, with counts. It feeds autocomplete in the rule editor and answers "is this attribute even arriving?".

I chose this small rule language over OTTL because it maps cleanly to a UI form and is fast to evaluate; OTTL conditions could be an advanced mode later.

## 3a. Capture sampling (decided)

A filter can still match far too much (e.g. every span of a busy service). Each capture therefore has an optional `sampling` block, applied after the filter matches. It only affects what is **captured**; forwarding and stats always see 100%.

| Mode | Config | Behaviour |
|---|---|---|
| `percent` | `percent: 5` | keep each matching item with 5% probability |
| `trace` | `percent: 10` | keep 10% of **traces**, decided by a hash of `trace_id`, so a kept trace keeps all its matching spans (and logs carrying that trace id), across requests and services |
| `rate` | `per_second: 50`, `burst: 200` | token bucket: at most N items/s into this capture |
| `per_key` | `key: metric.name`, `max_per_key: 20`, `window: 1m` | keep at most N items per distinct value of a field (metric name, series attributes, `resource.service.name`, span name…) per window, so one noisy key cannot crowd out the rest |
| `first` | `max_items_per_request: 100` | cap how many matching items one (bulk) request may contribute |

- Modes combine: `trace` + `rate` = 10% of traces but never more than 50 spans/s. Order: per-request cap → percent/trace → per_key → rate.
- Every capture shows matched vs kept counts and the effective sample ratio, so you know what was thrown away; kept items carry the ratio that applied (useful for estimating real counts).
- Sampling can be changed on a running capture from the UI (slider for percent, fields for the rest).
- Live tail also gets a global percent/rate setting for very busy proxies **[guess]**.

## 4. Buffering and retention

- In memory by default (decided). Each capture owns a ring buffer bounded by item count and bytes; oldest evicted first, or capture stops when full if `stop_when_full`.
- Optional on-disk persistence (decided), per capture (`persist: true`) or globally (`storage.dir`):
  - Append-only segment files per capture (`<dir>/<capture>/<seq>.seg`), each record length-prefixed protobuf: the matched items with their resource/scope, plus request records. Segments roll at 64 MiB; retention by total bytes and age deletes whole old segments.
  - A small index file per segment (time range, trace ids, services) is rebuilt on start by scanning if missing.
  - On restart, persisted captures and their filters come back; the in-memory ring is refilled from the newest segments.
  - In Kubernetes this maps to an `emptyDir` (survives container restarts) or a PVC; in Docker to a volume.
  - **[guess]** Custom segment files rather than SQLite/bbolt: no CGO, cheap appends, trivially exportable. Revisit if the browser needs richer queries over disk data.
- Global memory cap across all captures (default 512 MiB) **[guess]**; new captures are refused above it.
- A stored item is one span, data point or log record re-wrapped with its resource and scope as a tiny single-item OTLP proto message, plus request id and received time. Resources and scopes are de-duplicated by hash, so thousands of spans from one service share one copy. This keeps original fidelity for export and makes disk segments plain OTLP.
- Light indexes per capture for the browser: by trace id, service name, span/metric name, severity; plus time ordering.
- Export a capture as OTLP JSON (download); import an OTLP JSON file as a capture, to edit and resend (3b).
