import { buildTrace, mergeItems, serviceGraph } from "./trace";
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
  it("shows spans that are their own ancestors", () => {
    const t = buildTrace([span("a", "b", 0, 10), span("b", "a", 1, 5), span("c", "c", 2, 1)]);
    expect(t.rows.map((r) => [r.id, r.depth])).toEqual([
      ["a", 0],
      ["b", 1],
      ["c", 0],
    ]);
  });
  it("shows the client and the server span of one shared id", () => {
    const as = (s: CapturedItem, type: string, service: string): CapturedItem => ({
      ...s,
      type,
      service,
      error: true,
    });
    const items = [
      as(span("s", "root", 2, 5), "SERVER", "api"),
      as(span("s", "root", 1, 9), "CLIENT", "web"),
      as(span("s", "root", 1, 9), "CLIENT", "web"),
      as(span("db", "s", 3, 1), "CLIENT", "api"),
    ];
    const t = buildTrace(items);
    expect(t.rows.map((r) => [r.id, r.r.service, r.depth])).toEqual([
      ["s", "web", 0],
      ["s#1", "api", 1],
      ["db", "api", 2],
    ]);
    expect(t.errors).toBe(3);
    expect(serviceGraph(t.rows).edges).toMatchObject([{ from: "web", to: "api", calls: 1 }]);
  });
  it("merges the items of polls", () => {
    const a = { seq: 1, signal: "traces", captured: "t1" } as CapturedItem;
    const b = { seq: 2, signal: "traces", captured: "t2" } as CapturedItem;
    const b2 = { ...b, name: "new" };
    expect(mergeItems([a, b], [b2])).toEqual([b2, a]);
    expect(mergeItems([], [])).toEqual([]);
  });
});

describe("serviceGraph", () => {
  // at is a span "id:parent:service:duration", with a "!" at the end for an error.
  const at = (spec: string): CapturedItem => {
    const [id = "", parent = "", svc = "", dur = "0"] = spec.replace("!", "").split(":");
    return { ...span(id, parent, 0, Number(dur)), service: svc, error: spec.endsWith("!") };
  };

  it("makes a node per service and an edge per cross-service call", () => {
    const items = [
      at("a::frontend:100"),
      at("b:a:checkout:80"),
      at("c:b:checkout:20"),
      at("d:b:payment:40!"),
      at("e:b:payment:20"),
      at("f::frontend:1"),
    ];
    const g = serviceGraph(buildTrace(items).rows);
    const node = (n: string) => g.nodes.find((x) => x.name === n);
    expect(node("frontend")).toMatchObject({ spans: 2, errors: 0, layer: 0 });
    expect(node("checkout")).toMatchObject({ spans: 2, layer: 1 });
    expect(node("payment")).toMatchObject({ spans: 2, errors: 1, layer: 2 });
    expect(g.edges).toHaveLength(2);
    expect(g.edges.find((e) => e.to === "payment")).toMatchObject({
      from: "checkout",
      calls: 2,
      errors: 1,
      dur: 60,
    });
  });

  it("names spans without a service and keeps the lowest layer of a service", () => {
    const items = [at("a:::10"), at("b:a:db:5"), at("c:a:api:5"), at("d:c:db:1")];
    const g = serviceGraph(buildTrace(items).rows);
    expect(g.nodes.map((n) => n.name).sort()).toEqual(["(no service)", "api", "db"]);
    expect(g.nodes.find((n) => n.name === "db")?.layer).toBe(1);
    expect(g.edges).toHaveLength(3);
  });

  it("is empty without spans", () => {
    expect(serviceGraph([])).toEqual({ nodes: [], edges: [] });
  });
});
