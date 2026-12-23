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
  // On, but for false.
  enabled?: boolean;
}

export interface StepStatus extends Processor {
  items: number;
  dropped: number;
  errors: number;
  last_error?: string;
}

export interface ProcessorList {
  processors: StepStatus[];
  // The OTTL contexts of each signal; profiles have none.
  contexts: Partial<Record<Signal, string[]>>;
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
  const { name, type, signal, context, statements, conditions, enabled } = s;
  return { name, type, signal, context, statements, conditions, enabled };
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

// AttrChange is one attribute that a draft adds, changes or removes.
interface AttrChange {
  key: string; // "resource.<key>" for a resource attribute
  before?: unknown;
  after?: unknown;
}

function attrsOf(a: Attrs | undefined): Record<string, unknown> {
  const v = a?.attributes;
  return v && typeof v === "object" ? (v as Record<string, unknown>) : {};
}

// attrChanges lists the attributes of the item and of its resource that
// the draft changed.
export function attrChanges(it: PreviewItem): AttrChange[] {
  if (!it.after) {
    return [];
  }
  const out: AttrChange[] = [];
  for (const part of ["resource", "item"] as const) {
    const a = attrsOf(it.before[part]);
    const b = attrsOf(it.after[part]);
    for (const key of new Set([...Object.keys(a), ...Object.keys(b)])) {
      if (JSON.stringify(a[key]) !== JSON.stringify(b[key])) {
        out.push({ key: part === "item" ? key : `resource.${key}`, before: a[key], after: b[key] });
      }
    }
  }
  return out;
}

// summary counts the results of a preview.
export function summary(
  items: PreviewItem[],
): Record<"changed" | "dropped" | "unchanged" | "errors", number> {
  const s = { changed: 0, dropped: 0, unchanged: 0, errors: 0 };
  for (const it of items) {
    if (it.error) {
      s.errors++;
    } else if (it.dropped) {
      s.dropped++;
    } else if (changed(it).length > 0) {
      s.changed++;
    } else {
      s.unchanged++;
    }
  }
  return s;
}

// EXAMPLES are lines that the step editor can add, by step type.
export const EXAMPLES: Record<StepType, { label: string; line: string }[]> = {
  transform: [
    { label: "set an attribute", line: 'set(attributes["env"], "prod")' },
    {
      label: "remove an attribute",
      line: 'delete_key(attributes, "http.request.header.authorization")',
    },
    { label: "mask a value", line: 'replace_pattern(attributes["user.email"], "^.*@", "***@")' },
    {
      label: "set a resource attribute",
      line: 'set(resource.attributes["deployment.environment"], "prod")',
    },
    {
      label: "keep only some keys",
      line: 'keep_keys(attributes, ["http.route", "http.response.status_code"])',
    },
  ],
  filter: [
    { label: "drop health checks", line: 'attributes["http.route"] == "/health"' },
    { label: "drop a service", line: 'resource.attributes["service.name"] == "noisy"' },
    { label: "drop debug logs", line: "severity_number < SEVERITY_NUMBER_INFO" },
    { label: "drop by name pattern", line: 'IsMatch(name, "^GET /static/.*")' },
  ],
};
