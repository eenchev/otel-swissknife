#!/usr/bin/env bash
# Installs the otel-swissknife release binary for the GitHub Action
# (action.yml). VERSION is a release such as 0.2.0, or "latest".
# It checks the SHA-256 sum of the archive.
set -euo pipefail
REPO=eenchev/otel-swissknife
case "${RUNNER_OS:-Linux}" in
  Linux) os=linux ;;
  macOS) os=darwin ;;
  *) echo "otel-swissknife action: $RUNNER_OS is not supported; use Linux or macOS" >&2; exit 2 ;;
esac
case "${RUNNER_ARCH:-X64}" in
  X64) arch=amd64 ;;
  ARM64) arch=arm64 ;;
  *) echo "otel-swissknife action: $RUNNER_ARCH is not supported; use X64 or ARM64" >&2; exit 2 ;;
esac
version=${VERSION:-latest}
if [ "$version" = latest ]; then
  version=$(gh api "repos/$REPO/releases/latest" --jq .tag_name)
fi
version=${version#v}
name="otel-swissknife-$version-$os-$arch.tar.gz"
url="https://github.com/$REPO/releases/download/v$version"
dir="${RUNNER_TEMP:-/tmp}/otel-swissknife-$version"
mkdir -p "$dir"
curl -fsSL -o "$dir/$name" "$url/$name"
curl -fsSL -o "$dir/sums.txt" "$url/otel-swissknife-$version-sha256sums.txt"
(cd "$dir" && grep " $name\$" sums.txt | sha256sum -c -)
tar -xzf "$dir/$name" -C "$dir"
bin=$(find "$dir" -type f -name otel-swissknife | head -n 1)
[ -n "$bin" ] || { echo "otel-swissknife action: no binary in $name" >&2; exit 2; }
chmod +x "$bin"
dirname "$bin" >> "${GITHUB_PATH:-/dev/null}"
echo "otel-swissknife $version installed"
