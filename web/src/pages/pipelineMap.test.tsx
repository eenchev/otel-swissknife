import { act, fireEvent, render, screen } from "@testing-library/preact";

import type { MapReport } from "../lib/pipemap";
import { HOLD_MS, keepIn } from "./mapDrag";
import { PipelineMap, slot } from "./pipelineMap";
import { pick } from "../testPick";

const report: MapReport = {
  overflow: 3,
  flows: [
    {
      signal: "traces",
      service: "checkout",
      sdk: "go",
      agent: "otelcol/0.110.0",
      peer: "10.0.0.5",
      transport: "grpc",
      items: 10,
      requests: 2,
      rate: 3.3,
      first_seen: new Date().toISOString(),
      last_seen: new Date().toISOString(),
      active: true,
    },
  ],
  destinations: [
    {
      name: "tempo",
      protocol: "grpc",
      signals: ["traces"],
      disabled: false,
      health: "failing",
      sent_items: 9,
      failed_items: 1,
      dropped_requests: 0,
    },
  ],
};

describe("slot", () => {
  it("centers one box and spreads more boxes over all rows", () => {
    expect(slot(0, 1, 3)).toBe(1);
    expect(slot(0, 1, 1)).toBe(0);
    expect([slot(0, 2, 3), slot(1, 2, 3)]).toEqual([0, 2]);
    expect([0, 1, 2].map((i) => slot(i, 3, 3))).toEqual([0, 1, 2]);
  });
});

