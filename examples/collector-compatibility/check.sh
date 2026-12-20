#!/bin/sh
# Lists the Collector releases in the catalog, then checks collector.yaml
# for one of them (default: the newest). Needs a running proxy (UI on
# 127.0.0.1:8080), curl and jq.
set -eu
here=$(dirname "$0")
api=${OSK_API:-http://127.0.0.1:8080/api/v1}
dist=${1:-otelcol}
targets=$(curl -fsS "$api/lint/collector/targets")
echo "$targets" | jq -r '.distributions[] | "\(.name): \(.versions | join(" "))"'
version=${2:-$(echo "$targets" | jq -r --arg d "$dist" '.distributions[] | select(.name == $d) | .versions[0]')}
jq -n --rawfile config "$here/collector.yaml" --arg d "$dist" --arg v "$version" \
  '{config: $config, target: {distribution: $d, version: $v}}' |
  curl -fsS -H 'Content-Type: application/json' --data-binary @- "$api/lint/collector" |
  jq -r '.diagnostics[] | "\(.severity) line \(.line): \(.message)"'
