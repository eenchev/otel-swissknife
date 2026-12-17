import { buildTrace, mergeItems } from "./trace";
import type { CapturedItem } from "./types";

function span(id: string, parent: string, startMs: number, durMs: number): CapturedItem {
  const t = (ms: number): string => new Date(Date.UTC(2026, 0, 1) + ms).toISOString();
  return {
    seq: startMs,
    signal: "traces",
    captured: t(0),
    service: "svc",
    name: "span " + id,
    type: "server",
    item: {
      span_id: id,
      parent_span_id: parent,
      start_time: t(startMs),
      end_time: t(startMs + durMs),
    },
    resource: {},
    scope: {},
  };
}

describe("buildTrace", () => {
  it("nests children under parents, by start time", () => {
    const log: CapturedItem = {
      ...span("x", "", 0, 0),
      signal: "logs",
      item: { span_id: "b", time: new Date(Date.UTC(2026, 0, 1) + 30).toISOString() },
    };
    const t = buildTrace([
      span("c", "a", 50, 10),
      span("a", "", 0, 100),
      span("b", "a", 20, 20),
      span("d", "missing", 5, 5),
      log,
    ]);
    expect(t.rows.map((r) => [r.id, r.depth])).toEqual([
      ["a", 0],
      ["b", 1],
      ["c", 1],
      ["d", 0],
    ]);
    expect(t.total).toBe(100);
    expect(t.rows[1]?.logs).toEqual([30]);
    expect(t.logs).toHaveLength(1);
  });
  it("merges the items of polls", () => {
    const a = { seq: 1, signal: "traces", captured: "t1" } as CapturedItem;
    const b = { seq: 2, signal: "traces", captured: "t2" } as CapturedItem;
    const b2 = { ...b, name: "new" };
    expect(mergeItems([a, b], [b2])).toEqual([b2, a]);
    expect(mergeItems([], [])).toEqual([]);
  });
});
