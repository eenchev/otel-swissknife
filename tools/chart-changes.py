#!/usr/bin/env python3
"""Writes the artifacthub.io/changes annotation of a chart release.

Artifact Hub shows the changelog of a chart version from the
artifacthub.io/changes annotation in its Chart.yaml. This script reads the
release notes of the version (the output of tools/release-notes.sh chart X.Y.Z)
on stdin and maps each line to a change:

    ### What changed for you  ->  kind: changed
    ### New                   ->  kind: added
    ### Fixed                 ->  kind: fixed

A line "Nothing; ..." under "What changed for you" is not a change. A leading
"Chart: " is removed. With --chart FILE, the script adds the annotation to the
annotations of that Chart.yaml (release-chart.yml does this before it packages
the chart; the change is not committed). Without --chart, it prints the
annotation value.

    sh tools/release-notes.sh chart 0.0.2 | python3 tools/chart-changes.py --chart charts/otel-swissknife/Chart.yaml
"""

import argparse
import json
import re
import sys

KINDS = {
    "What changed for you": "changed",
    "New": "added",
    "Fixed": "fixed",
}


def parse(notes):
    """Returns a list of (kind, description) from the release notes."""
    changes = []
    kind = None
    current = None

    def flush():
        nonlocal current
        if current is not None and kind is not None:
            text = " ".join(current).strip()
            text = re.sub(r"^Chart:\s*", "", text)
            text = text.replace("`", "")
            if text and not (kind == "changed" and text.startswith("Nothing")):
                changes.append((kind, text))
        current = None

    for raw in notes.splitlines():
        line = raw.rstrip()
        heading = re.match(r"^###\s+(.*)$", line)
        if heading:
            flush()
            kind = KINDS.get(heading.group(1).strip())
            continue
        if not line.strip():
            flush()
            continue
        bullet = re.match(r"^\s*[-*]\s+(.*)$", line)
        if bullet:
            flush()
            current = [bullet.group(1)]
        elif current is not None:
            current.append(line.strip())
        else:
            current = [line.strip()]
    flush()
    return changes


def render(changes, indent):
    """Returns the YAML list of the changes, indented by indent spaces."""
    pad = " " * indent
    out = []
    for kind, text in changes:
        out.append(f"{pad}- kind: {kind}")
        out.append(f"{pad}  description: {json.dumps(text, ensure_ascii=False)}")
    return "\n".join(out) + "\n"


def add_to_chart(path, changes):
    with open(path, encoding="utf-8") as handle:
        lines = handle.read().splitlines(keepends=True)
    if any(line.startswith("  artifacthub.io/changes:") for line in lines):
        sys.exit(f"chart-changes: {path} already has artifacthub.io/changes")
    try:
        start = next(i for i, line in enumerate(lines) if line.rstrip() == "annotations:")
    except StopIteration:
        sys.exit(f"chart-changes: {path} has no top-level annotations: key")
    end = start + 1
    while end < len(lines) and (lines[end].startswith(" ") or not lines[end].strip()):
        end += 1
    block = "  artifacthub.io/changes: |\n" + render(changes, 4)
    lines.insert(end, block)
    with open(path, "w", encoding="utf-8") as handle:
        handle.write("".join(lines))


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--chart", help="the Chart.yaml to add the annotation to")
    args = parser.parse_args()
    changes = parse(sys.stdin.read())
    if not changes:
        sys.exit("chart-changes: the release notes have no change for Artifact Hub")
    if args.chart:
        add_to_chart(args.chart, changes)
    else:
        sys.stdout.write(render(changes, 0))


if __name__ == "__main__":
    main()
