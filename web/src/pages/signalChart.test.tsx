import { fireEvent, render, screen } from "@testing-library/preact";
import { afterEach, vi } from "vitest";

import type { HistoryPoint, SignalDetail } from "../lib/types";
import { RateChart, failedPct, overlaysOf, rateStats } from "./signalChart";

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

  it("has no error share for signals with no error items", () => {
    expect(rateStats("metrics", hist).errorPct).toBeNull();
  });

  it("has no peak time and no share with no traffic", () => {
    expect(rateStats("logs", [pt(1, 0, 0, 0)])).toEqual({ peak: 0, peakAt: null, errorPct: null });
  });
});

describe("failedPct", () => {
  it("is the failed share of all sends, never over 100%", () => {
    const both = [
      { name: "a", items: 10, failed: 10 },
      { name: "b", items: 10, failed: 10 },
    ];
    expect(failedPct(both)).toBe(100);
    expect(
      failedPct([
        { name: "a", items: 10, failed: 1 },
        { name: "b", items: 30, failed: 3 },
      ]),
    ).toBe(10);
    expect(failedPct([{ name: "a", items: 2, failed: 5 }])).toBe(100);
    expect(failedPct([])).toBeNull();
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
    expect(stats).toContain("nothing sent");
  });

  it("shows the failed % in total and for each destination", () => {
    const d = {
      item_noun: "data points",
      items_per_sec: 1,
      history: [pt(1, 4, 0, 0), pt(2, 0, 0, 0)],
      events: [],
      destinations: [
        { name: "backend", items: 100, failed: 0 },
        { name: "vendor", items: 100, failed: 50 },
      ],
    } as unknown as SignalDetail;
    const c = render(<RateChart signal="metrics" d={d} />).container;
    const stats = c.querySelector(".stats")?.textContent ?? "";
    expect(stats).not.toContain("error %");
    expect(stats).toContain("failed %25%");
    const rows = [...c.querySelectorAll(".dest-failed li")].map((li) => li.textContent);
    expect(rows).toEqual(["backend0%", "vendor50%"]);
  });

  describe("Reset counters", () => {
    const d = {
      item_noun: "spans",
      items_per_sec: 0,
      history: [],
      events: [],
    } as unknown as SignalDetail;
    afterEach(() => {
      vi.unstubAllGlobals();
    });

    it("tells when the reset does not work, for example in the demo", async () => {
      vi.stubGlobal("confirm", () => true);
      const fetch = vi.fn(() =>
        Promise.resolve(
          new Response(JSON.stringify({ error: "This is a recorded demo" }), { status: 403 }),
        ),
      );
      vi.stubGlobal("fetch", fetch);
      render(<RateChart signal="traces" d={d} />);
      fireEvent.click(screen.getByText("Reset counters"));
      const alert = await screen.findByRole("alert");
      expect(alert.textContent).toBe("Reset counters did not work: This is a recorded demo");
      expect(fetch).toHaveBeenCalledWith(
        "/api/v1/stats/traces/reset",
        expect.objectContaining({ method: "POST" }),
      );
    });

    it("sends nothing when the user cancels", () => {
      vi.stubGlobal("confirm", () => false);
      const fetch = vi.fn();
      vi.stubGlobal("fetch", fetch);
      render(<RateChart signal="traces" d={d} />);
      fireEvent.click(screen.getByText("Reset counters"));
      expect(fetch).not.toHaveBeenCalled();
      expect(screen.queryByRole("alert")).toBeNull();
    });
  });
});
