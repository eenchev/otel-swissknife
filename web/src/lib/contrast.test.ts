// The text colors of both themes must meet WCAG AA (4.5:1) on the surfaces.
import css from "../style.css?raw";

function block(selector: string): Record<string, string> {
  const start = css.indexOf(selector + " {");
  const body = css.slice(start, css.indexOf("}", start));
  const out: Record<string, string> = {};
  for (const m of body.matchAll(/--([\w-]+):\s*(#[0-9a-f]{6})/gi)) {
    out[m[1] ?? ""] = m[2] ?? "";
  }
  return out;
}

function lum(hex: string): number {
  const c = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255);
  const [r, g, b] = c.map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
  return 0.2126 * (r ?? 0) + 0.7152 * (g ?? 0) + 0.0722 * (b ?? 0);
}

function ratio(a: string, b: string): number {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return ((hi ?? 0) + 0.05) / ((lo ?? 0) + 0.05);
}

const TOKENS = ["tk-key", "tk-str", "tk-num", "tk-kw", "tk-fn", "tk-com", "tk-op", "tk-var"];
const TEXT = ["text-primary", "text-secondary", "text-muted", "accent", "good", "warn", "bad"];
const PILLS = ["good", "warn", "bad", "pending"];
const SURFACES = ["bg", "surface-1", "surface-2"];

describe.each([
  ["light", ":root"],
  ["dark", ':root[data-theme="dark"]'],
])("contrast of the %s theme", (_name, selector) => {
  const t = block(selector);
  it.each(TEXT)("%s is readable on all surfaces", (fg) => {
    for (const bg of SURFACES) {
      expect(ratio(t[fg] ?? "", t[bg] ?? "")).toBeGreaterThanOrEqual(4.5);
    }
  });
  it.each(TOKENS)("code color %s is readable on all surfaces", (fg) => {
    for (const bg of SURFACES) {
      expect(ratio(t[fg] ?? "", t[bg] ?? "")).toBeGreaterThanOrEqual(4.5);
    }
  });
  it.each(PILLS)("the %s pill is readable", (p) => {
    expect(ratio(t[p] ?? "", t[p + "-bg"] ?? "")).toBeGreaterThanOrEqual(4.5);
  });
  it("the text of a primary button is readable", () => {
    expect(ratio(t["on-accent"] ?? "", t.accent ?? "")).toBeGreaterThanOrEqual(4.5);
  });
  it("the focus ring is visible on all surfaces (3:1)", () => {
    for (const bg of SURFACES) {
      expect(ratio(t.accent ?? "", t[bg] ?? "")).toBeGreaterThanOrEqual(3);
    }
  });
});

it("the auto dark theme has the same colors as the dark theme", () => {
  expect(block(':root:where(:not([data-theme="light"]))')).toEqual(
    block(':root[data-theme="dark"]'),
  );
});
