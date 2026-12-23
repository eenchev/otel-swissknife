import { describe, expect, it } from "vitest";

import { showActive } from "../components/pageTabs";
import { lensesOf } from "./insights";
import type { PIIReport } from "./pii";

const none = { checks: null, clock: null, dups: null, pii: null, arrow: null };

describe("lensesOf", () => {
  it("puts the lenses that found something first, and Compare last", () => {
    const l = lensesOf(
      {
        ...none,
        checks: { issues: [], checked: 3, overflow: 0 },
        pii: { findings: [{}, {}], scanned: 1, overflow: 0 } as unknown as PIIReport,
      },
      false,
    );
    expect(l.map((x) => x.key)).toEqual([
      "pii",
      "checks",
      "clock",
      "duplicates",
      "contracts",
      "diff",
      "backends",
    ]);
    expect(l[0]?.count).toBe(2);
    expect(l[2]?.count).toBeNull();
    expect(l.map((x) => x.group)).toEqual([
      "detect",
      "detect",
      "detect",
      "detect",
      "run",
      "run",
      "run",
    ]);
    expect(l.find((x) => x.key === "diff")?.label).toBe("Capture diff");
    expect(l.find((x) => x.key === "backends")?.label).toBe("Compare backends");
  });

  it("adds Arrow when it is on; cardinality is in Breakdown", () => {
    const keys = lensesOf(none, true).map((x) => x.key);
    expect(keys).not.toContain("cardinality");
    expect(keys).toContain("arrow");
  });
});

describe("showActive", () => {
  it("centers the active link of a row that scrolls", () => {
    const row = document.createElement("nav");
    const a = document.createElement("a");
    a.setAttribute("aria-current", "page");
    row.append(a);
    const set = (el: HTMLElement, props: Record<string, number>): void => {
      for (const [k, v] of Object.entries(props)) {
        Object.defineProperty(el, k, { value: v, configurable: true });
      }
    };
    set(row, { scrollWidth: 800, clientWidth: 300, offsetLeft: 10 });
    set(a, { offsetLeft: 610, offsetWidth: 100 });
    showActive(row);
    expect(row.scrollLeft).toBe(500);
    set(row, { scrollWidth: 300 }); // no scroll: stays
    row.scrollLeft = 0;
    showActive(row);
    expect(row.scrollLeft).toBe(0);
    showActive(null);
  });
});
