// The request handling of the demo Worker, without the Cloudflare runtime
// parts (worker.ts gives them as Deps), so the tests run in Node.
//
// The demo has no backend. The UI files are static assets. An API request
// gets the recorded answer of the same request (snapshot.ts), with its times
// moved to now. A request that was not recorded gets an error.

import { BANNER_CSS, BANNER_PATH } from "./banner";
import { NOTICE_JS, NOTICE_PATH, REFUSED_HEADER } from "./notice";
import {
  type Pick,
  RESEND,
  type Resend,
  downloadType,
  exportPick,
  listQuery,
  mergeResends,
  resendAnswer,
  resendPick,
} from "./queries";
import { type Manifest, detokenize, frameAt, packed, requestKey } from "./snapshot";

export interface Deps {
  /** Gets a static asset of the demo by its path. */
  asset(path: string): Promise<Response>;
  /** Adds the demo bar to an HTML page, for the User-Agent of the visitor. */
  addBanner(response: Response, userAgent: string): Response;
  /** The time now, in Unix milliseconds. */
  now(): number;
  /**
   * Tells if a visitor may send one more request (the rate limit per
   * client). Without it, there is no limit (the tests).
   */
  allow?(client: string): Promise<boolean>;
}

export const MANIFEST_PATH = "/snap/manifest.json";
export const MAX_BODY = 64 * 1024;

/** The requests of one client in each minute: wrangler.jsonc, ratelimits. */
export const RATE_LIMIT = 600;
export const RATE_LIMITED = "Too many requests to the demo. Wait one minute.";

export const RECORDED =
  "This is a recorded demo: it shows recorded answers, and it cannot do this. " +
  "To try it, run otel-swissknife yourself: https://github.com/eenchev/otel-swissknife#readme";

export const SECURITY_HEADERS: Record<string, string> = {
  "Strict-Transport-Security": "max-age=31536000; includeSubDomains",
  "X-Content-Type-Options": "nosniff",
  "X-Frame-Options": "DENY",
  "Referrer-Policy": "no-referrer",
  "Cross-Origin-Opener-Policy": "same-origin",
  "Cross-Origin-Resource-Policy": "same-origin",
  "Permissions-Policy": "camera=(), microphone=(), geolocation=(), payment=(), usb=()",
};

/** The address of the demo before 0.2.0. Released documents link to it. */
export const OLD_HOST = "otel-swissknife.interesting.services";
export const STANDALONE_HOST = "standalone.otel-swissknife.interesting.services";

// Used when the manifest cannot be read: no scripts at all.
const STRICT_CSP = "default-src 'none'; frame-ancestors 'none'";

// The API paths of the app that are not under /api/.
const API_PATHS = new Set(["/livez", "/readyz", "/metrics"]);

// Only the loaded value is kept, not the promise: in a Worker, a request must
// not wait for the I/O of another request, which can be canceled.
let manifest: Manifest | undefined;

/** Forgets the cached manifest (for the tests). */
export function resetManifest(): void {
  manifest = undefined;
}

async function fetchManifest(deps: Deps): Promise<Manifest> {
  const r = await deps.asset(MANIFEST_PATH);
  if (!r.ok) {
    throw new Error(`no manifest: ${r.status}`);
  }
  return (await r.json()) as Manifest;
}

/** Gives the manifest. A failed load gets one more try. */
async function loadManifest(deps: Deps): Promise<Manifest> {
  manifest ??= await fetchManifest(deps).catch(() => fetchManifest(deps));
  return manifest;
}

function json(status: number, error: string): Response {
  return new Response(JSON.stringify({ error }), {
    status,
    headers: { "Content-Type": "application/json; charset=utf-8" },
  });
}

/** refused is the answer to a change: the page shows the demo notice for it. */
function refused(): Response {
  const res = json(403, RECORDED);
  res.headers.set(REFUSED_HEADER, "1");
  return res;
}

function secured(response: Response, store: boolean, csp = STRICT_CSP): Response {
  const out = new Response(response.body, response);
  out.headers.set("Content-Security-Policy", csp);
  for (const [k, v] of Object.entries(SECURITY_HEADERS)) {
    out.headers.set(k, v);
  }
  out.headers.delete("Set-Cookie");
  if (store) {
    out.headers.set("Cache-Control", "no-store");
  }
  return out;
}

