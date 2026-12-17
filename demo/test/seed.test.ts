import { describe, expect, it } from "vitest";
import { SEED_LOADS } from "../src/seed";

describe("SEED_LOADS", () => {
  it("has one long run per signal", () => {
    expect(SEED_LOADS.map((l) => l.signal).sort()).toEqual(["logs", "metrics", "traces"]);
    for (const l of SEED_LOADS) {
      expect(l.duration_s).toBeGreaterThanOrEqual(3600);
      expect(l.route).toBe("proxy");
    }
  });

  it("sends OTLP/JSON with the top-level list of its signal", () => {
    const key = { traces: "resourceSpans", metrics: "resourceMetrics", logs: "resourceLogs" };
    for (const l of SEED_LOADS) {
      const body = JSON.parse(l.otlp) as Record<string, unknown[]>;
      expect(body[key[l.signal]]?.length).toBeGreaterThan(0);
    }
  });

  it("has an error span and an error log", () => {
    const traces = SEED_LOADS.find((l) => l.signal === "traces")!.otlp;
    expect(traces).toContain('"code":2');
    expect(SEED_LOADS.find((l) => l.signal === "logs")!.otlp).toContain('"severityText":"ERROR"');
  });
});
