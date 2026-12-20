import { afterEach } from "vitest";

import type { SignalDetail } from "./types";
import {
  chartRange,
  horizonOf,
  LIVE,
  perSecond,
  rangeLabel,
  setChartRange,
  withHistory,
  type HistoryAnswer,
} from "./statsRange";

afterEach(() => {
  localStorage.clear();
});

const point = {
  t: 60,
  requests: 60,
  items: 120,
  bytes: 600,
  errors: 6,
  rejected: 0,
  failed: 3,
  samples: 30,
};

describe("statsRange", () => {
  it("keeps the chosen range, and the live 5 minutes by default", () => {
    expect(chartRange()).toBe(LIVE);
    setChartRange("7d");
    expect(chartRange()).toBe("7d");
    setChartRange(LIVE);
    expect(localStorage.getItem("osk-range")).toBeNull();
    localStorage.setItem("osk-range", "2y");
    expect(chartRange()).toBe(LIVE);
  });

  it("names the range for a title", () => {
    expect(rangeLabel("24h")).toBe("last 24 hours");
    expect(rangeLabel("nope")).toBe("last 5 minutes");
  });

  it("turns step totals into per-second averages", () => {
    const p = perSecond(point, 60);
    expect([p.requests, p.items, p.bytes, p.errors, p.failed, p.samples]).toEqual([
      1, 2, 10, 0.1, 0.05, 0.5,
    ]);
    expect(perSecond(point, 1)).toBe(point);
    expect(perSecond({ ...point, samples: undefined }, 60).samples).toBeUndefined();
  });

  it("puts the history into the live detail, and keeps the live numbers", () => {
    const d = {
      items: 5,
      items_per_sec: 3,
      history: [],
      top_names: [],
      top_services: [],
    } as unknown as SignalDetail;
    const h = {
      step_seconds: 60,
      points: [point],
      totals: { items: 120, events: null, destinations: null, latency_p95_ms: 12 },
      top: { service: [{ key: "a", count: 3 }] },
    } as unknown as HistoryAnswer;
    const out = withHistory(d, h);
    expect(out.items_per_sec).toBe(3);
    expect(out.history[0]?.items).toBe(2);
    expect(out.top_services).toEqual([{ key: "a", count: 3 }]);
    expect(out.top_names).toEqual([]);
    expect(out.range_items).toBe(120);
    expect(out.latency_p95_ms).toBe(12);
    expect(out.events).toEqual([]);
    expect(withHistory(d, { ...h, points: null, top: null }).history).toEqual([]);
  });

  it("reads the raw horizon", () => {
    expect(horizonOf("1970-01-01T00:01:00Z")).toBe(60);
    expect(horizonOf(undefined)).toBeUndefined();
    expect(horizonOf("x")).toBeUndefined();
  });
});
