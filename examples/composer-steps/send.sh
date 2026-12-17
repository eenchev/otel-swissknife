#!/bin/sh
# Sends the Composer trace template to one destination through custom
# steps: a filter and a transform for this send only. The live steps do
# not change. See docs/resend-and-composer.md.
#
#   sh examples/composer-steps/send.sh [url] [destination]
#
# With examples/blackhole/config.yaml, the destination is "drain".
set -eu
URL=${1:-http://127.0.0.1:8080}
DEST=${2:-drain}
otlp=$(curl -fsS "$URL/api/v1/compose/template?signal=traces&kind=trace" | sed -E 's/.*"otlp":("([^"\\]|\\.)*").*/\1/')

curl -fsS -X POST -H 'Content-Type: application/json' "$URL/api/v1/compose/send" --data-binary @- <<JSON
{
  "signal": "traces", "otlp": $otlp,
  "route": "direct", "target": {"destination": "$DEST"},
  "edits": {"new_ids": true, "shift_to_now": true},
  "processors": [
    {"name": "drop-client-spans", "type": "filter", "signal": "traces",
     "conditions": ["kind == SPAN_KIND_CLIENT"]},
    {"name": "tag", "type": "transform", "signal": "traces",
     "statements": ["set(span.attributes[\"test.run\"], \"composer\")"]}
  ]
}
JSON
echo
