#!/bin/sh
# Starts a 2-minute load of 200 trace requests per second to the collector
# destination, with new trace and span ids in each request.
set -eu
UI=${UI:-http://127.0.0.1:8080}
otlp=$(curl -fsS "$UI/api/v1/compose/template?signal=traces" | sed -E 's/.*"otlp":("([^"\\]|\\.)*").*/\1/')
curl -fsS -X POST "$UI/api/v1/loads" -H 'Content-Type: application/json' -d "{
  \"signal\": \"traces\", \"otlp\": $otlp,
  \"route\": \"direct\", \"target\": {\"destination\": \"collector\"},
  \"rate\": 200, \"duration_s\": 120, \"workers\": 8,
  \"edits\": {\"new_ids\": true, \"shift_to_now\": true}
}"
echo
echo "Follow the run: curl $UI/api/v1/loads"
