import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { beforeEach, describe, expect, it } from "vitest";
import { BANNER_CSS, BANNER_PATH } from "../src/banner";
import { NOTICE_JS, NOTICE_PATH, RECORDED_START, REFUSED_HEADER } from "../src/notice";
import {
  type Deps,
  MANIFEST_PATH,
  MAX_BODY,
  OLD_HOST,
  RATE_LIMIT,
  RATE_LIMITED,
  RECORDED,
  STANDALONE_HOST,
  assetHeaders,
  handle,
  itemWindow,
  resetManifest,
} from "../src/handler";
import { type Manifest, requestKey } from "../src/snapshot";

const ORIGIN = "https://demo.example.com";
const NOW = Date.parse("2026-12-17T10:00:00.000Z");
const CSP = "default-src 'self'";
// Two frames; NOW is the start of the loop.
const FRAMES = { frames: [0, 2000], length_ms: 4000 };

async function manifest(): Promise<Manifest> {
  return {
    csp: CSP,
    ...FRAMES,
    routes: {
      [await requestKey("GET", new URL(ORIGIN + "/api/v1/stats/traces?a=1&b=2"), "")]: ["one.json", "two.json"],
      [await requestKey("POST", new URL(ORIGIN + "/api/v1/captures/diff"), '{"a":1}')]: ["diff.json", "diff.json"],
      [await requestKey("GET", new URL(ORIGIN + "/api/v1/lost"), "")]: ["lost.json", "lost.json"],
      [await requestKey("GET", new URL(ORIGIN + "/api/v1/item/1"), "")]: "0-0#1",
      [await requestKey("GET", new URL(ORIGIN + "/api/v1/item/2"), "")]: "1-0#0",
      [await requestKey("GET", new URL(ORIGIN + "/api/v1/item/3"), "")]: "0-0#7",
      [await requestKey("GET", new URL(ORIGIN + "/api/v1/item/4"), "")]: "0-9#0",
    },
  };
}

function deps(files: Record<string, Response | (() => Response)>, seen: string[] = []): Deps {
  return {
    asset: (path) => {
      seen.push(path);
      const f = files[path];
      return Promise.resolve(f === undefined ? new Response("no", { status: 404 }) : typeof f === "function" ? f() : f);
    },
    addBanner: (r, ua) => new Response(ua ? "BANNER " + ua : "BANNER", r),
    now: () => NOW,
  };
}

async function site(seen: string[] = []): Promise<Deps> {
  const m = JSON.stringify(await manifest());
  return deps(
    {
      [MANIFEST_PATH]: () => new Response(m),
      "/snap/one.json": () => new Response('{"at":"@@T-1000@@","n":@@M0@@}'),
      "/snap/two.json": () => new Response('{"frame":2}'),
      "/snap/diff.json": () => new Response('{"diff":true}'),
      "/snap/pack-0-0.jsonl": () => new Response('{"n":0}\n{"at":"@@T-1000@@"}'),
      "/snap/pack-1-0.jsonl": () => new Response('{"at":"@@T1500@@"}'),
      "/index.html": () => new Response("<html>", { headers: { "Content-Type": "text/html" } }),
      "/assets/app.js": () =>
        new Response("js", { headers: { "Content-Type": "text/javascript", "Set-Cookie": "x=1" } }),
    },
    seen,
  );
}

function req(method: string, path: string, init: RequestInit = {}): Request {
  return new Request(ORIGIN + path, { method, ...init });
}

beforeEach(() => {
  resetManifest();
});

