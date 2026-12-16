#!/bin/sh
# Fails when artifacthub-repo.yml is not valid: Artifact Hub then stops to
# show the chart repository as verified.
set -eu
file="${1:-artifacthub-repo.yml}"
id="$(sed -n 's/^repositoryID: *\([^ ]*\) *$/\1/p' "$file")"
if ! printf '%s' "$id" | grep -Eq '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'; then
	echo "check-artifacthub: $file has no repositoryID UUID (got \"$id\")" >&2
	exit 1
fi
image="$(sed -n 's/^ *image: *ghcr.io\/eenchev\/otel-swissknife:\(.*\)$/\1/p' charts/otel-swissknife/Chart.yaml)"
app="$(sed -n 's/^appVersion: *"\{0,1\}\([^"]*\)"\{0,1\}$/\1/p' charts/otel-swissknife/Chart.yaml)"
mcp="$(sed -n 's/^ *image: *ghcr.io\/eenchev\/otel-swissknife-mcp:\(.*\)$/\1/p' charts/otel-swissknife/Chart.yaml)"
if [ "$mcp" != "$app" ]; then
	echo "check-artifacthub: the artifacthub.io/images tag of the MCP server ($mcp) is not the appVersion ($app) in Chart.yaml" >&2
	exit 1
fi
if [ "$image" != "$app" ]; then
	echo "check-artifacthub: the artifacthub.io/images tag ($image) is not the appVersion ($app) in Chart.yaml" >&2
	exit 1
fi
icon="$(sed -n 's/^icon: *//p' charts/otel-swissknife/Chart.yaml)"
case "$icon" in
https://raw.githubusercontent.com/eenchev/otel-swissknife/main/*)
	if [ ! -f "${icon#https://raw.githubusercontent.com/eenchev/otel-swissknife/main/}" ]; then
		echo "check-artifacthub: the icon $icon in Chart.yaml is not a file in the repository" >&2
		exit 1
	fi
	;;
*)
	echo "check-artifacthub: Chart.yaml has no icon URL in this repository (got \"$icon\")" >&2
	exit 1
	;;
esac
echo "check-artifacthub: repositoryID $id, image tag $app"
