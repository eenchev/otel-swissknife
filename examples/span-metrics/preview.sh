#!/bin/sh
# Previews the metrics of the Collector spanmetrics connector on the traces
# live tail, with http.route as an extra dimension, the k8s names as a glob,
# the self time, the events by exception type and exemplars. See
# docs/span-metrics.md.
#
#   sh examples/span-metrics/preview.sh [url]
set -eu
URL=${1:-http://127.0.0.1:8080}

curl -fsS -X POST -H 'Content-Type: application/json' "$URL/api/v1/traces/spanmetrics" --data-binary @- <<JSON
{
  "capture": "tail-traces",
  "settings": {
    "dimensions": [{"name": "http.route", "default": "none"}, {"glob": "k8s.*.name"}],
    "histogram": {"unit": "ms", "self_time": true},
    "events": {"enabled": true, "dimensions": [{"name": "exception.type"}]},
    "exemplars": {"enabled": true}
  },
  "limit": 20
}
JSON
echo
