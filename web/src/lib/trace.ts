// Turns a trace's captured items into a span tree for the waterfall.
import type { CapturedItem } from "./types";

export interface SpanRow {
  r: CapturedItem;
  id: string; // the span id, with "#1" for a second span of the same id
  parent: string; // the row id of the parent, empty for a root
  depth: number;
  start: number; // ms since the trace's first span
  dur: number; // ms
  logs: number[]; // log times, ms since the trace's first span
}

export interface Trace {
  rows: SpanRow[];
  logs: CapturedItem[];
  metrics: CapturedItem[];
  total: number; // ms from the first start to the last end
  services: string[];
  errors: number;
}

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function ms(t: unknown): number {
  return Date.parse(str(t));
}

// SpanNode is a span with the row ids of itself and of its parent.
interface SpanNode {
  s: CapturedItem;
  id: string;
  parent: string;
}

const isCaller = (s: CapturedItem): boolean =>
  ["client", "producer"].includes(s.type.toLowerCase());

// nodesOf gives each span its row id: the span id. The client and the server
// span of one call can share a span id (Zipkin): the second is a child of the
// first, has an id of its own, and is the parent of the spans below. The same
// span two times is one row.
function nodesOf(spans: CapturedItem[]): SpanNode[] {
  const byId = new Map<string, CapturedItem[]>();
  for (const s of spans) {
    const id = str(s.item.span_id);
    const same = byId.get(id) ?? [];
    if (!same.some((x) => x.type === s.type)) {
      byId.set(id, [...same, s]);
    }
  }
  const rowId = (id: string, i: number): string => (i ? `${id}#${String(i)}` : id);
  return [...byId].flatMap(([id, same]) =>
    same
      .sort((a, b) => Number(isCaller(b)) - Number(isCaller(a)))
      .map((s, i) => {
        const up = str(s.item.parent_span_id);
        const last = (byId.get(up)?.length ?? 0) - 1;
        const parent = last < 0 ? "" : rowId(up, last);
        return { s, id: rowId(id, i), parent: i ? rowId(id, i - 1) : parent };
      }),
  );
}

// treeOrder puts the nodes depth-first under their parents, children by start
// time. A span whose parent is not captured is a root. Spans that are their
// own ancestors have no root: the first of them becomes one.
function treeOrder(nodes: SpanNode[]): (SpanNode & { depth: number })[] {
  const sorted = [...nodes].sort((a, b) => ms(a.s.item.start_time) - ms(b.s.item.start_time));
  const children = new Map<string, SpanNode[]>();
  for (const n of sorted) {
    children.set(n.parent, [...(children.get(n.parent) ?? []), n]);
  }
  const out: (SpanNode & { depth: number })[] = [];
  const seen = new Set<string>();
  const walk = (n: SpanNode, depth: number): void => {
    if (seen.has(n.id)) {
      return;
    }
    seen.add(n.id);
    out.push({ ...n, depth });
    for (const c of children.get(n.id) ?? []) {
      walk(c, depth + 1);
    }
  };
  for (const n of [...(children.get("") ?? []), ...sorted]) {
    walk(n, 0);
  }
  return out;
}

// buildTrace makes the rows of the waterfall, in tree order.
export function buildTrace(items: CapturedItem[]): Trace {
  const spans = items.filter((r) => r.signal === "traces" && !Number.isNaN(ms(r.item.start_time)));
  const logs = items.filter((r) => r.signal === "logs");
  const metrics = items.filter((r) => r.signal === "metrics");
  const t0 = Math.min(...spans.map((s) => ms(s.item.start_time)));
  const rows = treeOrder(nodesOf(spans)).map(({ s, id, parent, depth }): SpanRow => {
    const start = ms(s.item.start_time) - t0;
    return {
      r: s,
      id,
      parent,
      depth,
      start,
      dur: Math.max(ms(s.item.end_time) - t0 - start, 0),
      logs: logs
        .filter((l) => str(l.item.span_id) === str(s.item.span_id))
        .map((l) => ms(l.item.time) - t0),
    };
  });
  const total = Math.max(1, ...rows.map((r) => r.start + r.dur));
  const services = [...new Set(items.map((r) => r.service ?? "").filter(Boolean))].sort();
  return { rows, logs, metrics, total, services, errors: rows.filter((r) => r.r.error).length };
}

const KEEP = 3000;

// mergeItems adds the items of a new poll to the items seen before, so the
// trace stays on the screen when the live tail drops its items.
export function mergeItems(prev: CapturedItem[], next: CapturedItem[]): CapturedItem[] {
  const key = (r: CapturedItem): string => `${r.signal}|${String(r.seq)}|${r.captured}`;
  const seen = new Set(next.map(key));
  return [...next, ...prev.filter((r) => !seen.has(key(r)))].slice(0, KEEP);
}

export interface ServiceNode {
  name: string;
  spans: number;
  errors: number;
  layer: number; // the fewest service hops from a root span
}

export interface ServiceEdge {
  from: string;
  to: string;
  calls: number; // child spans in "to" with a parent span in "from"
  errors: number;
  dur: number; // the sum of the durations of those child spans, ms
}

export interface ServiceGraph {
  nodes: ServiceNode[];
  edges: ServiceEdge[];
}

function svcOf(r: SpanRow): string {
  const s = r.r.service ?? "";
  return s === "" ? "(no service)" : s;
}

// serviceGraph makes the service map of one trace: a node per service and
// an edge where a span of one service has a parent span in another service.
// The rows must come from buildTrace, so a parent comes before its children.
export function serviceGraph(rows: SpanRow[]): ServiceGraph {
  const byId = new Map(rows.map((r) => [r.id, r]));
  const hops = new Map<string, number>();
  const nodes = new Map<string, ServiceNode>();
  const edges = new Map<string, ServiceEdge>();
  for (const r of rows) {
    const svc = svcOf(r);
    const parent = byId.get(r.parent);
    const psvc = parent ? svcOf(parent) : "";
    const h = parent ? (hops.get(parent.id) ?? 0) + (psvc === svc ? 0 : 1) : 0;
    hops.set(r.id, h);
    const n = nodes.get(svc) ?? { name: svc, spans: 0, errors: 0, layer: h };
    n.spans++;
    n.errors += r.r.error ? 1 : 0;
    n.layer = Math.min(n.layer, h);
    nodes.set(svc, n);
    if (parent && psvc !== svc) {
      const k = psvc + "\u0000" + svc;
      const e = edges.get(k) ?? { from: psvc, to: svc, calls: 0, errors: 0, dur: 0 };
      e.calls++;
      e.errors += r.r.error ? 1 : 0;
      e.dur += r.dur;
      edges.set(k, e);
    }
  }
  return { nodes: [...nodes.values()], edges: [...edges.values()] };
}