describe("api", () => {
  it("answers a recorded GET with its times moved to now", async () => {
    const res = await handle(req("GET", "/api/v1/stats/traces?b=2&a=1"), await site());
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ at: "2026-12-17T09:59:59.000Z", n: NOW });
    expect(res.headers.get("Cache-Control")).toBe("no-store");
    expect(res.headers.get("X-Frame-Options")).toBe("DENY");
    expect(res.headers.get("Content-Security-Policy")).toContain("default-src 'none'");
  });

  it("plays the next frame later", async () => {
    const d = await site();
    const res = await handle(req("GET", "/api/v1/stats/traces?a=1&b=2"), { ...d, now: () => NOW + 2000 });
    expect(await res.json()).toEqual({ frame: 2 });
  });

  it("gives an item the same times in its list and its detail, never in the future", async () => {
    const at = async (path: string, now: number): Promise<number> => {
      const res = await handle(req("GET", path), { ...(await site()), now: () => now });
      return Date.parse(((await res.json()) as { at: string }).at) - NOW;
    };
    // A row does not move in a frame.
    expect(await at("/api/v1/stats/traces?a=1&b=2", NOW + 1999)).toBe(-1000);
    expect(await at("/api/v1/item/1", NOW)).toBe(-1000);
    expect(await at("/api/v1/item/1", NOW + 3000)).toBe(-1000);
    // Item 2 came in frame 1: in frame 0 it is from the loop before.
    expect(await at("/api/v1/item/2", NOW + 2000)).toBe(1500);
    expect(await at("/api/v1/item/2", NOW + 4000)).toBe(1500);
    for (const lost of [3, 4]) {
      expect((await handle(req("GET", `/api/v1/item/${String(lost)}`), await site())).status).toBe(404);
    }
  });

  it("answers a recorded POST and a HEAD", async () => {
    const d = await site();
    const res = await handle(req("POST", "/api/v1/captures/diff", { body: '{"a":1}' }), d);
    expect(await res.json()).toEqual({ diff: true });
    const head = await handle(req("HEAD", "/api/v1/stats/traces?a=1&b=2"), d);
    expect(head.status).toBe(200);
  });

  it("refuses what was not recorded", async () => {
    const d = await site();
    expect((await handle(req("GET", "/api/v1/other"), d)).status).toBe(404);
    expect((await handle(req("GET", "/livez"), d)).status).toBe(404);
    for (const method of ["POST", "PUT", "DELETE"]) {
      const res = await handle(req(method, "/api/v1/settings", { body: "{}" }), d);
      expect(res.status).toBe(403);
      expect(res.headers.get(REFUSED_HEADER)).toBe("1");
      expect(await res.json()).toEqual({ error: RECORDED });
    }
    // The OpAMP agents and the Kafka receiver cannot be changed.
    for (const path of ["/api/v1/opamp/agents/a/restart", "/api/v1/opamp/agents/a/config", "/api/v1/receivers/kafka"]) {
      expect((await handle(req("POST", path, { body: "{}" }), d)).status).toBe(403);
      expect((await handle(req("PUT", path, { body: "{}" }), d)).status).toBe(403);
    }
  });

  it("gives 404 when the answer file is missing", async () => {
    expect((await handle(req("GET", "/api/v1/lost"), await site())).status).toBe(404);
  });

  it("refuses a large body", async () => {
    const d = await site();
    const big = "x".repeat(MAX_BODY + 1);
    expect((await handle(req("POST", "/api/v1/captures/diff", { body: big }), d)).status).toBe(413);
    const lying = req("POST", "/api/v1/captures/diff", { body: "{}", headers: { "Content-Length": "999999" } });
    expect((await handle(lying, d)).status).toBe(413);
    // A chunked body has no Content-Length.
    let sent = 0;
    const stream = new ReadableStream<Uint8Array>({
      pull(c) {
        sent += 1024;
        c.enqueue(new Uint8Array(1024));
        if (sent > 10 * MAX_BODY) {
          c.close();
        }
      },
    });
    const chunked = new Request(ORIGIN + "/api/v1/captures/diff", {
      method: "POST",
      body: stream,
      duplex: "half",
    } as RequestInit);
    expect((await handle(chunked, d)).status).toBe(413);
    expect(sent).toBeLessThan(2 * MAX_BODY);
  });

  it("loads the manifest once, and again after an error", async () => {
    const seen: string[] = [];
    const d = await site(seen);
    await handle(req("GET", "/api/v1/stats/traces?a=1&b=2"), d);
    await handle(req("GET", "/api/v1/stats/traces?a=1&b=2"), d);
    expect(seen.filter((p) => p === MANIFEST_PATH)).toHaveLength(1);

    resetManifest();
    const broken = deps({});
    await expect(handle(req("GET", "/api/v1/x"), broken)).rejects.toThrow("no manifest");
    const res = await handle(req("GET", "/api/v1/stats/traces?a=1&b=2"), d);
    expect(res.status).toBe(200);
  });
});

