#!/usr/bin/env python3
"""Combines the changelog files of the pull requests into CHANGELOG.md.

Each pull request that a user can notice adds one file to changes/
(changes/README.md gives its format). Run from the repository root:

    python3 tools/changelog.py check
    python3 tools/changelog.py release --app 1.8.0 --chart 1.8.0

check fails when a file has a wrong format, or when CHANGELOG.md has an
"## Unreleased" section. release writes the sections of the release at the top
of CHANGELOG.md, to edit before the commit, and removes from changes/ what it
wrote. With only --app or only --chart, the lines of the other one stay in
their files for its next release.
"""

import argparse
import pathlib
import re
import sys

COMPONENTS = ("app", "chart")
CHANGED = "What changed for you"
KINDS = (CHANGED, "New", "Fixed")
NOTHING = "Nothing; you can upgrade without changes."


class Problem(Exception):
    """A problem that the user must correct."""


def parse(text):
    """Returns {component: {kind: text}} of one changelog file."""
    found = {}
    component = kind = None
    for number, line in enumerate(text.splitlines(), 1):
        heading = re.match(r"(#+)\s+(.*?)\s*$", line)
        if heading and heading[1] == "##" and heading[2] in COMPONENTS:
            component, kind = heading[2], None
            if component in found:
                raise Problem(f'line {number}: a second "## {component}"')
            found[component] = {}
        elif heading and heading[1] == "###" and heading[2] in KINDS and component:
            kind = heading[2]
            if kind in found[component]:
                raise Problem(f'line {number}: a second "### {kind}" in "## {component}"')
            found[component][kind] = []
        elif heading:
            raise Problem(
                f'line {number}: "{line}" is not a heading of a changelog file; use "## app" or "## chart", '
                f'and below it "### {CHANGED}", "### New" or "### Fixed"'
            )
        elif kind:
            found[component][kind].append(line.rstrip())
        elif line.strip():
            raise Problem(f"line {number}: text that is not below a ### heading")
    if not found:
        raise Problem('no "## app" or "## chart"')
    return {name: clean(name, kinds) for name, kinds in found.items()}


def clean(component, kinds):
    """Joins the lines of each kind and checks that they are list items."""
    if not kinds:
        raise Problem(f'"## {component}" is empty')
    out = {}
    for kind, lines in kinds.items():
        out[kind] = "\n".join(lines).strip("\n")
        if not out[kind].startswith("- "):
            raise Problem(f'"### {kind}" in "## {component}" does not start with a list item ("- ")')
    return out


def load(root):
    """Returns {path: parsed file} of changes/, sorted by name."""
    files, problems = {}, []
    for path in sorted((root / "changes").iterdir()):
        if path.name == "README.md":
            continue
        try:
            if path.suffix != ".md":
                raise Problem("the name does not end with .md")
            files[path] = parse(path.read_text(encoding="utf-8"))
        except Problem as err:
            problems.append(f"changes/{path.name}: {err}")
    if re.search(r"^## Unreleased", read_changelog(root), re.MULTILINE):
        problems.append('CHANGELOG.md has "## Unreleased"; put these lines into a file in changes/')
    if problems:
        raise Problem("\n".join(problems))
    return files


def read_changelog(root):
    return (root / "CHANGELOG.md").read_text(encoding="utf-8")


def section(component, version, files, first=None):
    """Returns the CHANGELOG.md section of a release."""
    out = [f"## {component} {version}"]
    for kind in KINDS:
        items = [f[component][kind] for f in files.values() if kind in f.get(component, {})]
        if kind == CHANGED:
            items = ([first] if first else []) + items or [NOTHING]
        if items:
            out += [f"### {kind}", "\n".join(items)]
    return "\n\n".join(out) + "\n\n"


def render(parsed):
    """Returns the text of a changelog file."""
    out = []
    for component, kinds in parsed.items():
        out.append(f"## {component}")
        for kind, text in kinds.items():
            out += [f"### {kind}", text]
    return "\n\n".join(out) + "\n"


def release(root, versions):
    """Writes the sections of versions ({component: version}) and cleans up."""
    files = load(root)
    changelog = read_changelog(root)
    for component, version in versions.items():
        if not re.fullmatch(r"\d+\.\d+\.\d+", version):
            raise Problem(f'"{version}" is not a MAJOR.MINOR.PATCH version')
        if re.search(rf"^## {component} {re.escape(version)}$", changelog, re.MULTILINE):
            raise Problem(f'CHANGELOG.md already has "## {component} {version}"')
        if len(versions) == 1 and not any(component in f for f in files.values()):
            raise Problem(f"changes/ has nothing for the {component}")
    text = ""
    if "chart" in versions:
        app = versions.get("app")
        first = f"- The chart deploys OTEL SwissKnife {app} and the MCP server {app}." if app else None
        text += section("chart", versions["chart"], files, first)
    if "app" in versions:
        text += section("app", versions["app"], files)
    top = re.search(r"^## ", changelog, re.MULTILINE)
    at = top.start() if top else len(changelog)
    (root / "CHANGELOG.md").write_text(changelog[:at] + text + changelog[at:], encoding="utf-8")
    for path, parsed in files.items():
        rest = {name: kinds for name, kinds in parsed.items() if name not in versions}
        if not rest:
            path.unlink()
        elif rest != parsed:
            path.write_text(render(rest), encoding="utf-8")


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("check", help="check the files in changes/")
    cmd = commands.add_parser("release", help="move changes/ into CHANGELOG.md")
    for component in COMPONENTS:
        cmd.add_argument(f"--{component}", metavar="X.Y.Z", help=f"the version of the {component}")
    args = parser.parse_args()
    root = pathlib.Path()
    try:
        if args.command == "check":
            load(root)
            return
        versions = {c: getattr(args, c) for c in COMPONENTS if getattr(args, c)}
        if not versions:
            parser.error("release needs --app, --chart or both")
        release(root, versions)
    except Problem as err:
        sys.exit(f"changelog: {err}")


if __name__ == "__main__":
    main()
