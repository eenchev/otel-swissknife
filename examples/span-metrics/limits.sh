#!/bin/sh
# Previews the spanmetrics connector on the traces live tail with a
# cardinality limit of 50 series, the scope dimensions of two scopes and
# the sampling.method dimension. Spans of new series after the limit go
# into the series otel.metric.overflow=true. See docs/span-metrics.md.
#
#   sh examples/span-metrics/limits.sh [url]
set -eu
URL=${1:-http://127.0.0.1:8080}

curl -fsS -X POST -H 'Content-Type: application/json' "$URL/api/v1/traces/spanmetrics" --data-binary @- <<JSON
{
  "capture": "tail-traces",
  "settings": {
    "dimensions": [{"name": "http.route"}],
    "include_instrumentation_scope": ["io.opentelemetry.http", "io.opentelemetry.jdbc"],
    "aggregation_cardinality_limit": 50,
    "enable_metrics_sampling_method": true
  },
  "limit": 20
}
JSON
echo
