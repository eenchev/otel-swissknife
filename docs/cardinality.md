# Cardinality explorer

The **Cardinality** tab on the Metrics page shows which metric attributes make the number of series explode, and the most frequent values of each.

- **Series per metric:** every metric seen, with its type, the number of distinct series (resource attributes plus data point attributes), the number of attribute keys, and its data points. The metric with the most series comes first, and you can filter by name.
- **Attributes of one metric:** click a metric to see each attribute key, data point and resource keys alike, with its number of distinct values and its top 10 values by data points. A key with 100 or more values is tagged **high**; it is usually an id, a URL or a timestamp that belongs in a span or log, not a metric.

Counting runs on the inspection workers, off the forwarding path, from start-up or the last **Reset**. To keep memory bounded there are caps: 2,000 metrics, 10,000 series per metric, 100 keys per metric and 1,000 values per key. A count that reached its cap shows as `10.0k+`.

API: `GET /api/v1/cardinality` (the metrics), `GET /api/v1/cardinality/metric?name=<metric>` (its attributes), `DELETE /api/v1/cardinality` (reset).
