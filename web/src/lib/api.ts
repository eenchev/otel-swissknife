import { parseExact } from "./json";

// A small client for the proxy's JSON API under /api/v1.

export class APIError extends Error {
  constructor(
    message: string,
    readonly status: number,
    /** data is the JSON answer of the error. */
    readonly data?: unknown,
  ) {
    super(message);
  }
}

interface APIOptions {
  method?: "GET" | "POST" | "PUT" | "DELETE";
  body?: unknown;
  /** json is a body that is JSON text already, such as a file: it goes out as it is. */
  json?: string;
}

function errorText(data: unknown, fallback: string): string {
  if (typeof data === "object" && data !== null && "error" in data) {
    // On Main, an action runs on an ingestor: tell which one.
    const where =
      "ingestor" in data && typeof data.ingestor === "string" ? ` (ingestor ${data.ingestor})` : "";
    return String(data.error) + where;
  }
  return fallback;
}

// lastGet keeps the newest GET answers by path. An answer with the same
// text gives the same object again, so a poll that brings nothing new
// does not render the page again. An answer younger than SHARE_MS is
// given again without a request: two parts of a page that poll the same
// path share one request. A change (POST, PUT, DELETE) forgets them all.
const lastGet = new Map<string, { text: string; data: unknown; at: number }>();
const lastGetSize = 50;
const SHARE_MS = 1000;

// inFlight are the GET requests that run now, by path: a second call for
// the same path waits for the same answer.
const inFlight = new Map<string, Promise<unknown>>();

// gen counts the forgetAnswers calls: an answer to a request from before
// one is not kept.
let gen = 0;

/** forgetAnswers drops the kept GET answers (after a change, and in tests). */
export function forgetAnswers(): void {
  gen++;
  lastGet.clear();
  inFlight.clear();
}

function sameAnswer(path: string, text: string, data: unknown): unknown {
  const old = lastGet.get(path);
  const at = Date.now();
  if (old?.text === text) {
    old.at = at;
    return old.data;
  }
  lastGet.delete(path);
  lastGet.set(path, { text, data, at });
  if (lastGet.size > lastGetSize) {
    const oldest = lastGet.keys().next().value;
    if (oldest !== undefined) {
      lastGet.delete(oldest);
    }
  }
  return data;
}

// ITEMS are the paths with captured items: their attributes can hold 64-bit
// integers.
const ITEMS = /^\/(?:captures|traces)\//;

// finite refuses a number that JSON cannot hold: a form field with text
// that is not a number would go out as null, which the proxy reads as 0.
function finite(key: string, v: unknown): unknown {
  if (typeof v === "number" && !Number.isFinite(v)) {
    throw new Error(`${key} must be a number`);
  }
  return v;
}

async function call(path: string, opts: APIOptions): Promise<unknown> {
  const started = gen;
  const body =
    opts.json ?? (opts.body === undefined ? undefined : JSON.stringify(opts.body, finite));
  const res = await fetch("/api/v1" + path, {
    method: opts.method ?? "GET",
    headers: body === undefined ? {} : { "Content-Type": "application/json" },
    body,
  });
  const text = await res.text();
  let data: unknown;
  try {
    data = text ? (ITEMS.test(path) ? parseExact(text) : JSON.parse(text)) : null;
  } catch {
    data = res.ok ? text : { error: text }; // the live config is YAML
  }
  if (res.status === 401) {
    // The sign-in ended (for example an OIDC session expired): reload so
    // the server sends the browser to sign in again.
    window.location.reload();
  }
  if (!res.ok) {
    throw new APIError(errorText(data, res.statusText), res.status, data);
  }
  if ((opts.method ?? "GET") === "GET" && started === gen) {
    data = sameAnswer(path, text, data);
  }
  return data;
}

export async function api<T>(path: string, opts: APIOptions = {}): Promise<T> {
  if ((opts.method ?? "GET") !== "GET") {
    forgetAnswers();
    try {
      return (await call(path, opts)) as T;
    } finally {
      forgetAnswers(); // an answer from during the change can be the old state
    }
  }
  const kept = lastGet.get(path);
  if (kept && Date.now() - kept.at < SHARE_MS) {
    return kept.data as T;
  }
  let p = inFlight.get(path);
  if (!p) {
    const mine: Promise<unknown> = call(path, opts).finally(() => {
      if (inFlight.get(path) === mine) {
        inFlight.delete(path);
      }
    });
    p = mine;
    inFlight.set(path, p);
  }
  return (await p) as T;
}

export function message(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
