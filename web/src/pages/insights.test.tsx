import { lensesOf } from "./insights";
import type { PIIReport } from "./pii";

const none = { checks: null, clock: null, dups: null, pii: null, arrow: null, card: null };

describe("lensesOf", () => {
  it("puts the lenses that found something first, and Compare last", () => {
    const l = lensesOf(
      "traces",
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
  });

  it("adds cardinality for metrics and Arrow when it is on", () => {
    const keys = lensesOf("metrics", none, true).map((x) => x.key);
    expect(keys).toContain("cardinality");
    expect(keys).toContain("arrow");
  });
});
