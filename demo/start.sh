#!/usr/bin/env bash
# Starts the proxy of one demo (docs/demo.md) and waits until it is ready.
# Start the demo feed (cmd/demofeed) first. The processes run until you
# stop them; their logs and data are in OSK_DEMO_DIR.
#
#   demo/start.sh standalone|distributed [path of the otel-swissknife binary]
set -euo pipefail
cd "$(dirname "$0")/.."

demo=${1:-standalone}
bin=${2:-otel-swissknife}
export OSK_DEMO_DIR=${OSK_DEMO_DIR:-$(mktemp -d)}

ready() { # url name
  for _ in $(seq 60); do
    curl -fsS "$1/readyz" > /dev/null 2>&1 && return 0
    sleep 0.5
  done
  echo "$2 is not ready:" >&2
  tail -n 20 "$OSK_DEMO_DIR/$2.log" >&2
  return 1
}

start() { # name config
  "$bin" --config="$2" > "$OSK_DEMO_DIR/$1.log" 2>&1 &
}

publish() { # url body
  curl -fsS --retry 5 --retry-all-errors -X PUT -H 'Content-Type: application/json' -d "$2" "$1" > /dev/null
}

case "$demo" in
  standalone)
    start standalone demo/config.yaml
    ;;
  distributed)
    # Main makes the shared storage and the capture catalog.
    start main demo/distributed/main.yaml
    ready http://127.0.0.1:8080 main
    for n in 1 2; do
      OSK_ID=ingestor-$n OSK_GRPC_PORT=1431$n OSK_HTTP_PORT=1432$n OSK_METRICS_PORT=1946$n \
        start "ingestor-$n" demo/distributed/ingestor.yaml
      OSK_ID=analyzer-$n OSK_METRICS_PORT=1947$n start "analyzer-$n" demo/distributed/analyzer.yaml
    done
    for n in 1 2; do
      ready "http://127.0.0.1:1946$n" "ingestor-$n"
      ready "http://127.0.0.1:1947$n" "analyzer-$n"
    done
    # Settings from Main, so that the Cluster page shows their revisions:
    # for all ingestors, and an override that gives ingestor-2 its own one.
    settings=http://127.0.0.1:8080/api/v1/cluster/settings
    publish "$settings" '{"version": 0, "settings": {"telemetry": {"log_level": "info"}}}'
    publish "$settings/ingestor-2" '{"version": 0, "settings": {"telemetry": {"log_level": "debug"}}}'
    ;;
  *)
    echo "usage: demo/start.sh standalone|distributed [binary]" >&2
    exit 2
    ;;
esac
ready http://127.0.0.1:8080 "$([ "$demo" = distributed ] && echo main || echo standalone)"
echo "the $demo demo runs; logs in $OSK_DEMO_DIR"
