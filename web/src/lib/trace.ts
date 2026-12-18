// Turns a trace's captured items into a span tree for the waterfall.
import type { CapturedItem } from "./types";

export interface SpanRow {
  r: CapturedItem;
  id: string;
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

// buildTrace orders spans depth-first under their parents (children by
// start time); spans whose parent is not captured are roots.
export function buildTrace(items: CapturedItem[]): Trace {
  const spans = items.filter((r) => r.signal === "traces" && !Number.isNaN(ms(r.item.start_time)));
  const logs = items.filter((r) => r.signal === "logs");
  const metrics = items.filter((r) => r.signal === "metrics");
  const t0 = Math.min(...spans.map((s) => ms(s.item.start_time)));
  const ids = new Set(spans.map((s) => str(s.item.span_id)));
  const children = new Map<string, CapturedItem[]>();
  for (const s of spans) {
    const parent = str(s.item.parent_span_id);
    const key = ids.has(parent) ? parent : "";
    children.set(key, [...(children.get(key) ?? []), s]);
  }
  const rows: SpanRow[] = [];
  const seen = new Set<string>();
  const walk = (parent: string, depth: number): void => {
    const list = [...(children.get(parent) ?? [])].sort(
      (a, b) => ms(a.item.start_time) - ms(b.item.start_time),
    );
    for (const s of list) {
      const id = str(s.item.span_id);
      if (seen.has(id)) {
        continue; // a cycle or a duplicate id
      }
      seen.add(id);
      const start = ms(s.item.start_time) - t0;
      rows.push({
        r: s,
        id,
        depth,
        start,
        dur: Math.max(ms(s.item.end_time) - t0 - start, 0),
        logs: logs.filter((l) => str(l.item.span_id) === id).map((l) => ms(l.item.time) - t0),
      });
      walk(id, depth + 1);
    }
  };
  walk("", 0);
  const total = Math.max(1, ...rows.map((r) => r.start + r.dur));
  const services = [...new Set(items.map((r) => r.service ?? "").filter(Boolean))].sort();
  return { rows, logs, metrics, total, services, errors: spans.filter((s) => s.error).length };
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
    const parent = byId.get(str(r.r.item.parent_span_id));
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
