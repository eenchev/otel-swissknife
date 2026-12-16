#!/bin/sh
# Updates the version pins Dependabot cannot read, and writes a Markdown
# summary of what moved for the pull request body:
#
#   - Dockerfile  ARG GO_VERSION           newest stable Go, as MAJOR.MINOR
#   - Makefile    GOLANGCI_LINT_VERSION     newest golangci-lint release
#   - Makefile    HELM_VERSION              newest Helm release
#   - Makefile    GOVULNCHECK_VERSION       newest golang.org/x/vuln
#   - web/.nvmrc                            newest Node LTS major
#
# Go modules, GitHub Actions, npm packages and the Docker base images are
# Dependabot's (.github/dependabot.yml). go.mod's `go` line is left alone: it
# is the oldest Go the module supports, not the one it is built with.
#
#   sh tools/update-pins.sh [SUMMARY_FILE]
#
# Needs curl, jq and go; GH_TOKEN, when set, raises the GitHub API rate limit.
# Run from the repository root.
set -eu

summary="${1:-/dev/stdout}"
changes=""

gh_latest() {
	if [ -n "${GH_TOKEN:-}" ]; then
		curl -fsSL -H "Authorization: Bearer $GH_TOKEN" "https://api.github.com/repos/$1/releases/latest"
	else
		curl -fsSL "https://api.github.com/repos/$1/releases/latest"
	fi | jq -r .tag_name
}

# set_pin FILE SED_PREFIX NAME OLD NEW
set_pin() {
	file="$1" prefix="$2" name="$3" old="$4" new="$5"
	if [ -z "$new" ] || [ "$new" = null ]; then
		echo "update-pins: could not resolve the newest $name" >&2
		exit 1
	fi
	if [ "$old" = "$new" ]; then
		echo "$name is current at $old"
		return
	fi
	# Never move a pin backwards: a release listed as latest can be older than
	# a pin set by hand to a newer prerelease or patch.
	if [ "$(printf '%s\n%s\n' "${old#v}" "${new#v}" | sort -V | tail -n 1)" != "${new#v}" ]; then
		echo "$name pin $old is newer than $new; leaving it"
		return
	fi
	tmp="$(mktemp)"
	sed "s|^${prefix}${old}\$|${prefix}${new}|" "$file" > "$tmp"
	mv "$tmp" "$file"
	echo "$name: $old -> $new"
	changes="${changes}| ${name} | \`${old}\` | \`${new}\` |
"
}

pin() { sed -n "s|^$2||p" "$1"; }

go_new="$(curl -fsSL 'https://go.dev/dl/?mode=json' | jq -r '[.[] | select(.stable)][0].version' | sed -E 's/^go([0-9]+\.[0-9]+).*/\1/')"
set_pin Dockerfile 'ARG GO_VERSION=' Go "$(pin Dockerfile 'ARG GO_VERSION=')" "$go_new"

set_pin Makefile 'GOLANGCI_LINT_VERSION := ' golangci-lint \
	"$(pin Makefile 'GOLANGCI_LINT_VERSION := ')" "$(gh_latest golangci/golangci-lint)"

set_pin Makefile 'HELM_VERSION := ' Helm \
	"$(pin Makefile 'HELM_VERSION := ')" "$(gh_latest helm/helm)"

vuln_new="$(GOFLAGS=-mod=mod go list -m -json golang.org/x/vuln@latest | jq -r .Version)"
set_pin Makefile 'GOVULNCHECK_VERSION := ' govulncheck \
	"$(pin Makefile 'GOVULNCHECK_VERSION := ')" "$vuln_new"

node_new="$(curl -fsSL https://nodejs.org/dist/index.json | jq -r '[.[] | select(.lts != false)][0].version' | sed -E 's/^v([0-9]+).*/\1/')"
set_pin web/.nvmrc '' Node "$(cat web/.nvmrc)" "$node_new"

if [ -n "$changes" ]; then
	{
		echo "Scheduled update of the version pins Dependabot cannot read (\`tools/update-pins.sh\`)."
		echo
		echo "| Pin | From | To |"
		echo "|---|---|---|"
		printf '%s' "$changes"
		echo
		echo "Before this pull request was opened, the workflow ran the lint, the tests, the chart checks and the image build against the new versions."
	} > "$summary"
fi
