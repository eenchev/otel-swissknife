#!/bin/sh
# Fails when a Markdown document that git tracks has more lines than the
# limit. CHANGELOG.md is not checked: it grows with each release.
# Usage: tools/check-doc-length.sh MAX_LINES
set -eu
max="$1"
fail=0
for f in $(git ls-files '*.md' | grep -v '^CHANGELOG\.md$'); do
	n="$(wc -l < "$f" | tr -d ' ')"
	if [ "$n" -gt "$max" ]; then
		echo "check-doc-length: $f has $n lines, the limit is $max. Make it shorter or divide it (docs/CODE-QUALITY.md)" >&2
		fail=1
	fi
done
exit "$fail"
