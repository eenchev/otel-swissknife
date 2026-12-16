# Trace view and correlation

The trace view (`#/trace?id=<trace id>`) shows a trace's items from the live tails and every capture, all signals together:

- **Waterfall:** spans nested under their parents, with children ordered by start time and their durations. A span whose parent was not captured starts a new root. Error spans are red, and a tick marks each log record of the span. Click a span to see its kind, ids, status, attributes, resource and logs.
- **Logs of this trace:** every log record with this trace id. Click one to select its span.
- **Metric data points with exemplars in this trace:** data points whose exemplars carry this trace id, with links to the exemplar's span.

## Moving between signals

| From | To |
|---|---|
| a span or a log (item detail) | **Open trace view**, **Filter list by trace**, and **Logs of this trace** or **Spans of this trace**: the other signal's live tail filtered to the trace |
| the trace view | **spans in Traces** and **logs in Logs**, filtered the same way |
| a metric data point (item detail) | its **Exemplars** table: time, value, trace id (opens the trace view with the exemplar's span selected), span id and filtered attributes |

Correlation uses the hex trace id, in any case, and the span id. The Logs and Traces pages also take `?trace=<id>` in the URL to open their item list filtered to one trace.

## Exemplars

Exemplars on gauge, sum, histogram and exponential histogram data points are kept as received. They are shown with each captured data point and are counted in the trace they point to. The item list's trace filter also matches a data point through its exemplars.

API: `GET /api/v1/traces/{traceId}` returns the items, at most 1000, oldest first. Each item is returned once, even when several captures hold it.
