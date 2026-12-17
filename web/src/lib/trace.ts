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
