// A small client for the proxy's JSON API under /api/v1.

export class APIError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

interface APIOptions {
  method?: "GET" | "POST" | "PUT" | "DELETE";
  body?: unknown;
}

function errorText(data: unknown, fallback: string): string {
  if (typeof data === "object" && data !== null && "error" in data) {
    return String(data.error);
  }
  return fallback;
}

// lastGet keeps the newest GET answers by path. An answer with the same
// text gives the same object again, so a poll that brings nothing new
// does not render the page again.
const lastGet = new Map<string, { text: string; data: unknown }>();
const lastGetSize = 50;

function sameAnswer(path: string, text: string, data: unknown): unknown {
  const old = lastGet.get(path);
  if (old?.text === text) {
    return old.data;
  }
  lastGet.delete(path);
  lastGet.set(path, { text, data });
  if (lastGet.size > lastGetSize) {
    const oldest = lastGet.keys().next().value;
    if (oldest !== undefined) {
      lastGet.delete(oldest);
    }
  }
  return data;
}

export async function api<T>(path: string, opts: APIOptions = {}): Promise<T> {
  const hasBody = opts.body !== undefined;
  const res = await fetch("/api/v1" + path, {
    method: opts.method ?? "GET",
    headers: hasBody ? { "Content-Type": "application/json" } : {},
    body: hasBody ? JSON.stringify(opts.body) : undefined,
  });
  const text = await res.text();
  let data: unknown;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = { error: text };
  }
  if (res.status === 401) {
    // The sign-in ended (for example an OIDC session expired): reload so
    // the server sends the browser to sign in again.
    window.location.reload();
  }
  if (!res.ok) {
    throw new APIError(errorText(data, res.statusText), res.status);
  }
  if ((opts.method ?? "GET") === "GET") {
    data = sameAnswer(path, text, data);
  }
  return data as T;
}

export function message(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
