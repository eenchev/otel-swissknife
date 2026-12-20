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
  /** The answer files of each request key, one per frame. */
  routes: Record<string, string[]>;
}

/** How long one frame lasts. The frames of a key play in a loop. */
export const FRAME_MS = 2000;

/** The file of the frame that plays at the time now. */
export function frameAt(files: readonly string[], now: number): string | undefined {
  return files[Math.floor(now / FRAME_MS) % files.length];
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

/** The live tail of the profiles, as a capture id. */
export const PROFILES = "tail-profiles";

/** The capture of an item list request (rows or items), or undefined. */
export function listCapture(path: string): string | undefined {
  return /^\/api\/v1\/captures\/([^/?]+)\/(rows|items)(\?|$)/.exec(path)?.[1];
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
 * The flame graph request of one profiles item, as the item detail makes it
 * (flameURL in web/src/pages/profileFlame.tsx).
 */
export function flamePath(seq: number): string {
  return `/api/v1/profiles/flame?sample_type=&capture=${PROFILES}&seq=${seq}`;
}

/** The OpAMP agent list. */
export const AGENTS = "/api/v1/opamp/agents";

/** The ids in an answer of the OpAMP agent list. */
export function agentIds(value: unknown): string[] {
  const agents = (value as { agents?: { id?: unknown }[] } | undefined)?.agents ?? [];
  return agents.map((a) => a.id).filter((id): id is string => typeof id === "string" && id !== "");
}

/** The detail request of one agent, as the Agents page makes it (web/src/pages/agents.tsx). */
export function agentPath(id: string): string {
  return `${AGENTS}/${encodeURIComponent(id)}`;
}
