import { describe, expect, it } from "vitest";
import { LINKED, LINKED_AT_S, SEED_LOADS, WAVE_STEP_S, linked, otlpRequests, waveLoads, waveRate } from "../src/seed";

describe("SEED_LOADS", () => {
  it("has one short run per signal, which stops before the linked runs", () => {
    expect(SEED_LOADS.map((l) => l.signal).sort()).toEqual(["logs", "metrics", "profiles", "traces"]);
    for (const l of [...SEED_LOADS, ...linked(0)]) {
      expect(l.duration_s).toBeLessThan(
        l.signal && linked(0).some((x) => x.otlp === l.otlp) ? WAVE_STEP_S - LINKED_AT_S : LINKED_AT_S,
      );
    }
    for (const l of SEED_LOADS) {
      expect(l.duration_s).toBeLessThan(WAVE_STEP_S);
      expect(l.route).toBe("proxy");
    }
  });

  it("changes the rates in waves with bursts, and repeats each loop", () => {
    const steps = Array.from({ length: 30 }, (_, i) => i);
    for (const signal of ["traces", "logs", "metrics", "profiles"]) {
      const rates = steps.map((s) => waveLoads(s).find((l) => l.signal === signal)!.rate);
      expect(Math.min(...rates)).toBeGreaterThan(0);
      expect(Math.max(...rates)).toBeGreaterThan(2 * Math.min(...rates));
    }
    expect(waveRate(4, 0, 30)).toBe(waveRate(4, 0, 0));
    expect(waveRate(4, 0, 0)).toBeGreaterThan(waveRate(4, 0, 1));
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
    expect(SEED_LOADS.filter((l) => l.signal === "logs").every((l) => l.otlp.includes('"severityText":"ERROR"'))).toBe(
      true,
    );
  });

  it("has data for each detector of Insights", () => {
    const traces = SEED_LOADS.find((l) => l.signal === "traces")!.otlp;
    expect(traces).toContain('"key":"http.method"'); // an old semantic-convention name
    expect(traces).toContain("@example.com"); // PII
    expect(traces).toMatch(/"key":"db.query.text","value":\{"stringValue":"[^"]{257,}"/); // over the limit
    const body = JSON.parse(SEED_LOADS.find((l) => l.signal === "logs")!.otlp) as {
      resourceLogs: { scopeLogs: { logRecords: { timeUnixNano: string }[] }[] }[];
    };
    const records = body.resourceLogs.map((r) => r.scopeLogs[0]!.logRecords[0]!);
    const texts = records.map((r) => JSON.stringify(r));
    expect(new Set(texts).size).toBeLessThan(texts.length); // a duplicate
    const times = records.map((r) => BigInt(r.timeUnixNano));
    const newest = times.reduce((a, b) => (a > b ? a : b));
    expect(times.some((t) => newest - t > 5n * 60n * 1_000_000_000n)).toBe(true); // over max_delay
    expect(texts.join()).not.toContain("traceId"); // logs with no trace
    expect(linked(0)[1]!.otlp).toContain("4111 1111 1111 1111"); // a test card number
  });

  it("links each trace and its logs with new ids and times of the last step", () => {
    const now = Date.parse("2026-12-20T20:00:00Z");
    const [t, l] = linked(now).map(
      (x) => JSON.parse(x.otlp) as Record<string, { scopeSpans?: unknown; scopeLogs?: unknown }[]>,
    );
    const text = (o: unknown) => JSON.stringify(o);
    const tid = (s: string) => new Set([...s.matchAll(/"traceId":"([0-9a-f]{32})"/g)].map((m) => m[1]));
    const traceIds = tid(text(t));
    expect(traceIds.size).toBe(LINKED);
    expect(tid(text(l))).toEqual(traceIds);
    expect(text(t)).not.toContain("5b8efff798038103d269b633813fc60c");
    const spans = new Set([...text(t).matchAll(/"spanId":"([0-9a-f]{16})"/g)].map((m) => m[1]));
    for (const m of text(l).matchAll(/"spanId":"([0-9a-f]{16})"/g)) {
      expect(spans.has(m[1])).toBe(true);
    }
    const times = [...(text(t) + text(l)).matchAll(/"(\d{19})"/g)].map((m) => Number(BigInt(m[1]!) / 1_000_000n) - now);
    expect(Math.min(...times)).toBeGreaterThanOrEqual(-WAVE_STEP_S * 1000);
    expect(Math.max(...times)).toBeLessThan(1000);
    expect(linked(now)[0]!.otlp).not.toBe(linked(now)[0]!.otlp); // new ids each time
    for (const x of linked(now)) {
      expect(x.rate * x.duration_s).toBeLessThan(1); // one request
      expect(x.edits).toEqual({ new_ids: false, shift_to_now: false });
    }
  });

  it("gives a run as OTLP requests with new ids and times", () => {
    const start = Date.parse("2026-12-22T12:00:00Z");
    const run = SEED_LOADS.find((l) => l.signal === "traces")!;
    const reqs = otlpRequests({ ...run, rate: 4, duration_s: 1.5 }, start);
    expect(reqs.map((r) => r.at)).toEqual([0, 250, 500, 750, 1000, 1250]);
    expect(new Set(reqs.map((r) => r.path))).toEqual(new Set(["/v1/traces"]));
    const ids = reqs.map((r) => /"traceId":"([0-9a-f]{32})"/.exec(r.body)?.[1]);
    expect(new Set(ids).size).toBe(6);
    for (const r of reqs) {
      const times = [...r.body.matchAll(/"(\d{19})"/g)].map((m) => Number(BigInt(m[1]!) / 1_000_000n));
      expect(Math.max(...times)).toBe(start + r.at); // no time in the future
    }
    const [once] = linked(start);
    expect(otlpRequests(once!, start)).toEqual([{ path: "/v1/traces", body: once!.otlp, at: 0 }]);
    const paths = SEED_LOADS.map((l) => otlpRequests(l, start)[0]!.path);
    expect(paths.sort()).toEqual(["/v1/logs", "/v1/metrics", "/v1/traces", "/v1development/profiles"]);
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
