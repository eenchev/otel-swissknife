import { fireEvent, render, screen } from "@testing-library/preact";
import { afterEach, beforeEach, vi } from "vitest";

import type { HistoryPoint, SignalDetail } from "../lib/types";
import { pick } from "../testPick";
import {
  RateChart,
  chartView,
  durFmt,
  failedPct,
  overlaysOf,
  peakOf,
  rateStats,
  singular,
} from "./signalChart";

const dialog = vi.hoisted(() => ({ yes: true, asked: [] as string[] }));
vi.mock("../components/dialog", () => ({
  askConfirm: (o: { title: string }) => {
    dialog.asked.push(o.title);
    return Promise.resolve(dialog.yes);
  },
  askText: () => Promise.resolve(null),
  tell: () => Promise.resolve(),
}));

const pt = (t: number, items: number, errors: number, failed: number): HistoryPoint => ({
  t,
  items,
  errors,
  failed,
  rejected: 0,
  requests: 0,
  bytes: 0,
});

// The views show the full chart in these tests; the strip has its own tests.
beforeEach(() => {
  localStorage.setItem("osk-chart", "open");
});
afterEach(() => {
  localStorage.removeItem("osk-chart");
});

describe("RateStrip", () => {
  const d = {
    item_noun: "spans",
    items_per_sec: 4,
    history: [pt(1, 4, 0, 0), pt(2, 8, 2, 0), pt(3, 0, 0, 0)],
    events: [],
  } as unknown as SignalDetail;

  it("is the default and opens the full chart, which can fold again", () => {
    localStorage.removeItem("osk-chart");
    const seen: boolean[] = [];
    const c = render(<RateChart signal="traces" d={d} onOpen={(o) => seen.push(o)} />).container;
    expect(c.querySelector(".rate-strip .strip-stats")?.textContent).toContain("peak/s8");
    expect(c.querySelector(".rate-chart")).toBeNull();
    fireEvent.click(screen.getByText("Chart"));
    expect(c.querySelector(".rate-chart")).not.toBeNull();
    expect(localStorage.getItem("osk-chart")).toBe("open");
    fireEvent.click(screen.getByText("Fold"));
    expect(c.querySelector(".rate-strip")).not.toBeNull();
    expect(localStorage.getItem("osk-chart")).toBeNull();
    expect(seen).toEqual([true, false]);
  });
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
    expect(stats).not.toContain("latency");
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
      dialog.yes = true;
      const fetch = vi.fn(() =>
        Promise.resolve(
          new Response(JSON.stringify({ error: "This is a recorded demo" }), { status: 403 }),
        ),
      );
      vi.stubGlobal("fetch", fetch);
      render(<RateChart signal="traces" d={d} />);
      fireEvent.click(screen.getByText("Reset"));
      const alert = await screen.findByRole("alert");
      expect(alert.textContent).toBe("Reset counters did not work: This is a recorded demo");
      expect(fetch).toHaveBeenCalledWith(
        "/api/v1/stats/traces/reset",
        expect.objectContaining({ method: "POST" }),
      );
    });

    it("sends nothing when the user cancels", () => {
      dialog.yes = false;
      const fetch = vi.fn();
      vi.stubGlobal("fetch", fetch);
      render(<RateChart signal="traces" d={d} />);
      fireEvent.click(screen.getByText("Reset"));
      expect(fetch).not.toHaveBeenCalled();
      expect(screen.queryByRole("alert")).toBeNull();
    });
  });
});

const full = (t: number, items: number, requests: number, bytes: number): HistoryPoint => ({
  t,
  items,
  requests,
  bytes,
  rejected: 0,
  errors: 0,
  failed: 0,
});

const detail = {
  item_noun: "spans",
  items_per_sec: 4,
  requests_per_sec: 2,
  bytes_per_sec: 2048,
  latency_p95_ms: 12.5,
  history: [full(1, 10, 2, 1000), full(2, 30, 4, 3000), full(3, 99, 9, 9)],
  events: [],
} as unknown as SignalDetail;

