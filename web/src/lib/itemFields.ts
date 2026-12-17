// itemFields orders and formats the fields of a captured item for the
// detail panel: the important fields first, units on durations, the span
// status in words, and no empty or zero counters.
import { show } from "./format";

const ORDER = [
  // spans
  "name",
  "kind",
  "status",
  "duration_ms",
  "start_time",
  "end_time",
  // data points
  "metric",
  "type",
  "unit",
  "value",
  "count",
  "sum",
  "min",
  "max",
  "temporality",
  "monotonic",
  "time",
  // logs
  "severity_text",
  "severity_number",
  "severity_class",
  "event_name",
  "body",
  "observed_time",
  // ids last
  "trace_id",
  "span_id",
  "parent_span_id",
];

// Hidden when 0: they only matter when the sender dropped something.
const ZERO_HIDDEN = new Set(["dropped_attributes_count", "flags", "zero_count"]);

export interface Field {
  key: string;
  text: string;
  bad?: boolean; // an error status
}

function empty(v: unknown): boolean {
  return (
    v === "" ||
    v === null ||
    v === undefined ||
    (Array.isArray(v) && v.length === 0) ||
    (typeof v === "object" && !Array.isArray(v) && Object.keys(v).length === 0)
  );
}

function status(v: unknown): Field | null {
  if (!v || typeof v !== "object") {
    return null;
  }
  const s = v as { code?: string; message?: string };
  const code = s.code ?? "UNSET";
  return { key: "status", text: s.message ? `${code}: ${s.message}` : code, bad: code === "ERROR" };
}

function rank(k: string): number {
  const i = ORDER.indexOf(k);
  return i < 0 ? ORDER.length : i;
}

export function itemFields(item: Record<string, unknown>): Field[] {
  const out: Field[] = [];
  const keys = Object.keys(item).sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
  for (const k of keys) {
    const v = item[k];
    if (empty(v) || (ZERO_HIDDEN.has(k) && v === 0)) {
      continue;
    }
    if (k === "status") {
      const s = status(v);
      if (s) {
        out.push(s);
      }
    } else if (k === "duration_ms" && typeof v === "number") {
      out.push({
        key: "duration",
        text: `${v.toLocaleString("en-US", { maximumFractionDigits: 3 })} ms`,
      });
    } else {
      out.push({ key: k, text: show(v) });
    }
  }
  return out;
}
