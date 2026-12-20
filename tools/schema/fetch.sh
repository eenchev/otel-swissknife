#!/bin/sh
# fetch.sh clones the Collector sources of one release (core and contrib)
# into DIR/core and DIR/contrib, for tools/schema. See
# docs/collector-lint.md.
#
#   tools/schema/fetch.sh DIR VERSION
set -eu
dir=$1
ver=$2
mkdir -p "$dir"
for repo in core:opentelemetry-collector contrib:opentelemetry-collector-contrib; do
  name=${repo%%:*}
  [ -d "$dir/$name-$ver" ] && continue
  git clone -q --depth 1 --branch "v$ver" "https://github.com/open-telemetry/${repo#*:}.git" "$dir/$name-$ver"
done
