// Text for capture filters and sampling, and cleaning the sampling form.
import type { Rule, Sampling } from "./types";

const NO_VALUE_OPS = ["exists", "not_exists", "json"];

export function needsValue(op: string): boolean {
  return !NO_VALUE_OPS.includes(op);
}

function describeRule(r: Rule): string {
  if (!needsValue(r.op)) {
    return `${r.field} ${r.op}`;
  }
  const v = r.values?.length ? r.values.join(",") : (r.value ?? "");
  return `${r.field} ${r.op} ${v}`;
}

export function describeFilter(c: { match?: Rule[] | null; any?: Rule[] | null }): string {
  const parts = (c.match ?? []).map(describeRule);
  if (c.any?.length) {
    parts.push("(" + c.any.map(describeRule).join(" OR ") + ")");
  }
  return parts.join(" AND ") || "everything";
}

export function describeSampling(sm: Sampling | undefined | null): string {
  if (!sm) {
    return "";
  }
  const p: string[] = [];
  if (sm.mode === "percent") {
    p.push(`${String(sm.percent)}% of items`);
  }
  if (sm.mode === "trace") {
    p.push(`${String(sm.percent)}% of traces`);
  }
  if (sm.per_second) {
    p.push(`≤${String(sm.per_second)}/s`);
  }
  if (sm.max_per_key) {
    p.push(`≤${String(sm.max_per_key)} per ${sm.key ?? ""} per ${sm.window ?? "1m"}`);
  }
  if (sm.max_items_per_request) {
    p.push(`≤${String(sm.max_items_per_request)} per request`);
  }
  return p.length ? " · sampling: " + p.join(", ") : "";
}

const num = (v: number | string | undefined): number => Number(v) || 0;

// cleanSampling turns the form's strings into what the API takes, or
// undefined when nothing is set.
export function cleanSampling(sm: Sampling | undefined): Sampling | undefined {
  if (!sm) {
    return undefined;
  }
  const out: Sampling = {};
  if (sm.mode) {
    out.mode = sm.mode;
    out.percent = num(sm.percent);
  }
  if (num(sm.per_second) > 0) {
    out.per_second = num(sm.per_second);
    if (num(sm.burst) > 0) {
      out.burst = num(sm.burst);
    }
  }
  if (sm.key && num(sm.max_per_key) > 0) {
    out.key = sm.key;
    out.max_per_key = num(sm.max_per_key);
    if (sm.window) {
      out.window = sm.window;
    }
  }
  if (num(sm.max_items_per_request) > 0) {
    out.max_items_per_request = num(sm.max_items_per_request);
  }
  return Object.keys(out).length ? out : undefined;
}

export function cleanRules(rs: Rule[] | undefined): Rule[] {
  return (rs ?? [])
    .filter((r) => r.field)
    .map((r) => ({ field: r.field, op: r.op, value: r.value ?? "" }));
}
