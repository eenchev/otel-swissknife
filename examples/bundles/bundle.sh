#!/bin/sh
# Exports a redacted bundle of a capture from one proxy and imports it into
# another proxy. See docs/bundles.md.
#
#   sh examples/bundles/bundle.sh [from-url] [to-url] [capture-id]
set -eu
FROM=${1:-http://127.0.0.1:8080}
TO=${2:-http://127.0.0.1:8081}
ID=${3:-tail-traces}

# Mask the default sensitive values, and also user.id and client.address.
curl -fsS -o bundle.json "$FROM/api/v1/captures/$ID/bundle?keys=user.id,client.address"
echo "wrote bundle.json"

curl -fsS -X POST -H 'Content-Type: application/json' --data-binary @bundle.json \
  "$TO/api/v1/captures/import"
echo
