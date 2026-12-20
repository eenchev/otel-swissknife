import { fireEvent, render, screen } from "@testing-library/preact";

import type { DiffResult } from "../lib/diffTypes";
import { CaptureDiff, delta, plural, toWindow } from "./captureDiff";
import { pick } from "../testPick";

const result: DiffResult = {
  signal: "metrics",
  name_kind: "metric",
  a: { items: 3, names: 1, scopes: 1, keys: 2 },
  b: { items: 8, names: 2, scopes: 2, keys: 3 },
  truncated: true,
  names: [
    { name: "old_metric", change: "missing", count_a: 2, count_b: 0, series_a: 2 },
    {
      name: "requests",
      change: "changed",
      count_a: 3,
      count_b: 7,
      series_a: 3,
      series_b: 7,
      delta: 4,
      capped: true,
      missing_keys: ["route"],
      new_keys: ["user"],
    },
  ],
  attributes: [
    {
      level: "item",
      key: "pod",
      change: "changed",
      items_a: 3,
      items_b: 7,
      distinct_a: 3,
      distinct_b: 7,
      delta: 4,
      capped: true,
    },
    {
      level: "resource",
      key: "k8s.node",
      change: "new",
      items_a: 0,
      items_b: 8,
      distinct_a: 0,
      distinct_b: 1,
      delta: 1,
    },
  ],
  scopes: [],
};

const captures = {
  captures: [
    { id: "tail-metrics", name: "", tail: true },
    { id: "c1", name: "before", tail: false },
  ],
};

describe("CaptureDiff", () => {
  it("sends the two windows and shows the differences", async () => {
    const calls: { url: string; init?: RequestInit }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        calls.push({ url, init });
        const body = url.includes("/diff") ? result : captures;
        return Promise.resolve(new Response(JSON.stringify(body)));
      }),
    );
    render(<CaptureDiff signal="metrics" />);
    await screen.findAllByText(/^before ·/);
    pick(screen.getByLabelText("Capture A"), "c1");
    fireEvent.click(screen.getByRole("button", { name: "Time range B: Any time" }));
    fireEvent.click(screen.getByRole("button", { name: "Last hour" }));
    fireEvent.click(screen.getByText("Compare"));
    await screen.findByText("requests");
    expect(screen.getByText("missing: route · new: user")).toBeTruthy();
    expect(screen.getByText("k8s.node")).toBeTruthy();
    expect(screen.getByText("missing in B")).toBeTruthy();
    expect(screen.getByText("new in B")).toBeTruthy();
    expect(screen.getByText(/first 500 rows/)).toBeTruthy();
    expect(screen.getByText(/same scopes/)).toBeTruthy();
    const post = calls.find((c) => c.init?.method === "POST");
    const body = JSON.parse((post?.init?.body as string | undefined) ?? "{}") as {
      a: { capture: string };
      b: { capture: string; from?: string };
      signal: string;
    };
    expect(body.signal).toBe("metrics");
    expect(body.a.capture).toBe("c1");
    expect(body.b.capture).toBe("tail-metrics");
    expect(Math.abs(Date.now() - 3_600_000 - Date.parse(body.b.from ?? ""))).toBeLessThan(5_000);
  });

  it("shows an error and empty lists", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          url.includes("/diff")
            ? new Response(JSON.stringify({ error: "capture a has logs" }), { status: 400 })
            : new Response("x", { status: 500 }),
        ),
      ),
    );
    render(<CaptureDiff signal="logs" />);
    fireEvent.click(screen.getByText("Compare"));
    await screen.findByText(/capture a has logs/);
  });

  it("shows lists without differences", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          new Response(
            JSON.stringify(
              url.includes("/diff")
                ? { ...result, signal: "logs", name_kind: "severity", names: [], attributes: [] }
                : captures,
            ),
          ),
        ),
      ),
    );
    render(<CaptureDiff signal="logs" />);
    fireEvent.click(screen.getByText("Compare"));
    await screen.findByText(/same severities/);
    expect(screen.getByText(/attribute keys and their cardinality are the same/)).toBeTruthy();
  });
});

describe("helpers", () => {
  it("formats deltas and times", () => {
    expect(delta(undefined)).toBe("–");
    expect(delta(0)).toBe("–");
    expect(delta(3)).toBe("+3");
    expect(delta(-2)).toBe("-2");
    expect(plural("span name")).toBe("Span names");
    expect(plural("severity")).toBe("Severities");
    expect(toWindow({ capture: "c", from: "", to: "nonsense" })).toEqual({ capture: "c" });
    // To is the end of its second: the API window is [from, to).
    const w = toWindow({ capture: "c", from: "2026-12-17T10:00:00", to: "2026-12-17T10:00:05" });
    expect(Date.parse(w.to ?? "") - Date.parse(w.from ?? "")).toBe(5999);
  });
});
