#!/bin/sh
# Runs a test command and checks the telemetry that it sends against a
# contract. No proxy is necessary. See docs/contracts-ci.md.
#
#   sh examples/contracts/run.sh <test command ...>
#
# The test command gets OTEL_EXPORTER_OTLP_ENDPOINT and
# OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf. The exit code is 1 when the
# contract or the test command fails.
set -eu
DIR=$(dirname "$0")
CONTRACT=${CONTRACT:-$DIR/checkout.yaml}

# The Markdown result is for a pull request comment or the job summary.
otel-swissknife contract run -contract "$CONTRACT" \
  -report markdown:contract-results.md -report junit:contract-results.xml \
  -- "$@"