async function readBody(request: Request): Promise<string | null> {
  if (request.method === "GET" || request.method === "HEAD") {
    return "";
  }
  if (!(Number(request.headers.get("Content-Length") ?? "0") <= MAX_BODY)) {
    return null;
  }
  // A chunked body has no Content-Length: read it in parts, and stop at
  // the limit.
  if (request.body === null) {
    return "";
  }
  const reader = request.body.getReader();
  const parts: Uint8Array[] = [];
  let size = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) {
      break;
    }
    size += value.byteLength;
    if (size > MAX_BODY) {
      await reader.cancel();
      return null;
    }
    parts.push(value);
  }
  const body = new Uint8Array(size);
  let at = 0;
  for (const p of parts) {
    body.set(p, at);
    at += p.byteLength;
  }
  return new TextDecoder().decode(body);
}

async function api(request: Request, url: URL, deps: Deps): Promise<Response> {
  const body = await readBody(request);
  if (body === null) {
    return json(413, "The body is too large for the demo.");
  }
  const method = request.method === "HEAD" ? "GET" : request.method;
  const m = await loadManifest(deps);
  const answer = m.routes[await requestKey(method, url, body)];
  if (answer !== undefined) {
    const text = await recorded(m, answer, deps);
    return text === undefined ? notRecorded() : found(method, url, text);
  }
  const made = method === "GET" ? await madeList(m, url, deps) : undefined;
  if (made !== undefined) {
    return answered(made);
  }
  const pick = method === "GET" ? exportPick(url) : url.pathname === RESEND ? resendPick(body) : undefined;
  const lines = pick && (await pickedLines(m, pick, method === "POST", deps));
  if (!lines) {
    return method === "GET" ? notRecorded() : refused();
  }
  if (method === "GET") {
    return found(method, url, lines.join("\n") + "\n");
  }
  const merged = mergeResends(lines.map((l) => ofSignal(JSON.parse(l) as Resend, m, pick)).filter((r) => r !== undefined));
  return merged ? answered(resendAnswer(merged)) : refused();
}

const notRecorded = (): Response => json(404, "This view is not in the demo recording.");

function answered(text: string): Response {
  return new Response(text, { headers: { "Content-Type": "application/json; charset=utf-8" } });
}

/** found is a recorded answer: JSON for the UI, or the file of a download. */
function found(method: string, url: URL, text: string): Response {
  if (method === "POST" && url.pathname === RESEND) {
    return answered(resendAnswer(JSON.parse(text) as Resend));
  }
  const file = method === "GET" ? downloadType(url) : undefined;
  if (!file) {
    return answered(text);
  }
  const headers: Record<string, string> = { "Content-Type": file.type };
  if (file.name) {
    headers["Content-Disposition"] = `attachment; filename="${file.name}"`;
  }
  return new Response(text, { headers });
}

/** madeList is the answer of a list with a filter, from the recorded list. */
async function madeList(m: Manifest, url: URL, deps: Deps): Promise<string | undefined> {
  const q = listQuery(url);
  for (const from of q?.from ?? []) {
    const answer = m.routes[await requestKey("GET", from, "")];
    const text = answer === undefined ? undefined : await recorded(m, answer, deps);
    if (text !== undefined) {
      return q?.cut(text);
    }
  }
  return undefined;
}

/** pickedLines are the recorded items (or with otlp, their OTLP requests), or undefined when one is missing. */
async function pickedLines(m: Manifest, pick: Pick, otlp: boolean, deps: Deps): Promise<string[] | undefined> {
  const lines = await Promise.all(
    pick.paths.map((p) => {
      const entry = m.routes["GET " + p];
      return typeof entry === "string" ? packLine(m, entry, otlp, deps) : undefined;
    }),
  );
  return lines.every((l) => l !== undefined) ? lines : undefined;
}

/** ofSignal is the part of a trace that the capture of the pick keeps: its spans or its logs. */
function ofSignal(r: Resend | Record<string, Resend>, m: Manifest, pick: Pick): Resend | undefined {
  return pick.trace === undefined ? (r as Resend) : (r as Record<string, Resend>)[m.signals[pick.trace] ?? ""];
}