describe("pages", () => {
  it("adds the demo bar and the app's CSP to the page", async () => {
    const d = await site();
    for (const path of ["/", "/index.html"]) {
      const res = await handle(req("GET", path), d);
      expect(await res.text()).toBe("BANNER");
      expect(res.headers.get("Content-Security-Policy")).toBe(CSP);
      expect(res.headers.get("Strict-Transport-Security")).toContain("max-age");
    }
  });

  it("gives the User-Agent of the visitor to the demo bar", async () => {
    const res = await handle(req("GET", "/", { headers: { "User-Agent": "Macintosh" } }), await site());
    expect(await res.text()).toBe("BANNER Macintosh");
  });

  it("uses the strict CSP when there is no manifest", async () => {
    const d = deps({ "/index.html": new Response("<html>", { headers: { "Content-Type": "text/html" } }) });
    const res = await handle(req("GET", "/"), d);
    expect(res.headers.get("Content-Security-Policy")).toContain("default-src 'none'");
  });

  it("serves other files without cookies", async () => {
    const res = await handle(req("GET", "/assets/app.js"), await site());
    expect(await res.text()).toBe("js");
    expect(res.headers.get("Set-Cookie")).toBeNull();
    expect(res.headers.get("Cache-Control")).toBeNull();
  });

  it("serves the demo bar style", async () => {
    const res = await handle(req("GET", BANNER_PATH), await site());
    expect(await res.text()).toBe(BANNER_CSS);
    expect(res.headers.get("Content-Type")).toContain("text/css");
  });

  it("serves the notice script of refused changes", async () => {
    const res = await handle(req("GET", NOTICE_PATH), await site());
    expect(await res.text()).toBe(NOTICE_JS);
    expect(res.headers.get("Content-Type")).toContain("text/javascript");
    expect(NOTICE_JS).toContain(`res.headers.get("${REFUSED_HEADER}")`);
    expect(RECORDED.startsWith(RECORDED_START)).toBe(true);
    expect(NOTICE_JS).toContain('"/api/v1/compose/from-capture"');
  });

  it("does not mark a missing view as a refused change", async () => {
    const res = await handle(req("GET", "/api/v1/lost"), await site());
    expect(res.headers.get(REFUSED_HEADER)).toBeNull();
  });

  it("answers /auth/me with no user", async () => {
    expect((await handle(req("GET", "/auth/me"), await site())).status).toBe(204);
  });

  it("refuses other methods", async () => {
    const d = await site();
    expect((await handle(req("PATCH", "/api/v1/x", { body: "{}" }), d)).status).toBe(405);
    expect((await handle(req("POST", "/index.html", { body: "{}" }), d)).status).toBe(405);
  });
});

describe("assetHeaders", () => {
  it("gives the security headers to every file", () => {
    const h = assetHeaders();
    expect(h.startsWith("/*\n")).toBe(true);
    expect(h).toContain("  X-Content-Type-Options: nosniff");
    expect(h).toContain("  Content-Security-Policy: default-src 'none'");
  });
});

