// The columns of the item list for each signal, and the backend answer.
import { fmtNum, show } from "../lib/format";
import type { Attrs, ItemRow, Signal } from "../lib/types";

export type Column = readonly [string, (r: ItemRow) => string];

function metricValue(it: Attrs): string {
  if (typeof it.value === "number") {
    return fmtNum(it.value, 2);
  }
  if (typeof it.count === "number") {
    const sum = typeof it.sum === "number" ? " · sum " + fmtNum(it.sum, 2) : "";
    return `count ${fmtNum(it.count)}${sum}`;
  }
  return "–";
}

function attrsShort(a: unknown): string {
  if (typeof a !== "object" || a === null) {
    return "";
  }
  return Object.entries(a)
    .slice(0, 4)
    .map(([k, v]) => `${k}=${show(v)}`)
    .join(" ");
}

function duration(it: Attrs): string {
  return typeof it.duration_ms === "number" ? it.duration_ms.toFixed(2) + " ms" : "–";
}

function statusCode(it: Attrs): string {
  const s = it.status as { code?: string } | undefined;
  return s?.code ?? "";
}

const COLUMNS: Record<Signal, Column[]> = {
  traces: [
    ["Span", (r) => r.name],
    ["Kind", (r) => r.type],
    ["Duration", (r) => duration(r.item)],
    ["Status", (r) => statusCode(r.item)],
  ],
  metrics: [
    ["Metric", (r) => r.name],
    ["Type", (r) => r.type],
    ["Value", (r) => metricValue(r.item)],
    ["Attributes", (r) => attrsShort(r.item.attributes)],
  ],
  logs: [
    ["Severity", (r) => (typeof r.item.severity_text === "string" ? r.item.severity_text : r.type)],
    ["Body", (r) => r.name],
    ["Trace", (r) => r.trace_id ?? "–"],
    ["Attributes", (r) => attrsShort(r.item.attributes)],
  ],
  profiles: [
    ["Sample type", (r) => r.name],
    ["Samples", (r) => (typeof r.item.samples === "number" ? String(r.item.samples) : "")],
    ["Top function", (r) => topFunction(r.item)],
    ["Attributes", (r) => attrsShort(r.item.attributes)],
  ],
};

// topFunction is the leaf function with the highest self value.
function topFunction(it: Attrs): string {
  const top = it.top_functions as { function: string }[] | undefined;
  return top?.[0]?.function ?? "";
}

export function backend(r: ItemRow): [string, string] {
  if (!r.status) {
    return ["", "?"];
  }
  return [r.status, r.status === "none" ? "–" : r.status];
}

/** columnsOf is the columns of the item list of a signal. */
export function columnsOf(s: Signal): readonly Column[] {
  return COLUMNS[s];
}
