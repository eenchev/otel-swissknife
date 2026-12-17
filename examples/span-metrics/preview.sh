#!/bin/sh
# Previews the metrics of the Collector spanmetrics connector on the traces
# live tail, with http.route as an extra dimension. See docs/span-metrics.md.
#
#   sh examples/span-metrics/preview.sh [url]
set -eu
URL=${1:-http://127.0.0.1:8080}

curl -fsS -X POST -H 'Content-Type: application/json' "$URL/api/v1/traces/spanmetrics" --data-binary @- <<JSON
{
  "capture": "tail-traces",
  "settings": {
    "dimensions": [{"name": "http.route", "default": "none"}],
    "histogram": {"unit": "ms"}
  },
  "limit": 20
}
JSON
echo
