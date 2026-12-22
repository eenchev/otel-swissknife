"""Tests for tools/changelog.py. Run: python3 tools/test_changelog.py"""

import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
import unittest

HERE = pathlib.Path(__file__).resolve().parent

CHANGELOG = "# Changelog\n\nIntro.\n\n## chart 1.0.0\n\nOld chart.\n\n## app 1.0.0\n\nOld app.\n"
BOTH = """## app

### Fixed

- Fix A,
  on two lines.

## chart

### New

- Value `a`.
"""
APP = "## app\n\n### What changed for you\n\n- Rename x.\n\n### Fixed\n\n- Fix B.\n"


class ChangelogTest(unittest.TestCase):
    def setUp(self):
        self.root = pathlib.Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.root)
        (self.root / "changes").mkdir()
        (self.root / "changes" / "README.md").write_text("# Not a change\n")
        (self.root / "CHANGELOG.md").write_text(CHANGELOG)

    def add(self, name, text):
        (self.root / "changes" / name).write_text(text)

    def names(self):
        return sorted(os.listdir(self.root / "changes"))

    def changelog(self):
        return (self.root / "CHANGELOG.md").read_text()

    def run_tool(self, *args):
        return subprocess.run(
            [sys.executable, str(HERE / "changelog.py"), *args], cwd=self.root, text=True, capture_output=True
        )

    def ok(self, *args):
        result = self.run_tool(*args)
        self.assertEqual(result.returncode, 0, result.stderr)

    def fails(self, want, *args):
        before = self.changelog(), self.names()
        result = self.run_tool(*args)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(want, result.stderr)
        self.assertEqual((self.changelog(), self.names()), before)

    def test_release_of_both(self):
        self.add("a.md", BOTH)
        self.add("b.md", APP)
        self.ok("check")
        self.ok("release", "--app", "1.1.0", "--chart", "1.2.0")
        want = """## chart 1.2.0

### What changed for you

- The chart deploys OTEL SwissKnife 1.1.0 and the MCP server 1.1.0.

### New

- Value `a`.

## app 1.1.0

### What changed for you

- Rename x.

### Fixed

- Fix A,
  on two lines.
- Fix B.

"""
        self.assertEqual(self.changelog(), CHANGELOG.replace("## chart 1.0.0", want + "## chart 1.0.0"))
        self.assertEqual(self.names(), ["README.md"])
        for component, version in (("app", "1.1.0"), ("chart", "1.2.0")):
            subprocess.run(
                ["sh", str(HERE / "release-notes.sh"), component, version],
                cwd=self.root, check=True, stdout=subprocess.DEVNULL,
            )

    def test_release_of_one_keeps_the_other(self):
        self.add("a.md", BOTH)
        self.add("b.md", APP)
        self.ok("release", "--app", "1.1.0")
        self.assertEqual(self.names(), ["README.md", "a.md"])
        self.assertEqual((self.root / "changes" / "a.md").read_text(), "## chart\n\n### New\n\n- Value `a`.\n")
        self.ok("release", "--chart", "1.0.1")
        self.assertIn("## chart 1.0.1\n\n### What changed for you\n\nNothing; you can", self.changelog())
        self.assertEqual(self.names(), ["README.md"])

    def test_release_refuses(self):
        self.fails("nothing for the app", "release", "--app", "1.1.0")
        self.add("a.md", APP)
        self.fails("already has", "release", "--app", "1.0.0")
        self.fails("not a MAJOR.MINOR.PATCH", "release", "--app", "v1.1")
        self.fails("nothing for the chart", "release", "--chart", "1.1.0")
        self.fails("needs --app", "release")

    def test_no_files_pass(self):
        self.ok("check")

    def test_wrong_files(self):
        for text, want in (
            ("", 'no "## app"'),
            ("- Text.\n", "text that is not below"),
            ("## app\n", "is empty"),
            ("## app\n\n### Fixes\n\n- A.\n", "is not a heading"),
            ("### New\n\n- A.\n", "is not a heading"),
            ("## app\n\n### New\n", "does not start with a list item"),
            ("## app\n\n### New\n\nText.\n", "does not start with a list item"),
            ("## app\n\n### New\n\n- A.\n\n### New\n\n- B.\n", "a second"),
            ("## app\n\n### New\n\n- A.\n\n## app\n", "a second"),
        ):
            with self.subTest(text=text):
                self.add("a.md", text)
                self.fails(want, "check")
                self.fails("changes/a.md", "release", "--app", "1.1.0")

    def test_other_problems(self):
        self.add("a.txt", APP)
        self.fails("does not end with .md", "check")
        os.remove(self.root / "changes" / "a.txt")
        (self.root / "CHANGELOG.md").write_text(CHANGELOG + "\n## Unreleased\n")
        self.fails("Unreleased", "check")


if __name__ == "__main__":
    unittest.main()
