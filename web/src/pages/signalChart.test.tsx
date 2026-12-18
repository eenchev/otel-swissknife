import { render } from "@testing-library/preact";

import type { HistoryPoint, SignalDetail } from "../lib/types";
import { RateChart, overlaysOf, rateStats } from "./signalChart";

const pt = (t: number, items: number, errors: number, failed: number): HistoryPoint => ({
  t,
  items,
  errors,
  failed,
  rejected: 0,
  requests: 0,
  bytes: 0,
});

describe("rateStats", () => {
  const hist = [pt(1, 10, 1, 2), pt(2, 30, 3, 0), pt(3, 99, 9, 9)]; // the last second is still filling

  it("takes the peak and the error share of the complete seconds", () => {
    expect(rateStats("traces", hist)).toEqual({ peak: 30, peakAt: 2, errorPct: 10 });
  });

  it("uses the failed items for signals with no error items", () => {
    expect(rateStats("metrics", hist).errorPct).toBe(5);
  });

  it("has no peak time and no share with no traffic", () => {
    expect(rateStats("logs", [pt(1, 0, 0, 0)])).toEqual({ peak: 0, peakAt: null, errorPct: null });
  });
});

describe("overlaysOf", () => {
  it("shows errors only for traces and logs", () => {
    expect(overlaysOf("logs").map((o) => o.name)).toEqual(["errors/s", "dropped/s"]);
    expect(overlaysOf("profiles").map((o) => o.name)).toEqual(["dropped/s"]);
    expect(overlaysOf("metrics")[0]?.value({ ...pt(1, 0, 0, 2), rejected: 3 })).toBe(5);
  });
});

describe("RateChart", () => {
  it("shows the legend, the marks and the key numbers", () => {
    const d = {
      item_noun: "spans",
      items_per_sec: 4,
      history: [pt(1, 4, 0, 0), pt(2, 8, 2, 0), pt(3, 0, 0, 0)],
      events: [{ t: 2, kind: "reload", text: "config reloaded" }],
      latency_p95_ms: 12.5,
    } as unknown as SignalDetail;
    const c = render(<RateChart signal="traces" d={d} />).container;
    expect(c.querySelector(".legend")?.textContent).toBe("spans/serrors/sdropped/s");
    expect(c.querySelectorAll(".ev.info")).toHaveLength(1);
    const stats = c.querySelector(".stats")?.textContent ?? "";
    expect(stats).toContain("peak/s8");
    expect(stats).toContain("12.5 ms");
    expect(stats).toContain("16.7%");
  });
});