/**
 * recorded gives the text of an answer, with its times moved to now. In one
 * frame, all answers have the same time: the times of a row do not move, and
 * they are the times of its detail.
 */
async function recorded(m: Manifest, answer: string[] | string, deps: Deps): Promise<string | undefined> {
  if (typeof answer === "string") {
    return packLine(m, answer, false, deps);
  }
  const { frame, loop } = frameAt(m, deps.now());
  const res = await deps.asset("/snap/" + (answer[frame] ?? ""));
  return res.ok ? detokenize(await res.text(), loop + (m.frames[frame] ?? 0)) : undefined;
}

/**
 * packLine gives one line of a pack. The times of a pack are relative to the
 * first frame. A row of a later frame is from the loop before: the visitor
 * opens it after the end of that loop.
 */
async function packLine(m: Manifest, answer: string, otlp: boolean, deps: Deps): Promise<string | undefined> {
  const { frame, loop } = frameAt(m, deps.now());
  const entry = packed(answer);
  const res = await deps.asset(otlp ? entry.otlp : entry.file);
  const text = res.ok ? (await res.text()).split("\n")[entry.line] : undefined;
  return text ? detokenize(text, entry.frame > frame ? loop - m.length_ms : loop) : undefined;
}

/**
 * The _headers file of the static assets. Cloudflare serves the assets
 * without the Worker, and adds these headers.
 */
export function assetHeaders(): string {
  const lines = Object.entries(SECURITY_HEADERS).map(([k, v]) => `  ${k}: ${v}`);
  return ["/*", ...lines, `  Content-Security-Policy: ${STRICT_CSP}`, ""].join("\n");
}

/** Handles one request of a visitor. */
export async function handle(request: Request, deps: Deps): Promise<Response> {
  const url = new URL(request.url);
  if (url.hostname === OLD_HOST) {
    const to = `https://${STANDALONE_HOST}${url.pathname}${url.search}`;
    return secured(new Response(null, { status: 301, headers: { Location: to } }), false);
  }
  if (deps.allow && !(await deps.allow(request.headers.get("CF-Connecting-IP") ?? "unknown"))) {
    const res = json(429, RATE_LIMITED);
    res.headers.set("Retry-After", "60");
    return secured(res, true);
  }
  if (!["GET", "HEAD", "POST", "PUT", "DELETE"].includes(request.method)) {
    return secured(json(405, "This method is not allowed in the demo."), true);
  }
  if (url.pathname === BANNER_PATH) {
    return secured(new Response(BANNER_CSS, { headers: { "Content-Type": "text/css; charset=utf-8" } }), false);
  }
  if (url.pathname === NOTICE_PATH) {
    return secured(new Response(NOTICE_JS, { headers: { "Content-Type": "text/javascript; charset=utf-8" } }), false);
  }
  if (url.pathname === "/auth/me") {
    // Like the app with auth off: no user.
    return secured(new Response(null, { status: 204 }), true);
  }
  if (url.pathname.startsWith("/api/") || API_PATHS.has(url.pathname)) {
    return secured(await api(request, url, deps), true);
  }
  if (request.method !== "GET" && request.method !== "HEAD") {
    return secured(json(405, "This method is not allowed in the demo."), true);
  }
  const res = await deps.asset(url.pathname === "/" ? "/index.html" : url.pathname);
  const html = (res.headers.get("Content-Type") ?? "").startsWith("text/html");
  if (!html) {
    return secured(res, false);
  }
  // The page gets the app's own Content-Security-Policy. Without it the page
  // stays blank, so the browser gets a short text and loads the page again.
  let csp: string;
  try {
    csp = (await loadManifest(deps)).csp;
  } catch (e) {
    console.error("the manifest did not load", e);
    const text = "The demo is not ready. This page loads again in 3 seconds.";
    return secured(new Response(text, { status: 503, headers: { "Retry-After": "3", Refresh: "3" } }), true);
  }
  return secured(deps.addBanner(res, request.headers.get("User-Agent") ?? ""), true, csp);
}
