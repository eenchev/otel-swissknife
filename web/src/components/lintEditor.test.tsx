import { fireEvent, render, screen, waitFor } from "@testing-library/preact";
import { describe, expect, it, vi } from "vitest";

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

describe("LintEditor with a lang", () => {
  it("colors the syntax and formats on the button and on Shift+Alt+F", async () => {
    let v = '{"a":1}';
    const { rerender } = render(
      <LintEditor
        lang="json"
        value={v}
        onInput={(x) => {
          v = x;
        }}
      />,
    );
    expect(document.querySelector(".code-layer .tk-key")?.textContent).toBe('"a"');
    // The shortcut hint has the class that hides it on touch screens.
    expect(screen.getByText("Shift+Alt+F").classList.contains("kbd-hint")).toBe(true);
    fireEvent.click(screen.getByText("Format"));
    await waitFor(() => {
      expect(v).toBe('{\n  "a": 1\n}');
    });
    v = "";
    const ta = document.querySelector("textarea");
    if (!ta) {
      throw new Error("no textarea");
    }
    fireEvent.keyDown(ta, { code: "KeyF", shiftKey: true, altKey: true });
    await waitFor(() => {
      expect(v).toBe('{\n  "a": 1\n}');
    });
    rerender(<LintEditor lang="json" value="{" onInput={() => undefined} />);
    fireEvent.click(screen.getByText("Format"));
    expect(await screen.findByText(/Not valid JSON/)).toBeTruthy();
    rerender(<LintEditor lang="json" value="{}" onInput={() => undefined} />);
    expect(screen.queryByText(/Not valid JSON/)).toBeNull();
  });
  it("has a Copy button only when asked", async () => {
    const writeText = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    const { rerender } = render(<LintEditor lang="json" value="{}" onInput={() => undefined} />);
    expect(screen.queryByText("Copy")).toBeNull();
    rerender(<LintEditor lang="json" copy value='{"a": 1}' onInput={() => undefined} />);
    fireEvent.click(screen.getByText("Copy"));
    await screen.findByText("Copied");
    expect(writeText).toHaveBeenCalledWith('{"a": 1}');
  });
  it("has no Format button without a lang", () => {
    render(<LintEditor value="x" onInput={() => undefined} />);
    expect(screen.queryByText("Format")).toBeNull();
  });
});

describe("LintEditor on a phone", () => {
  it("wraps the lines and grows with the text", () => {
    const listeners: (() => void)[] = [];
    vi.stubGlobal("matchMedia", () => ({
      matches: true,
      addEventListener: (_: string, f: () => void) => listeners.push(f),
      removeEventListener: vi.fn(),
    }));
    const { container, unmount } = render(
      <LintEditor value={"a: 1\nb: 2"} onInput={vi.fn()} lang="yaml" label="Code" />,
    );
    const ta = screen.getByLabelText<HTMLTextAreaElement>("Code");
    expect(ta.getAttribute("wrap")).toBe("soft");
    expect(container.querySelector(".lint-editor.wrap")).toBeTruthy();
    expect(ta.style.height).toMatch(/px$/);
    expect(listeners).toHaveLength(1);
    unmount();
    vi.unstubAllGlobals();
  });

  it("does not wrap on a wide screen", () => {
    render(<LintEditor value="a: 1" onInput={vi.fn()} label="Wide" />);
    const ta = screen.getByLabelText<HTMLTextAreaElement>("Wide");
    expect(ta.getAttribute("wrap")).toBe("off");
    expect(ta.style.height).toBe("");
  });
});
