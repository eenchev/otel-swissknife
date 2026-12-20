import { fireEvent, render, screen } from "@testing-library/preact";

import {
  deliveryText,
  delta,
  destRows,
  type SimDestination,
  type SimReport,
  type SimResult,
} from "../lib/pipesim";
import { pick } from "../testPick";
import { PipelineSim } from "./pipelineSim";

const count = (items: number, requests = 1, traces = 0) => ({ items, requests, traces });

function dest(items: number): SimDestination {
  return {
    name: "main",
    primary: true,
    disabled: false,
    signals: ["traces"],
    routed: count(items),
    sent: count(items, 2),
    batching: true,
    backends: [{ endpoint: "a:4317", items, traces: 1 }],
    over_limit: 0,
    delivery: {
      answers: "capture",
      attempts: 6,
      retried: 2,
      failed: 0,
      queue_full: 0,
      max_queue: 3,
      max_delay_ms: 1250.5,
    },
    reasons: [],
  };
}

function report(items: number, reasons: { reason: string; items: number }[]): SimReport {
  return {
    stages: [
      { name: "input", in: count(10, 4, 2), out: count(10, 4, 2), reasons: [] },
      { name: "transforms", in: count(10, 4, 2), out: count(items, 3, 2), reasons },
      { name: "sampling", in: count(items), out: count(items), reasons: [] },
      { name: "routing", in: count(items), out: count(items), reasons: [] },
    ],
    destinations: [dest(items)],
    notes: [],
  };
}

const result: SimResult = {
  capture: "c1",
  items: 10,
  capped: false,
  current: report(10, []),
  draft: {
    ...report(7, [{ reason: 'filter "drop-health" removed', items: 3 }]),
    notes: ["no destinations"],
  },
};

describe("pipeline simulation", () => {
  it("sums up the delivery", () => {
    expect(deliveryText(undefined)).toBe("");
    expect(deliveryText(dest(1).delivery)).toBe(
      "6 attempts · 2 retried · queue up to 3 · max delay 1,250.5 ms · answers of the capture",
    );
    expect(
      deliveryText({
        answers: "none",
        attempts: 1,
        retried: 0,
        failed: 0,
        queue_full: 0,
        max_queue: 0,
        max_delay_ms: 0,
      }),
    ).toBe("1 attempt · no answers: all OK at once");
  });

  it("computes changes and pairs destinations", () => {
    expect(delta(7, 10)).toBe("-3");
    expect(delta(12, 10)).toBe("+2");
    expect(delta(0, 1680)).toBe("-1,680");
    expect(delta(1, 1)).toBe("±0");
    const r: SimResult = {
      ...result,
      current: {
        ...result.current,
        destinations: [...result.current.destinations, { ...dest(10), name: "old" }],
      },
    };
    expect(destRows(r).map((x) => [x.name, Boolean(x.cur), Boolean(x.draft)])).toEqual([
      ["main", true, true],
      ["old", true, false],
    ]);
  });

  it("loads the live draft, runs it and shows the stages", async () => {
    const bodies: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        if (url.includes("/simulate/draft")) {
          return Promise.resolve(new Response(JSON.stringify({ draft: "processors: []\n" })));
        }
        if (url.includes("/captures")) {
          return Promise.resolve(
            new Response(
              JSON.stringify({ captures: [{ id: "c1", name: "checkout", tail: false }] }),
            ),
          );
        }
        bodies.push(init?.body as string);
        return Promise.resolve(new Response(JSON.stringify(result)));
      }),
    );
    render(<PipelineSim />);
    expect(screen.getByText("Dry run: sends nothing")).toBeTruthy();
    await screen.findByText(/checkout ·/, { selector: ".select-sizer span" });
    pick(screen.getByLabelText("Capture"), "c1");
    // The capture picker and Run are in the Format row of the editor.
    expect(screen.getByText("Run simulation").closest(".code-tools")).not.toBeNull();
    fireEvent.click(screen.getByText("Run simulation"));
    await screen.findByText("Transforms and filters");
    expect(JSON.parse(bodies[0] ?? "")).toEqual({ capture: "c1", draft: "processors: []\n" });
    expect(screen.getAllByText("-3").length).toBe(4); // transforms, sampling, routing, main
    expect(screen.getByText('filter "drop-health" removed')).toBeTruthy();
    expect(screen.getByText("no destinations")).toBeTruthy();
    expect(screen.getByText(/No data was sent/)).toBeTruthy();
    expect(screen.getAllByText("a:4317").length).toBe(1);
  });

  it("shows an error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) => {
        if (url.includes("/simulate/draft") || url.includes("/captures")) {
          return Promise.resolve(new Response(JSON.stringify({ draft: "", captures: [] })));
        }
        return Promise.resolve(
          new Response(JSON.stringify({ error: "draft: bad" }), { status: 400 }),
        );
      }),
    );
    render(<PipelineSim />);
    fireEvent.click(screen.getByText("Run simulation"));
    await screen.findByText(/draft: bad/);
  });
});
