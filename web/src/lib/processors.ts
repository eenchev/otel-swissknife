// The transform and filter chain: types and pure helpers.
import type { Attrs, Signal } from "./types";

export type StepType = "transform" | "filter";

export interface Processor {
  name: string;
  type: StepType;
  signal: Signal;
  context?: string;
  statements?: string[];
  conditions?: string[];
  disabled?: boolean;
}

export interface StepStatus extends Processor {
  items: number;
  dropped: number;
  errors: number;
  last_error?: string;
}

export interface ProcessorList {
  processors: StepStatus[];
  contexts: Record<Signal, string[]>;
}

export interface PreviewItem {
  seq: number;
  before: { resource: Attrs; scope: Attrs; item: Attrs };
  after?: { resource: Attrs; scope: Attrs; item: Attrs };
  dropped: boolean;
  error?: string;
}

export interface PreviewResult {
  items: PreviewItem[];
  processors: StepStatus[];
}

// toConfig strips the live counters off a status.
export function toConfig(s: StepStatus): Processor {
  const { name, type, signal, context, statements, conditions, disabled } = s;
  return { name, type, signal, context, statements, conditions, disabled };
}

// lines splits a text area into non-empty OTTL lines.
export function lines(text: string): string[] {
  return text
    .split("\n")
    .map((l) => l.trim())
    .filter((l) => l !== "");
}

// clean drops the empty and blank lines the editor keeps while typing.
export function clean(list: Processor[]): Processor[] {
  return list.map((p) => ({
    ...p,
    statements: p.statements && lines(p.statements.join("\n")),
    conditions: p.conditions && lines(p.conditions.join("\n")),
  }));
}

// move returns a copy of list with item i moved by d (-1 up, +1 down).
export function move<T>(list: T[], i: number, d: number): T[] {
  const j = i + d;
  if (j < 0 || j >= list.length) {
    return list;
  }
  const out = [...list];
  out.splice(j, 0, ...out.splice(i, 1));
  return out;
}

export function newStep(list: Processor[], type: StepType, signal: Signal): Processor {
  let n = list.length + 1;
  while (list.some((p) => p.name === `${type}-${String(n)}`)) {
    n++;
  }
  const p: Processor = { name: `${type}-${String(n)}`, type, signal };
  if (type === "filter") {
    p.conditions = [];
  } else {
    p.statements = [];
  }
  return p;
}

// changed lists the top-level item, resource and scope keys whose values
// differ between before and after.
export function changed(it: PreviewItem): string[] {
  if (!it.after) {
    return [];
  }
  const out: string[] = [];
  for (const part of ["resource", "scope", "item"] as const) {
    const a = it.before[part];
    const b = it.after[part];
    const keys = new Set([...Object.keys(a), ...Object.keys(b)]);
    for (const k of keys) {
      if (JSON.stringify(a[k]) !== JSON.stringify(b[k])) {
        out.push(part === "item" ? k : `${part}.${k}`);
      }
    }
  }
  return out;
}
