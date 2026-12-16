#!/bin/sh
# Fails when the total statement coverage in a Go cover profile is below a
# minimum. Usage: tools/check-coverage.sh PROFILE MIN_PERCENT
# Make the profile with -coverpkg=./..., so that end-to-end tests count for
# every package that they run.
set -eu
profile="$1"
min="$2"
total="$(go tool cover -func="$profile" | awk '/^total:/ { sub(/%/, "", $NF); print $NF }')"
if [ -z "$total" ]; then
	echo "check-coverage: no total in $profile" >&2
	exit 1
fi
if awk -v t="$total" -v m="$min" 'BEGIN { exit !(t < m) }'; then
	echo "check-coverage: total coverage is ${total}%, the minimum is ${min}% (docs/CODE-QUALITY.md)" >&2
	exit 1
fi
echo "check-coverage: total coverage is ${total}% (minimum ${min}%)"
