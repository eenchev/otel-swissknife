#!/bin/sh
# Compares the live tail of a signal before and after a time, for example
# a deploy. See docs/capture-diff.md.
#
#   sh examples/capture-diff/diff.sh 2026-12-17T10:00:00Z [signal] [url]
set -eu
SPLIT=${1:?give the time of the change, for example 2026-12-17T10:00:00Z}
SIGNAL=${2:-metrics}
URL=${3:-http://127.0.0.1:8080}

curl -fsS -X POST -H 'Content-Type: application/json' "$URL/api/v1/captures/diff" --data-binary @- <<JSON
{
  "signal": "$SIGNAL",
  "a": {"capture": "tail-$SIGNAL", "to": "$SPLIT"},
  "b": {"capture": "tail-$SIGNAL", "from": "$SPLIT"}
}
JSON
echo
