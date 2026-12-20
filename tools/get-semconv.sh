#!/bin/sh
# Clones the latest release of the OpenTelemetry semantic conventions to
# DIR (default bin/semconv), or the release VERSION (such as v1.46.0).
# Usage: tools/get-semconv.sh [DIR] [VERSION]
set -eu
dir=${1:-bin/semconv}
repo=https://github.com/open-telemetry/semantic-conventions.git
version=${2:-$(git ls-remote --tags --refs "$repo" 'v1.*' | awk -F/ '{print $3}' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sort -V | tail -n 1)}
rm -rf "$dir"
git clone --quiet --depth 1 --branch "$version" "$repo" "$dir"
echo "semantic-conventions $version in $dir"
