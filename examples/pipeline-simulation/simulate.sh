#!/bin/sh
# Runs the live tails through the live pipeline and a draft pipeline, and
# prints the counts of each stage and destination. Nothing is sent.
# See docs/pipeline-simulation.md.
#
#   sh examples/pipeline-simulation/simulate.sh [url]
set -eu
URL=${1:-http://127.0.0.1:8080}
DIR=$(dirname "$0")

python3 -c 'import json,sys; print(json.dumps({"capture": "", "draft": open(sys.argv[1]).read()}))' \
  "$DIR/draft.yaml" |
  curl -fsS -X POST -H 'Content-Type: application/json' "$URL/api/v1/pipeline/simulate" --data-binary @-
echo
