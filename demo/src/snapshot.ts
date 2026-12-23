// The recorded API answers of the demo. The recorder (record/record.ts)
// writes each answer with its times as tokens relative to the recording.
// The Worker replaces the tokens with times relative to now, so the data
// looks live.

/** The key of a request: method, path, sorted query, and a hash of the body. */
export async function requestKey(method: string, url: URL, body: string): Promise<string> {
  const q = [...url.searchParams.entries()].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
  const query = new URLSearchParams(q).toString();
  let key = `${method} ${url.pathname}${query ? "?" + query : ""}`;
  if (body !== "") {
    key += " #" + (await sha256(body)).slice(0, 16);
  }
  return key;
}

export async function sha256(text: string): Promise<string> {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text));
  return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, "0")).join("");
}

/** What the recorder writes for the Worker. */
export interface Manifest {
  /** The Content-Security-Policy of the app's page. */
  csp: string;
  /** The start of each frame, in ms after the first one. */
  frames: number[];
  /** The length of the recording in ms: the frames play in a loop. */
  length_ms: number;
  /** The signal of each capture, by its id. */
  signals: Record<string, string>;
  /**
   * The answers of each request key: a list has one file per frame. A string
   * is an answer that does not change (the detail of an item, a trace): its
   * entry in a pack (packEntry).
   */
  routes: Record<string, string[] | string>;
}

/** The time from the start of one frame to the next one. A slow recording has longer frames. */
export const FRAME_MS = 2000;

/** The frame that plays at the time now, and the time when its loop started. */
export function frameAt(m: Pick<Manifest, "frames" | "length_ms">, now: number): { frame: number; loop: number } {
  const at = now % m.length_ms;
  const next = m.frames.findIndex((start) => start > at);
  return { frame: next < 0 ? m.frames.length - 1 : next - 1, loop: now - at };
}

// A pack is a file with many answers, one per line: the Workers free plan
// permits 20,000 files. The recorder makes packs for each frame.

/** The answers in one pack at most. A Worker reads the complete pack for one answer. */
export const PACK = 50;

/** The entry of an answer: the frame that first shows it, the number of the pack and the line. */
export function packEntry(frame: number, n: number): string {
  return `${String(frame)}-${String(Math.floor(n / PACK))}#${String(n % PACK)}`;
}

/**
 * The file, the line and the frame of a pack entry. The file otlp has, in the
 * same line, the OTLP request of the item, or of the spans and the logs of
 * the trace: "Edit & resend" asks for it.
 */
export function packed(entry: string): { file: string; otlp: string; line: number; frame: number } {
  const [name = "", line] = entry.split("#");
  return {
    file: `/snap/pack-${name}.jsonl`,
    otlp: `/snap/otlp-${name}.jsonl`,
    line: Number(line),
    frame: Number(name.split("-")[0]),
  };
}

// --- tokens ---
// @@T<ms>@@   an ISO 8601 time, inside a JSON string
// @@N<ms>@@   Unix nanoseconds, inside a JSON string
// @@S<ms>@@   Unix seconds, a JSON number (@@s<ms>@@: whole seconds)
// @@M<ms>@@   Unix milliseconds, a JSON number
// <ms> is the offset from the recording time, in milliseconds.

const ISO = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)$/;
const DAY_MS = 86_400_000;

/** Replaces the times in a decoded JSON value with tokens. */
export function tokenize(value: unknown, recordedAt: number): unknown {
  const near = (ms: number): boolean => Math.abs(ms - recordedAt) < 30 * DAY_MS;
  const walk = (v: unknown): unknown => {
    if (typeof v === "string") {
      if (ISO.test(v)) {
        const ms = Date.parse(v);
        return near(ms) ? `@@T${ms - recordedAt}@@` : v;
      }
      if (/^\d{19}$/.test(v)) {
        const ms = Number(BigInt(v) / 1_000_000n);
        return near(ms) ? `@@N${ms - recordedAt}@@` : v;
      }
      return v;
    }
    if (typeof v === "number" && Number.isFinite(v)) {
      if (near(v * 1000)) {
        const kind = Number.isInteger(v) ? "s" : "S";
        return { __token: `@@${kind}${Math.round(v * 1000 - recordedAt)}@@` };
      }
      if (Number.isInteger(v) && near(v)) {
        return { __token: `@@M${v - recordedAt}@@` };
      }
      return v;
    }
    if (Array.isArray(v)) {
      return v.map(walk);
    }
    if (v !== null && typeof v === "object") {
      return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, walk(x)]));
    }
    return v;
  };
  return walk(value);
}

