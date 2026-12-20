import { render, screen } from "@testing-library/preact";
import { afterEach, vi } from "vitest";

import { SignalPage, tabOf } from "./signal";

describe("tabOf", () => {
  it("takes the tab of the URL when the signal has it", () => {
    expect(tabOf("metrics", "breakdown")).toBe("breakdown");
    expect(tabOf("traces", "insights")).toBe("insights");
    expect(tabOf("traces", "spanmetrics")).toBe("spanmetrics");
    expect(tabOf("logs", "spanmetrics")).toBe("captures");
    expect(tabOf("profiles", "functions")).toBe("functions");
    expect(tabOf("logs", "requests")).toBe("requests");
  });

  it("falls back to the captures", () => {
    expect(tabOf("logs", "sampling")).toBe("captures");
    expect(tabOf("metrics", "functions")).toBe("captures");
    expect(tabOf("traces", null)).toBe("captures");
  });
});

const DETAIL = {
  signal: "traces",
  item_noun: "spans",
  items: 9,
  items_per_sec: 1,
  requests_per_sec: 1,
  bytes_per_sec: 10,
  requests: 3,
  error_items: 0,
  rejected: 0,
  bytes: 90,
  by_transport: {},
  history: [],
  top_names: [{ key: "live-name", count: 9 }],
  top_services: [],
  types: [],
  events: [],
};

const HISTORY = {
  signal: "traces",
  step_seconds: 60,
  points: [{ t: 60, items: 120, requests: 60, bytes: 600, errors: 0, rejected: 0, failed: 0 }],
  totals: {
    items: 120,
    requests: 60,
    bytes: 600,
    errors: 0,
    rejected: 0,
    failed: 0,
    samples: 0,
    destinations: [],
    events: [],
  },
  top: { name: [{ key: "old-name", count: 100 }], service: [{ key: "checkout", count: 120 }] },
  raw_horizon: "2026-01-01T00:00:00Z",
};

describe("SignalPage range", () => {
  afterEach(() => {
    localStorage.clear();
    vi.unstubAllGlobals();
  });

  it("reads the stats history for a longer range: chart, totals and top lists", async () => {
    localStorage.setItem("osk-range", "24h");
    localStorage.setItem("osk-chart", "open");
    const seen: string[] = [];
    vi.stubGlobal("fetch", (url: string) => {
      seen.push(url);
      const body = url.includes("/history")
        ? HISTORY
        : url.includes("/attributes")
          ? { resource: [], item: [] }
          : DETAIL;
      return Promise.resolve(new Response(JSON.stringify(body)));
    });
    render(
      <SignalPage signal="traces" query={new URLSearchParams("tab=breakdown")} live={false} />,
    );
    expect(await screen.findByText("old-name")).toBeTruthy();
    expect(screen.getByText("checkout")).toBeTruthy();
    expect(screen.getByText("Throughput, last 24 hours")).toBeTruthy();
    expect(screen.getByText(/Names and services: last 24 hours/)).toBeTruthy();
    expect(seen.some((u) => u.includes("/stats/traces/history?range=24h"))).toBe(true);
  });
});
