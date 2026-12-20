#!/bin/sh
# fetch.sh writes the `otelcol components` output of each Collector release
# to DIR/DISTRIBUTION-VERSION.yaml, for tools/catalog. It downloads the
# linux/amd64 release archives. See docs/collector-compatibility.md.
#
#   tools/catalog/fetch.sh DIR VERSION...
set -eu
dir=$1
shift
mkdir -p "$dir"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
base=https://github.com/open-telemetry/opentelemetry-collector-releases/releases/download
for ver in "$@"; do
  for d in otelcol otelcol-contrib otelcol-k8s otelcol-otlp; do
    out=$dir/$d-$ver.yaml
    [ -s "$out" ] && continue
    rm -rf "$tmp/x" && mkdir "$tmp/x"
    if ! curl -fsSL "$base/v$ver/${d}_${ver}_linux_amd64.tar.gz" | tar xz -C "$tmp/x" "$d"; then
      echo "no release archive for $d $ver" >&2
      continue
    fi
    "$tmp/x/$d" components >"$out"
  done
done
