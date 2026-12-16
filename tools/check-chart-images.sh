#!/bin/sh
# Checks the default image tags of the chart, as in
# prometheus-universal-exporter: image.tag and mcp.image.tag are empty, thus
# the proxy and the MCP server images render with the chart's appVersion,
# never a moving tag such as latest. A tag set in the values wins. Run from
# the repository root; make helm-test runs it.
set -eu
chart=charts/otel-swissknife
app="$(sed -n 's/^appVersion: *"\{0,1\}\([^"]*\)"\{0,1\}$/\1/p' "$chart/Chart.yaml")"

images() {
	helm template test "$chart" --set mcp.enabled=true --set mcp.noAuth=true "$@" \
		--show-only templates/deployment.yaml | sed -n 's/^ *image: *"\{0,1\}\([^"]*\)"\{0,1\}$/\1/p'
}

expect() {
	got="$1"
	shift
	for want in "$@"; do
		if ! printf '%s\n' "$got" | grep -Fxq "$want"; then
			echo "check-chart-images: want image $want; the chart renders:" >&2
			printf '  %s\n' $got >&2
			exit 1
		fi
	done
}

default="$(images)"
expect "$default" "ghcr.io/eenchev/otel-swissknife:$app" "ghcr.io/eenchev/otel-swissknife-mcp:$app"
if printf '%s\n' "$default" | grep -q ':latest$'; then
	echo "check-chart-images: the chart renders a latest tag by default" >&2
	exit 1
fi
expect "$(images --set image.tag=9.9.9 --set mcp.image.tag=9.9.8)" \
	"ghcr.io/eenchev/otel-swissknife:9.9.9" "ghcr.io/eenchev/otel-swissknife-mcp:9.9.8"
echo "check-chart-images: by default the chart deploys $(printf '%s ' $default)"