describe("PipelineMap", () => {
  it("draws the map and the flows", async () => {
    const calls: { url: string; init?: RequestInit }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        calls.push({ url, init });
        return Promise.resolve(new Response(JSON.stringify(report)));
      }),
    );
    render(<PipelineMap live={false} />);
    await screen.findByRole("img", { name: "Pipeline map" });
    expect(screen.getAllByText("checkout").length).toBeGreaterThan(0);
    expect(screen.getByText("tempo")).toBeTruthy();
    expect(screen.getByText("3.30")).toBeTruthy();
    expect(screen.getByText(/3 items of flows not listed/)).toBeTruthy();
    // A click on a box shows only its flows; a second click shows all.
    fireEvent.click(screen.getByRole("button", { name: /^tempo \(failing\):/ }));
    expect(screen.getByText(/Only the flows through/)).toBeTruthy();
    expect(screen.getByText("3.30")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /^checkout:/ }));
    fireEvent.click(screen.getByRole("button", { name: /^checkout:/ }));
    expect(screen.getByText(/Click a box/)).toBeTruthy();
    // The signal alone, and a role without a value, change nothing.
    pick(screen.getByLabelText("Signal"), "traces");
    pick(screen.getByLabelText("Role"), "service");
    await new Promise((r) => setTimeout(r, 20));
    expect(calls.some((c) => c.url.includes("/map?signal=traces"))).toBe(false);
    pick(screen.getByLabelText("Filter value"), "checkout");
    await vi.waitFor(() => {
      expect(calls.some((c) => c.url.includes("/map?signal=traces"))).toBe(true);
    });
    fireEvent.click(screen.getByText("Clear"));
    await vi.waitFor(() => {
      expect(calls.some((c) => c.init?.method === "DELETE")).toBe(true);
    });
  });

  it("on a touch screen, moves a box only after a long press", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify(report)))),
    );
    render(<PipelineMap live={false} />);
    const svg = await screen.findByRole("img", { name: "Pipeline map" });
    const box = screen.getByRole("button", { name: /^checkout:/ });
    vi.useFakeTimers();
    try {
      // A swipe scrolls the page: the box stays.
      fireEvent.pointerDown(box, { clientX: 0, clientY: 0, pointerType: "touch" });
      fireEvent.pointerMove(svg, { clientX: 30, clientY: 20, pointerType: "touch" });
      await act(() => {
        vi.advanceTimersByTime(HOLD_MS + 50);
      });
      fireEvent.pointerMove(svg, { clientX: 60, clientY: 40, pointerType: "touch" });
      fireEvent.pointerUp(svg);
      expect(box.getAttribute("transform")).toBe("translate(0,0)");
      // A long press, then a move: the box follows the finger, and the page does not scroll.
      fireEvent.pointerDown(box, { clientX: 0, clientY: 0, pointerType: "touch" });
      await act(() => {
        vi.advanceTimersByTime(HOLD_MS + 50);
      });
      expect(svg.getAttribute("class")).toContain("dragging");
      const touch = new Event("touchmove", { cancelable: true });
      svg.dispatchEvent(touch);
      expect(touch.defaultPrevented).toBe(true);
      fireEvent.pointerMove(svg, { clientX: 30, clientY: 20, pointerType: "touch" });
      fireEvent.pointerUp(svg);
      expect(box.getAttribute("transform")).not.toBe("translate(0,0)");
    } finally {
      vi.useRealTimers();
    }
  });

  it("drags a box without selecting it, and filters by a column", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify(report)))),
    );
    render(<PipelineMap live={false} />);
    const svg = await screen.findByRole("img", { name: "Pipeline map" });
    const box = screen.getByRole("button", { name: /^checkout:/ });
    fireEvent.pointerDown(box, { clientX: 0, clientY: 0 });
    fireEvent.pointerMove(svg, { clientX: 30, clientY: 20 });
    fireEvent.pointerUp(svg);
    fireEvent.click(box);
    expect(box.getAttribute("transform")).not.toBe("translate(0,0)");
    expect(screen.getByText(/Click a box/)).toBeTruthy();
    const value = screen.getByLabelText<HTMLButtonElement>("Filter value");
    expect(value.disabled).toBe(true);
    expect(value.textContent).toContain("value");
    expect(screen.getByRole("group", { name: /then its value/ }).className).toBe("filter-pair");
    pick(screen.getByLabelText("Role"), "receiver");
    expect(screen.getByRole("group", { name: /then its value/ }).className).toBe("filter-pair set");
    fireEvent.click(value);
    expect(screen.getByRole("option", { name: "any receiver" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "grpc" })).toBeTruthy();
    fireEvent.click(value);
    pick(screen.getByLabelText("Filter value"), "grpc");
    expect(screen.getByText("3.30")).toBeTruthy();
  });

  it("shows the empty state", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ ...report, flows: [] })))),
    );
    render(<PipelineMap live={false} />);
    await screen.findByText(/No data yet/);
  });

  it("shows the top 5 flows, and all on request", async () => {
    const f0 = report.flows[0];
    if (!f0) {
      throw new Error("no flow");
    }
    const flows = Array.from({ length: 7 }, (_, i) => ({ ...f0, service: "svc" + String(i) }));
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response(JSON.stringify({ ...report, flows })))),
    );
    render(<PipelineMap live={false} />);
    await screen.findByText("Show all 7 flows");
    expect(screen.queryAllByRole("cell", { name: "svc6" })).toHaveLength(0);
    fireEvent.click(screen.getByText("Show all 7 flows"));
    expect(screen.getByRole("cell", { name: "svc6" })).toBeTruthy();
    fireEvent.click(screen.getByText("Show the top 5"));
    expect(screen.queryAllByRole("cell", { name: "svc6" })).toHaveLength(0);
  });
});

describe("keepIn", () => {
  it("keeps a moved box inside the map", () => {
    expect(keepIn([0, 24], [-50, -100], 200, [190, 34])).toEqual([0, -24]);
    expect(keepIn([810, 24], [100, 500], 200, [190, 34])).toEqual([0, 142]);
    expect(keepIn([270, 68], [10, -5], 200, [190, 34])).toEqual([10, -5]);
    expect(keepIn(undefined, [5, 5], 200, [190, 34])).toEqual([5, 5]);
  });
});