describe("item time window", () => {
  const page = JSON.stringify({
    items: [
      { seq: 2, captured: "@@T0@@" },
      { seq: 1, captured: "@@T-60000@@" },
    ],
    next_before: 1,
    total: 2,
  });
  async function items(): Promise<Deps> {
    const m: Manifest = {
      csp: CSP,
      ...FRAMES,
      routes: {
        [await requestKey("GET", new URL(ORIGIN + "/api/v1/captures/tail-logs/items?limit=200"), "")]: [
          "items.json",
          "items.json",
        ],
      },
    };
    return deps({
      [MANIFEST_PATH]: () => new Response(JSON.stringify(m)),
      "/snap/items.json": () => new Response(page),
    });
  }

  it("cuts the recorded list to From..To", async () => {
    const from = new Date(NOW - 30_000).toISOString();
    const res = await handle(req("GET", `/api/v1/captures/tail-logs/items?limit=200&from=${from}`), await items());
    const got = (await res.json()) as { items: { seq: number }[]; next_before?: number };
    expect(got.items.map((i) => i.seq)).toEqual([2]);
    expect(got.next_before).toBeUndefined();
    const to = new Date(NOW - 30_000).toISOString();
    const old = await handle(req("GET", `/api/v1/captures/tail-logs/items?limit=200&to=${to}`), await items());
    expect(((await old.json()) as { items: { seq: number }[] }).items.map((i) => i.seq)).toEqual([1]);
  });

  it("leaves other requests as they are", () => {
    expect(itemWindow(new URL(ORIGIN + "/api/v1/captures/tail-logs/items?limit=200"))).toBeUndefined();
    expect(itemWindow(new URL(ORIGIN + "/api/v1/stats/traces?from=x"))).toBeUndefined();
    expect(itemWindow(new URL(ORIGIN + "/api/v1/captures/tail-logs/rows?from=x"))?.url.pathname).toBe(
      "/api/v1/captures/tail-logs/rows",
    );
  });
});

describe("rate limit", () => {
  it("answers 429 when the client has no requests left, and asks by its IP address", async () => {
    const clients: string[] = [];
    const d: Deps = { ...(await site()), allow: (c) => (clients.push(c), Promise.resolve(false)) };
    const res = await handle(
      req("GET", "/api/v1/stats/traces?a=1&b=2", { headers: { "CF-Connecting-IP": "203.0.113.7" } }),
      d,
    );
    expect(res.status).toBe(429);
    expect(res.headers.get("Retry-After")).toBe("60");
    expect(res.headers.get("Cache-Control")).toBe("no-store");
    expect(await res.json()).toEqual({ error: RATE_LIMITED });
    expect(clients).toEqual(["203.0.113.7"]);
  });

  it("serves the request when the client has requests left", async () => {
    const d: Deps = { ...(await site()), allow: () => Promise.resolve(true) };
    const res = await handle(req("GET", "/api/v1/stats/traces?a=1&b=2"), d);
    expect(res.status).toBe(200);
  });

  it("has the limit of wrangler.jsonc", () => {
    const cfg = readFileSync(fileURLToPath(new URL("../wrangler.jsonc", import.meta.url).href), "utf8");
    // Both demos have the limit, each with its own count.
    expect(cfg.split(`"simple": { "limit": ${RATE_LIMIT}, "period": 60 }`)).toHaveLength(3);
    const ids = [...cfg.matchAll(/"namespace_id": "(\d+)"/g)].map((m) => m[1]);
    expect(new Set(ids).size).toBe(2);
  });
});

describe("the old address", () => {
  it("goes to the standalone demo, with the path and the query", async () => {
    const seen: string[] = [];
    const res = await handle(new Request(`https://${OLD_HOST}/api/v1/items?a=1`), await site(seen));
    expect(res.status).toBe(301);
    expect(res.headers.get("Location")).toBe(`https://${STANDALONE_HOST}/api/v1/items?a=1`);
    expect(seen).toEqual([]);
  });

  it("does not redirect the new addresses", async () => {
    for (const host of [STANDALONE_HOST, "distributed.otel-swissknife.interesting.services"]) {
      const res = await handle(new Request(`https://${host}/`), await site());
      expect(res.status).toBe(200);
    }
  });

  it("has the hosts of wrangler.jsonc", () => {
    const cfg = readFileSync(fileURLToPath(new URL("../wrangler.jsonc", import.meta.url).href), "utf8");
    expect([...cfg.matchAll(/"pattern": "([^"]+)"/g)].map((m) => m[1])).toEqual([
      STANDALONE_HOST,
      OLD_HOST,
      "distributed.otel-swissknife.interesting.services",
    ]);
  });
});
