# Trace view and correlation

The trace view (`#/trace?id=<trace id>`) shows the items of a trace from the live tails and from all captures. It shows all signals together:

- **Waterfall:** Spans show below their parents. Children are in the sequence of their start time, with their durations. When the parent of a span was not captured, the span starts a new root. Error spans are red. A tick shows each log record of the span. Click a span to see its kind, IDs, status, attributes, resource and logs.
- **Service map:** A box for each service of the trace, and an arrow where a span of one service has a parent span in a different service. A box shows the number of spans and errors of the service. An arrow shows the number of calls and their mean duration. Services with errors are red. The map shows only the spans of this trace, not the spans of other traces.
- **Logs of this trace:** All log records with this trace ID. Click a log record to select its span.
- **Metric data points with exemplars in this trace:** Data points that have exemplars with this trace ID. Each has a link to the span of the exemplar.

The page reads the trace again every 5 seconds. It keeps the items that it found before, thus the trace stays on the page when the live tail drops its items. To keep all of a trace for a long time, make a capture filter on its `trace_id`.

The item detail shows the most important fields first: the name, the kind, the status and the duration. An error status is red, with its message. Counters that are 0, such as `dropped_attributes_count`, are not shown.

## Trace in the item detail

The item detail of an item with a trace has four views: **Fields**, **JSON**, **Trace** and **Logs**. The **Trace** and **Logs** tabs show the number of captured spans and logs of the trace, for example **Trace (3)** and **Logs (2)**. Thus you can see before a click if the items are captured. The **Trace** view (or the **Trace view** button) shows the waterfall of the trace in the panel, without a new page. The span of the item is selected, with its fields below the waterfall. Click a span to see its fields. Use **Waterfall** and **Service map** to change between the waterfall and the service map of the trace. When you select a different item in the list, the panel stays in the trace view. Push **Escape** to go back to the fields. **Full trace page** opens the trace view page, with its logs and metric data points.

The **Logs** view shows the log records of the trace. Click a log record to see its span in the **Trace** view. **Open in Logs** opens the live tail of the logs, filtered to the trace.

## Move between signals

| From | To |
|---|---|
| A span or a log (item detail) | The **Trace** and **Logs** tabs, and **Filter list by trace** in the **⋯** menu. On a log, **Spans of this trace** in the **⋯** menu opens the live tail of the spans, filtered to the trace. It shows the number of captured spans, for example **Spans of this trace (2)**. |
| The trace view | **spans in Traces** and **logs in Logs**, with the same filter. |
| A metric data point (item detail) | Its **Exemplars** table: time, value, trace ID (opens the trace view with the span of the exemplar selected), span ID and filtered attributes. |

Correlation uses the hex trace ID (upper case or lower case) and the span ID. The Logs and Traces pages also accept `?trace=<id>` in the URL. This opens their item list with a filter for one trace.

## Exemplars

The proxy keeps exemplars on gauge, sum, histogram and exponential histogram data points as it received them. The UI shows them with each captured data point. The proxy counts them in the trace that they refer to. The trace filter of the item list also finds a data point through its exemplars.

API: `GET /api/v1/traces/{traceId}` gives the items, a maximum of 1000, oldest first. The API gives each item one time, also when many captures contain it.
