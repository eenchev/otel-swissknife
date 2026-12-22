## app

### New

- The checks find high cardinality. Set `limits.max_metric_series` and
  `limits.max_attribute_values` in the config, in the UI or with the API and
  MCP. A finding names the metric and the attribute that causes the series
  ([docs/limits.md](docs/limits.md#cardinality-limits)).
- The opt-in self-metrics group `cardinality` has
  `otel_swissknife_cardinality_over_limit` for alerts, with its own dashboard
  row and an example alert
  ([examples/limits/alerts.yaml](examples/limits/alerts.yaml)).
