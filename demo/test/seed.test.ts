import { describe, expect, it } from "vitest";
import { SEED_LOADS } from "../src/seed";

describe("SEED_LOADS", () => {
  it("has one long run per signal", () => {
    expect(SEED_LOADS.map((l) => l.signal).sort()).toEqual(["logs", "metrics", "profiles", "traces"]);
    for (const l of SEED_LOADS) {
      expect(l.duration_s).toBeGreaterThanOrEqual(3600);
      expect(l.route).toBe("proxy");
    }
  });

  it("sends OTLP/JSON with the top-level list of its signal", () => {
    const key = {
      traces: "resourceSpans",
      metrics: "resourceMetrics",
      logs: "resourceLogs",
      profiles: "resourceProfiles",
    };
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

  it("has profiles whose stacks point into the dictionary", () => {
    const body = JSON.parse(SEED_LOADS.find((l) => l.signal === "profiles")!.otlp) as {
      dictionary: { stackTable: { locationIndices?: number[] }[]; locationTable: unknown[] };
    };
    const n = body.dictionary.locationTable.length;
    for (const s of body.dictionary.stackTable) {
      for (const i of s.locationIndices ?? []) {
        expect(i).toBeGreaterThan(0);
        expect(i).toBeLessThan(n);
      }
    }
  });
});
