import { render } from "preact";
import { describe, expect, it } from "vitest";

import type { DestStatus, Histogram } from "../lib/types";
import { DestHistTable } from "./destHist";

const h = (n: number): Histogram => ({
  bounds: [1, 2],
  counts: [n, 0, 1],
  count: n + 1,
  sum: 3,
  p50: 0.5,
  p95: 1.5,
  p99: 2,
});

describe("DestHistTable", () => {
  it("renders only destinations with histograms", () => {
    const base = { config: { name: "a", protocol: "grpc" }, health: "ok" } as unknown as DestStatus;
    const el = document.createElement("div");
    render(<DestHistTable dests={[base]} />, el);
    expect(el.innerHTML).toBe("");
    const d = {
      ...base,
      histograms: { latency_seconds: h(3), payload_bytes: h(1), batch_items: h(0) },
    };
    render(<DestHistTable dests={[d]} />, el);
    expect(el.querySelectorAll("tbody tr")).toHaveLength(3);
    expect(el.textContent).toContain("500");
    expect(el.querySelectorAll(".bars i")).toHaveLength(9);
  });
});