/** Encodes a tokenized value as JSON text: number tokens stay bare. */
export function encode(value: unknown): string {
  return JSON.stringify(value).replace(/\{"__token":"(@@[SsM]-?\d+@@)"\}/g, "$1");
}

const TOKEN = /@@([TNSsM])(-?\d+)@@/g;

/** Replaces the tokens of a recorded answer with times relative to now. */
export function detokenize(text: string, now: number): string {
  return text.replace(TOKEN, (_m, kind: string, off: string) => {
    const ms = now + Number(off);
    switch (kind) {
      case "T":
        return new Date(ms).toISOString();
      case "N":
        return (BigInt(ms) * 1_000_000n).toString();
      case "S":
        return String(ms / 1000);
      case "s":
        return String(Math.round(ms / 1000));
      default:
        return String(ms);
    }
  });
}

/** The capture of an item list request (rows or items), or undefined. */
export function listCapture(path: string): string | undefined {
  return /^\/api\/v1\/captures\/([^/?]+)\/(rows|items)(\?|$)/.exec(path)?.[1];
}

/**
 * lastPage is a page of an item list without the mark of the next one: the
 * recording has only the first page, so the UI shows no button for more.
 */
export function lastPage(value: unknown): unknown {
  const { next_before: _, ...page } = value as { next_before?: unknown };
  return page;
}

/** The request of a trace, as the item detail makes it. */
export function tracePath(id: string): string {
  return `/api/v1/traces/${encodeURIComponent(id)}`;
}

/** The request of one full item, as the item detail makes it (web/src/pages/items.tsx). */
export function itemPath(capture: string, seq: number): string {
  return `/api/v1/captures/${encodeURIComponent(capture)}/items/${String(seq)}`;
}

/** The seqs of the items in an answer of an item list. */
export function itemSeqs(value: unknown): number[] {
  const items = (value as { items?: { seq?: unknown }[] } | undefined)?.items ?? [];
  return items.map((i) => i.seq).filter((seq): seq is number => Number.isInteger(seq) && (seq as number) > 0);
}

/**
 * The flame graph request of a capture or of one profiles item, as the UI makes it
 * (flameURL in web/src/pages/profileFlame.tsx).
 */
export function flamePath(capture: string, seq?: number): string {
  const item = seq === undefined ? "" : `&seq=${String(seq)}`;
  return `/api/v1/profiles/flame?sample_type=&capture=${encodeURIComponent(capture)}${item}`;
}

/**
 * withoutItems is the text of a recorded item list without the rows of these
 * paths (itemPath). The recording does not have their details.
 */
export function withoutItems(text: string, capture: string, lost: ReadonlySet<string>): string {
  // The number tokens are no JSON: encode makes them again.
  const page = JSON.parse(text.replace(/(?<!")(@@[SsM]-?\d+@@)(?!")/g, '{"__token":"$1"}')) as { items: { seq: number }[] };
  return encode({ ...page, items: page.items.filter(({ seq }) => !lost.has(itemPath(capture, seq))) });
}

/** The OpAMP agent list. */
export const AGENTS = "/api/v1/opamp/agents";

/** The ids in an answer of the OpAMP agent list. */
export function agentIds(value: unknown): string[] {
  const agents = (value as { agents?: { id?: unknown }[] } | undefined)?.agents ?? [];
  return agents.map((a) => a.id).filter((id): id is string => typeof id === "string" && id !== "");
}

/**
 * Leaves the self-metric group of the OpAMP client out of the Settings
 * page: the demos do not show that feature (docs/demo.md).
 */
export function withoutOpAMPClient(path: string, value: unknown): unknown {
  const groups = (value as { groups?: { name?: string }[] } | undefined)?.groups;
  if (path !== "/api/v1/self-metrics" || !groups) {
    return value;
  }
  return { ...(value as object), groups: groups.filter((g) => g.name !== "opamp_client") };
}

/** The detail request of one agent, as the Agents page makes it (web/src/pages/agents.tsx). */
export function agentPath(id: string): string {
  return `${AGENTS}/${encodeURIComponent(id)}`;
}
