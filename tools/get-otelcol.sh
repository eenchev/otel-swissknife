#!/bin/sh
# Downloads the core otelcol of a version listed in tools/otelcol-versions.txt,
# checks its SHA-256 and unpacks it to DIR (default bin/otelcol-VERSION).
# Usage: tools/get-otelcol.sh VERSION [DIR]
set -eu
version=$1
dir=${2:-bin/otelcol-$version}
sum=$(awk -v v="$version" '$1 == v { print $2 }' "$(dirname "$0")/otelcol-versions.txt")
[ -n "$sum" ] || { echo "version $version is not in tools/otelcol-versions.txt" >&2; exit 1; }
archive=otelcol_${version}_linux_amd64.tar.gz
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/$archive" \
  "https://github.com/open-telemetry/opentelemetry-collector-releases/releases/download/v$version/$archive"
echo "$sum  $tmp/$archive" | sha256sum -c -
mkdir -p "$dir"
tar -xzf "$tmp/$archive" -C "$dir" otelcol
echo "$dir/otelcol"
