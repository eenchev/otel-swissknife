#!/bin/sh
# Fails when a line of the old standalone surface is not in the new one, and
# the removed file gives no reason for it. A line of the removed file is the
# line of the surface, " # " and the reason; a line that ends with * before
# the reason is a prefix (docs/parity-tests.md).
# Usage: tools/check-surface.sh OLD NEW REMOVED
set -eu
awk '
	FILENAME == ARGV[1] { if (NF) now[$0] = 1; next }
	FILENAME == ARGV[2] {
		if (!NF || /^#/) next
		i = index($0, " # ")
		if (!i || substr($0, i + 3) !~ /[^ ]/) { print "check-surface: no reason: " $0; bad = 1; next }
		l = substr($0, 1, i - 1)
		if (sub(/\*$/, "", l)) prefix[l] = 1; else reason[l] = 1
		next
	}
	NF && !($0 in now) && !($0 in reason) {
		for (p in prefix) if (index($0, p) == 1) next
		print "check-surface: removed from the standalone role: " $0; bad = 1
	}
	END {
		if (bad) print "check-surface: put it back, or give the reason in standalone-removed.txt (docs/parity-tests.md)"
		exit bad
	}
' "$2" "$3" "$1" >&2
echo "check-surface: nothing was removed from the standalone role without a reason"