describe("chartView", () => {
  it("shows items with errors and drops on the items view and the other views", () => {
    expect(chartView("captures", "traces", detail).line).toBe("spans/s");
    expect(chartView("insights", "traces", detail).overlays.map((o) => o.name)).toEqual([
      "errors/s",
      "dropped/s",
    ]);
  });

  it("shows requests with the refused ones on the requests view", () => {
    const v = chartView("requests", "traces", detail);
    expect(v.line).toBe("requests/s");
    expect(v.value(full(1, 5, 3, 0))).toBe(3);
    expect(v.overlays.map((o) => o.value({ ...full(1, 0, 0, 0), rejected: 7 }))).toEqual([7]);
  });

  it("shows bytes on the breakdown view", () => {
    const v = chartView("breakdown", "traces", detail);
    expect(v.line).toBe("bytes/s");
    expect(v.fmt?.(2048)).toBe("2.0 KiB");
    expect(v.overlays).toEqual([]);
  });

  it("shows samples, not profiles, on the flame graph view", () => {
    const v = chartView("functions", "profiles", { ...detail, item_noun: "profiles" });
    expect(v.line).toBe("samples/s");
    expect(v.value({ ...full(1, 2, 1, 0), samples: 40 })).toBe(40);
    expect(v.value(full(1, 2, 1, 0))).toBe(0);
    expect(v.overlays).toEqual([]);
  });

  it("shows the span duration percentiles on the span metrics view", () => {
    const v = chartView("spanmetrics", "traces", detail);
    const p = { ...full(1, 2, 1, 0), duration_p50_ms: 3, duration_p95_ms: 8, duration_p99_ms: 20 };
    expect(v.line).toBe("p50");
    expect(v.value(p)).toBe(3);
    expect(v.overlays.map((o) => [o.name, o.value(p)])).toEqual([
      ["p95", 8],
      ["p99", 20],
    ]);
    expect(v.fmt?.(12.5)).toBe("13 ms");
    expect([0, 4.25, 1500].map(durFmt)).toEqual(["0", "4.3 ms", "1.5 s"]);
  });

  it("is not the insights chart on the span metrics and flame graph views", () => {
    const insights = chartView("insights", "traces", detail).line;
    expect(chartView("spanmetrics", "traces", detail).line).not.toBe(insights);
    expect(chartView("functions", "profiles", detail).line).not.toBe(
      chartView("insights", "profiles", detail).line,
    );
  });
});

describe("peakOf", () => {
  it("takes the highest complete second of the value", () => {
    expect(peakOf(detail.history, (p) => p.bytes)).toEqual({ peak: 3000, peakAt: 2 });
  });
});

describe("singular", () => {
  it("drops the plural s", () => {
    expect(singular("data points")).toBe("data point");
    expect(singular("profiles")).toBe("profile");
  });
});

describe("RateChart views", () => {
  const stats = (view: string, signal: "traces" | "profiles" = "traces"): string =>
    render(<RateChart signal={signal} d={detail} view={view} />).container.querySelector(".stats")
      ?.textContent ?? "";

  it("has the request numbers and the latency on the requests view", () => {
    const s = stats("requests");
    expect(s).toContain("requests/s now2");
    expect(s).toContain("spans/request6.67");
    expect(s).toContain("12.5 ms");
  });

  it("has the sizes on the breakdown view", () => {
    const s = stats("breakdown");
    expect(s).toContain("throughput now2.0 KiB/s");
    expect(s).toContain("size per span100 B");
    expect(s).toContain("size per request667 B");
  });

  it("has the samples of the window on the functions view", () => {
    const d = {
      ...detail,
      item_noun: "profiles",
      history: detail.history.map((p, i) => ({ ...p, samples: (i + 1) * 100 })),
    } as SignalDetail;
    const s =
      render(<RateChart signal="profiles" d={d} view="functions" />).container.querySelector(
        ".stats",
      )?.textContent ?? "";
    expect(s).toContain("samples/s now30");
    expect(s).toContain("peak/s200");
    expect(s).toContain("samples per profile7.5");
    expect(s).toContain("samples300");
  });

  it("has the window percentiles and the slowest second on the span metrics view", () => {
    const d = {
      ...detail,
      span_duration: { p50_ms: 4, p95_ms: 9, p99_ms: 31 },
      history: [
        { ...full(1, 1, 1, 0), duration_p99_ms: 50 },
        { ...full(2, 1, 1, 0), duration_p99_ms: 20 },
        full(3, 1, 1, 0),
      ],
    } as SignalDetail;
    const s =
      render(<RateChart signal="traces" d={d} view="spanmetrics" />).container.querySelector(
        ".stats",
      )?.textContent ?? "";
    expect(s).toContain("p504.0 ms");
    expect(s).toContain("p9931.0 ms");
    expect(s).toContain("slowest second50.0 ms");
  });

  it("names the view in the title", () => {
    const c = render(<RateChart signal="traces" d={detail} view="breakdown" />).container;
    expect(c.querySelector("h2")?.textContent).toBe("Throughput, last 5 minutes");
  });
});

describe("RateChart range", () => {
  const d = {
    item_noun: "spans",
    items_per_sec: 4,
    history: [pt(3600, 4, 0, 0), pt(7200, 8, 2, 0), pt(10800, 0, 0, 0)],
    events: [],
  } as unknown as SignalDetail;

  it("names the range, offers the ranges and shows a history error", () => {
    const seen: string[] = [];
    const range = {
      value: "24h",
      set: (r: string) => seen.push(r),
      step: 3600,
      horizon: 7200,
      err: "boom",
    };
    const c = render(<RateChart signal="traces" d={d} range={range} />).container;
    expect(c.querySelector("h2")?.textContent).toBe("Spans, last 24 hours");
    expect(screen.getByRole("alert").textContent).toBe("Stats history: boom");
    pick(screen.getByRole("combobox", { name: "Time range" }), "7d");
    expect(seen).toEqual(["7d"]);
  });

  it("has no range choice without a range", () => {
    const c = render(<RateChart signal="traces" d={d} />).container;
    expect(c.querySelector("h2")?.textContent).toBe("Spans, last 5 minutes");
    expect(screen.queryByRole("combobox", { name: "Time range" })).toBeNull();
  });
});
