#!/bin/sh
# Checks the telemetry of a test run against a contract. See
# docs/contracts.md.
#
#   sh examples/contracts/ci.sh <test command ...>
#
# The test command must send OTLP to localhost:4317 or localhost:4318,
# for example with OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318.
set -eu
DIR=$(dirname "$0")
CONTRACT=${CONTRACT:-$DIR/checkout.yaml}
SIGNAL=${SIGNAL:-traces}

# 1. Start the proxy. The blackhole destination accepts all data.
otel-swissknife --forward blackhole &
PROXY=$!
trap 'kill $PROXY' EXIT
until curl -fsS http://127.0.0.1:8080/readyz >/dev/null 2>&1; do sleep 0.2; done

# 2. Run the tests, which send their telemetry to the proxy.
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318 "$@"

# 3. Check the live tail. The exit code is 1 when the contract fails.
otel-swissknife contract check -contract "$CONTRACT" \
  -proxy http://127.0.0.1:8080 -capture "tail-$SIGNAL" -format junit > contract-results.xml
