import { fireEvent, render, screen } from "@testing-library/preact";
import { describe, expect, it } from "vitest";

import { counts } from "../pages/collectorLint";
import { toMarks } from "../lib/ottlLint";
import { LintEditor, type Mark, markLine, offsetOf } from "./lintEditor";

const m = (line: number, col: number, end: number, severity: Mark["severity"] = "error"): Mark => ({
  severity,
  message: `m${String(line)}:${String(col)}`,
  line,
  col,
  end_col: end,
});

describe("markLine", () => {
  it("splits a line around its marks", () => {
    const marks = [m(1, 5, 8), m(2, 1, 3), m(1, 1, 3, "warning")];
    expect(markLine("abcdefghij", 1, marks)).toEqual([
      { text: "ab", mark: 2 },
      { text: "cd" },
      { text: "efg", mark: 0 },
      { text: "hij" },
    ]);
    expect(markLine("", 3, marks)).toEqual([{ text: "" }]);
  });
  it("keeps a mark at the end of a line visible and skips overlaps", () => {
    expect(markLine("ab", 1, [m(1, 3, 4)])).toEqual([{ text: "ab" }, { text: " ", mark: 0 }]);
    expect(markLine("abcdef", 1, [m(1, 1, 5), m(1, 2, 3)])).toEqual([
      { text: "abcd", mark: 0 },
      { text: "ef" },
    ]);
  });
});

describe("lint helpers", () => {
  it("finds offsets, counts and line marks", () => {
    expect(offsetOf("ab\ncd\nef", 3, 2)).toBe(7);
    expect(counts([])).toBe("No problems found.");
    expect(counts([m(1, 1, 2), m(2, 1, 2, "warning"), m(3, 1, 2, "warning")])).toBe(
      "1 error, 2 warnings.",
    );
    expect(toMarks(["  set(x)  ", "y"], [{ index: 0, severity: "error", message: "bad" }])).toEqual(
      [{ severity: "error", message: "bad", line: 1, col: 3, end_col: 9 }],
    );
  });
});

describe("LintEditor", () => {
  it("underlines findings and lists them", () => {
    let v = "";
    render(
      <LintEditor
        value={"a: 1\nb: 2"}
        marks={[m(2, 1, 2, "warning")]}
        onInput={(x) => {
          v = x;
        }}
      />,
    );
    const span = document.querySelector("span.lint-warning");
    expect(span?.textContent).toBe("b");
    const item = screen.getByText("m2:1");
    fireEvent.click(item);
    const ta = document.querySelector("textarea");
    expect(ta?.selectionStart).toBe(5);
    expect(ta?.selectionEnd).toBe(6);
    if (!ta) {
      throw new Error("no textarea");
    }
    fireEvent.input(ta, { target: { value: "c: 3" } });
    expect(v).toBe("c: 3");
  });
});
