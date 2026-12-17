// otlpCheck tells in a few words if a composer text is OTLP/JSON of the
// signal, and how many items it has. Placeholders such as {{seq}} that
// are not in quotes count as numbers.
import type { Signal } from "./types";

const PATHS: Record<Signal, [string, string, string, string]> = {
  traces: ["resourceSpans", "scopeSpans", "spans", "spans"],
  metrics: ["resourceMetrics", "scopeMetrics", "metrics", "metrics"],
  logs: ["resourceLogs", "scopeLogs", "logRecords", "log records"],
  profiles: ["resourceProfiles", "scopeProfiles", "profiles", "profiles"],
};

interface OTLPCheck {
  ok: boolean;
  text: string;
}

function list(v: unknown, key: string): unknown[] {
  if (v && typeof v === "object") {
    const x = (v as Record<string, unknown>)[key];
    return Array.isArray(x) ? x : [];
  }
  return [];
}

export function otlpCheck(signal: Signal, text: string): OTLPCheck {
  let doc: unknown;
  try {
    doc = JSON.parse(text.replace(/\{\{[^}]*\}\}/g, "0"));
  } catch (e) {
    return { ok: false, text: "Not valid JSON: " + (e instanceof Error ? e.message : String(e)) };
  }
  const [res, scope, item, noun] = PATHS[signal];
  const resources = list(doc, res);
  if (resources.length === 0) {
    return { ok: false, text: `No ${res}: this is not an OTLP/JSON ${signal} request.` };
  }
  let items = 0;
  for (const r of resources) {
    for (const s of list(r, scope)) {
      items += list(s, item).length;
    }
  }
  const rs = resources.length === 1 ? "resource" : "resources";
  const one = items === 1 ? noun.replace(/s$/, "") : noun;
  return { ok: items > 0, text: `${String(resources.length)} ${rs}, ${String(items)} ${one}` };
}
