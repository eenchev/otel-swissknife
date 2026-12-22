# Cardinality explorer

The **Breakdown** view of the Metrics page has the cardinality explorer. It shows the metric attributes that cause too many series. It also shows the most frequent values of each attribute.

- **Series for each metric:** The explorer shows each metric with its type, the number of different series (resource attributes and data point attributes), the number of attribute keys and the number of data points. The metric with the most series is first. You can filter by name.
- **Attributes of one metric:** Click a metric. The explorer shows each attribute key, data point keys and resource keys. For each key, it shows the number of different values and the top 10 values by data points. A key with 100 or more values has the tag **high**. If [`limits.max_attribute_values`](limits.md#cardinality-limits) is set, the tag shows on the keys over this limit. Usually such a key is an ID, a URL or a timestamp. This type of value must be in a span or a log, not in a metric.

To find high cardinality automatically, set the [cardinality limits](limits.md#cardinality-limits). Then the **Checks** lens shows each metric with too many series and the attribute that causes them, and a self-metric can start an alert.

The inspection workers do the counts, not the forwarding path. The counts start at start-up or at the last **Reset**. Limits keep the memory use small: 2,000 metrics, 10,000 series for each metric, 100 keys for each metric and 1,000 values for each key. When a count is at its limit, it shows as `10.0k+`.

API: `GET /api/v1/cardinality` (the metrics), `GET /api/v1/cardinality/metric?name=<metric>` (the attributes of one metric), `DELETE /api/v1/cardinality` (reset).
