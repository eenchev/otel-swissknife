import { render, screen } from "@testing-library/preact";

import type { CaptureInfo, DestStatus } from "../lib/types";
import { CaptureTable, DestTable, lastError } from "./tables";

function dest(err?: string): DestStatus {
  return {
    config: { name: "vendor", type: "blackhole", signals: ["traces"] },
    health: "ok",
    last_error: err,
    last_error_at: new Date().toISOString(),
    sent_requests: 1,
    sent_items: 2,
    failed_requests: 0,
    rejected_items: 0,
    dropped_requests: 0,
    retries: 0,
    queue_depth: 0,
    queue_capacity: 10,
    avg_latency_ms: 1,
  } as unknown as DestStatus;
}

describe("DestTable health", () => {
  it("puts the last error in the hover text, not in the row", () => {
    render(<DestTable dests={[dest("partial success: injected")]} />);
    expect(screen.queryByText(/partial success/)).toBeNull();
    const cell = screen.getByText("ok").closest("td");
    expect(cell?.getAttribute("title")).toMatch(/^partial success: injected · /);
  });

  it("has no hover text without an error", () => {
    expect(lastError(dest())).toBeUndefined();
  });
});

describe("DestTable name badges", () => {
  it("keeps the name and badges in one wrapping group", () => {
    const d = dest();
    d.config.primary = true;
    d.config.faults = { latency: "50ms" };
    render(<DestTable dests={[d]} />);
    const group = screen.getByText("vendor").closest(".name-badges");
    expect(group).not.toBeNull();
    expect(group?.textContent).toBe("vendorprimaryfaults");
  });
});

describe("CaptureTable", () => {
  it("puts the live tails of all signals in one row", () => {
    const tail = (signal: string): CaptureInfo =>
      ({
        id: "tail-" + signal,
        name: "Live tail",
        signal,
        tail: true,
        matched: 5,
        buffered: 5,
        capacity: 10,
        match: [],
        any: [],
      }) as unknown as CaptureInfo;
    const own = {
      ...tail("traces"),
      id: "c1",
      name: "errors",
      tail: false,
      match: [{ field: "status", op: "eq", value: "ERROR" }],
    } as CaptureInfo;
    render(<CaptureTable caps={[tail("traces"), tail("logs"), own]} />);
    expect(screen.getAllByText("Live tail")).toHaveLength(1);
    expect(screen.getByText("2 signals")).toBeTruthy();
    expect(screen.getByText("10/20").title).toBe("traces 5/10 · logs 5/10");
    expect(screen.getByText("errors")).toBeTruthy();
  });
});
