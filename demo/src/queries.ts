// The answers that the Worker makes from the recording, because a visitor
// can ask for them in more ways than the recorder can record: the filters
// and the searches of the lists, the requests to resend picked items, and
// the downloads.

import { itemPath, tracePath } from "./snapshot";

/** REQUESTS_MAX is the limit of the recorded request lists. A shorter list is cut from them. */
export const REQUESTS_MAX = 200;

/** DOWNLOAD_MAX is the most items of a download, and of a capture that a visitor resends. */
export const DOWNLOAD_MAX = 100;

/** PICK_MAX is the most picked items of one request: each one can be in another file. */
const PICK_MAX = 30;

const ITEMS = /^\/api\/v1\/captures\/[^/]+\/(items|rows|groups)$/;
const REQUESTS = /^\/api\/v1\/requests\/[^/]+$/;
const FILTERS = ["q", "status", "errors", "trace_id", "service", "name"];
const WINDOW = ["from", "to"];

/** An item of a list; the short rows and the full items have these fields. */
interface Row {
  captured?: string;
  service?: string;
  name?: string;
  trace_id?: string;
  error?: boolean;
  status?: string;
  request?: { status?: string };
}

export interface ListQuery {
  /** The recorded requests that can have the data, the best one first. */
  from: URL[];
  /** Makes the answer from the recorded one. */
  cut: (text: string) => string;
}

function without(url: URL, names: string[]): URL {
  const out = new URL(url);
  names.forEach((n) => out.searchParams.delete(n));
  return out;
}

/** The filter of the app (Query.matches in internal/capture/query.go) on a recorded row. */
function rowFilter(p: URLSearchParams): (r: Row) => boolean {
  const get = (k: string): string => (p.get(k) ?? "").toLowerCase();
  const time = (k: string, none: number): number => (p.get(k) ? Date.parse(p.get(k) ?? "") : none);
  const [from, to] = [time("from", -Infinity), time("to", Infinity)];
  const [q, status, trace, service, name] = [get("q"), get("status"), get("trace_id"), get("service"), get("name")];
  return (r) => {
    const at = Date.parse(r.captured ?? "");
    return (
      at >= from &&
      at <= to &&
      (!service || r.service?.toLowerCase() === service) &&
      (!name || r.name?.toLowerCase() === name) &&
      (!trace || r.trace_id === trace) &&
      (!status || (r.status ?? r.request?.status) === status) &&
      (!p.get("errors") || r.error === true) &&
      (!q || JSON.stringify({ ...r, status: undefined, request: undefined }).toLowerCase().includes(q))
    );
  };
}

function cutRows(text: string, p: URLSearchParams): string {
  const page = JSON.parse(text) as { items?: Row[]; rate?: number; next_before?: number };
  const all = page.items ?? [];
  page.items = all.filter(rowFilter(p));
  delete page.next_before;
  if (page.rate && all.length > 0) {
    page.rate *= page.items.length / all.length;
  }
  return JSON.stringify(page);
}

/**
 * listQuery is the query of an item list or a request list: the recorded
 * lists to take it from, and how to cut them. It is undefined for all other
 * requests, and for an item list without a filter.
 */
export function listQuery(url: URL): ListQuery | undefined {
  const p = url.searchParams;
  if (REQUESTS.test(url.pathname)) {
    const full = new URL(url);
    full.search = `?limit=${String(REQUESTS_MAX)}`;
    return {
      from: [full],
      cut: (text) => {
        const status = p.get("status");
        const list = (JSON.parse(text) as { requests: { status?: string }[] }).requests;
        return JSON.stringify({
          requests: list.filter((r) => !status || r.status === status).slice(0, Number(p.get("limit") ?? "100")),
        });
      },
    };
  }
  if (!ITEMS.test(url.pathname) || ![...FILTERS, ...WINDOW].some((k) => p.has(k))) {
    return undefined;
  }
  return {
    from: [without(url, WINDOW), without(url, [...FILTERS, ...WINDOW])],
    cut: url.pathname.endsWith("/groups") ? (text) => text : (text) => cutRows(text, p),
  };
}

// --- downloads ---

/** downloadType is the content type and the file name of a request that is no JSON answer for the UI. */
export function downloadType(url: URL): { type: string; name?: string } | undefined {
  const capture = /^\/api\/v1\/captures\/([^/]+)\/(export|bundle)$/.exec(url.pathname);
  if (capture) {
    const [, id = "", kind] = capture;
    return kind === "export"
      ? { type: "application/x-ndjson", name: `capture-${id}.jsonl` }
      : { type: "application/json", name: `bundle-${id}.json` };
  }
  if (url.pathname === "/metrics") {
    return { type: "text/plain; version=0.0.4; charset=utf-8" };
  }
  if (url.pathname === "/api/v1/config/file/download" || (url.pathname === "/api/v1/config" && url.searchParams.has("download"))) {
    return { type: "application/yaml", name: "otel-swissknife.yaml" };
  }
  return undefined;
}

// --- picked items ---

/** The answer of /compose/from-capture, as the recording keeps it: the OTLP request as an object. */
export interface Resend {
  signal: string;
  items: number;
  otlp: Record<string, unknown>;
}

export const RESEND = "/api/v1/compose/from-capture";

/** resendAnswer is the answer that the UI gets: the OTLP request as text. */
export function resendAnswer(r: Resend): string {
  return JSON.stringify({ ...r, otlp: JSON.stringify(r.otlp) });
}

/**
 * mergeResends joins the requests of single items into one. It is undefined
 * when that is not possible: profiles have one dictionary for each request.
 */
export function mergeResends(list: Resend[]): Resend | undefined {
  const [first, ...rest] = list;
  if (!first || (rest.length > 0 && first.signal === "profiles")) {
    return undefined;
  }
  const otlp = { ...first.otlp };
  for (const r of rest) {
    for (const [k, v] of Object.entries(r.otlp)) {
      otlp[k] = [...((otlp[k] as unknown[] | undefined) ?? []), ...(v as unknown[])];
    }
  }
  return { signal: first.signal, items: list.reduce((n, r) => n + r.items, 0), otlp };
}

export interface Pick {
  /** The recorded details that have the data. */
  paths: string[];
  /** Set for a trace: the capture, whose signal is the one to take. */
  trace?: string;
}

function picked(capture: string, seqs: number[]): Pick | undefined {
  const ok = seqs.length > 0 && seqs.length <= PICK_MAX && seqs.every((n) => Number.isInteger(n));
  return ok ? { paths: seqs.map((n) => itemPath(capture, n)) } : undefined;
}

/** resendPick is what a request to /compose/from-capture asks for: picked items or a trace. */
export function resendPick(body: string): Pick | undefined {
  try {
    const b = JSON.parse(body) as { capture?: unknown; seqs?: unknown; trace_id?: unknown };
    if (typeof b.capture !== "string") {
      return undefined;
    }
    if (Array.isArray(b.seqs)) {
      // Oldest first, as the app gives them.
      return picked(b.capture, (b.seqs as number[]).toSorted((x, y) => x - y));
    }
    return typeof b.trace_id === "string" ? { paths: [tracePath(b.trace_id)], trace: b.capture } : undefined;
  } catch {
    return undefined;
  }
}

/** exportPick is what the export of picked items asks for (?seq=9,7,3). */
export function exportPick(url: URL): Pick | undefined {
  const id = /^\/api\/v1\/captures\/([^/]+)\/export$/.exec(url.pathname)?.[1];
  const seq = url.searchParams.get("seq");
  return id && seq ? picked(decodeURIComponent(id), seq.split(",").map(Number)) : undefined;
}
