"""Tests for tools/chart-changes.py. Run: python3 tools/test_chart_changes.py"""

import importlib.util
import os
import shutil
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("chart_changes", os.path.join(HERE, "chart-changes.py"))
chart_changes = importlib.util.module_from_spec(spec)
spec.loader.exec_module(chart_changes)

NOTES = """### What changed for you

- Chart: the chart always runs one replica. `replicaCount` is removed.
  If you set it, the chart stops with an error.

### New

- Chart: `mountFiles` mounts files.
- A "quoted" word: and a colon.

### Fixed

- The probe path.
"""


class ParseTest(unittest.TestCase):
    def test_kinds_and_text(self):
        self.assertEqual(
            chart_changes.parse(NOTES),
            [
                ("changed", "the chart always runs one replica. replicaCount is removed. If you set it, the chart stops with an error."),
                ("added", "mountFiles mounts files."),
                ("added", 'A "quoted" word: and a colon.'),
                ("fixed", "The probe path."),
            ],
        )

    def test_nothing_is_not_a_change(self):
        notes = "### What changed for you\n\nNothing; you can upgrade without changes.\n\n### New\n\n- One.\n"
        self.assertEqual(chart_changes.parse(notes), [("added", "One.")])

    def test_unknown_section_is_skipped(self):
        notes = "### What changed for you\n\nNothing.\n\n### Other\n\n- Skip.\n"
        self.assertEqual(chart_changes.parse(notes), [])


class ChartTest(unittest.TestCase):
    def test_adds_annotation_to_the_real_chart(self):
        tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, tmp)
        chart = os.path.join(tmp, "Chart.yaml")
        shutil.copy(os.path.join(HERE, "..", "charts", "otel-swissknife", "Chart.yaml"), chart)
        subprocess.run(
            [sys.executable, os.path.join(HERE, "chart-changes.py"), "--chart", chart],
            input=NOTES, text=True, check=True,
        )
        with open(chart, encoding="utf-8") as handle:
            text = handle.read()
        self.assertIn("  artifacthub.io/changes: |\n    - kind: changed\n", text)
        self.assertIn('      description: "A \\"quoted\\" word: and a colon."\n', text)
        # The annotation is inside annotations: no top-level key comes
        # between them.
        before = text.split("  artifacthub.io/changes: |\n", 1)[0]
        tail = before.split("\nannotations:\n", 1)[1]
        for line in tail.splitlines():
            self.assertTrue(line.startswith(" ") or not line.strip(), line)

    def test_no_changes_fails(self):
        result = subprocess.run(
            [sys.executable, os.path.join(HERE, "chart-changes.py")],
            input="### What changed for you\n\nNothing; no changes.\n", text=True, capture_output=True,
        )
        self.assertNotEqual(result.returncode, 0)


if __name__ == "__main__":
    unittest.main()
