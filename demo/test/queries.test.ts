import { beforeEach, describe, expect, it } from "vitest";
import { type Deps, MANIFEST_PATH, handle, resetManifest } from "../src/handler";
import { REFUSED_HEADER } from "../src/notice";
import { type Resend, mergeResends } from "../src/queries";
import { type Manifest, requestKey } from "../src/snapshot";

const ORIGIN = "https://demo.example.com";
const NOW = Date.parse("2026-12-17T10:00:00.000Z");
const TRACE = "a".repeat(32);

const items = JSON.stringify({
  items: [
    { seq: 3, captured: "@@T0@@", service: "checkout", name: "PlaceOrder", trace_id: TRACE, status: "ok" },
    { seq: 2, captured: "@@T-1000@@", service: "payment", name: "Charge", error: true, status: "failed" },
    { seq: 1, captured: "@@T-60000@@", service: "payment", name: "Refund", request: { status: "ok" } },
  ],
  rate: 30,
  next_before: 1,
  total: 9,
});
const requests = JSON.stringify({
  requests: [{ id: 3, status: "ok" }, { id: 2, status: "failed" }, { id: 1, status: "ok" }],
});
const otlp = (n: number, signal = "traces"): Resend => ({ signal, items: 1, otlp: { resourceSpans: [{ n, at: `@@N${String(n)}@@` }] } });

// The recording: the key of each request and its file, and the files.
const RECORDED: [string, string, string, string[] | string][] = [
  ["GET", "/api/v1/captures/tail-traces/rows?limit=200", "", ["rows.json"]],
  ["GET", "/api/v1/captures/tail-traces/groups?limit=12", "", ["groups.json"]],
  ["GET", "/api/v1/requests/traces?limit=200", "", ["requests.json"]],
  ["GET", "/api/v1/captures/tail-traces/items/1", "", "0-0#0"],
  ["GET", "/api/v1/captures/tail-traces/items/2", "", "0-0#1"],
  ["GET", `/api/v1/traces/${TRACE}`, "", "0-0#2"],
  ["GET", "/api/v1/captures/tail-traces/items/9", "", "0-0#3"],
  ["GET", "/api/v1/captures/tail-traces/export", "", ["export.jsonl"]],
  ["GET", "/api/v1/captures/tail-traces/bundle?download=1", "", ["bundle.json"]],
  ["GET", "/api/v1/config?download=1", "", ["config.yaml"]],
  ["GET", "/metrics", "", ["metrics.txt"]],
  ["POST", "/api/v1/compose/from-capture", '{"capture":"tail-traces","all":true}', ["all.json"]],
];
const FILES: Record<string, string> = {
  "/snap/rows.json": items,
  "/snap/groups.json": '{"groups":[]}',
  "/snap/requests.json": requests,
  "/snap/pack-0-0.jsonl": '{"seq":1,"at":"@@T0@@"}\n{"seq":2}\n{"trace":1}\n{"seq":9}',
  "/snap/otlp-0-0.jsonl": [otlp(1), otlp(2), { traces: otlp(5), logs: otlp(6, "logs") }].map((v) => JSON.stringify(v)).join("\n") + "\n",
  "/snap/export.jsonl": '{"seq":1}\n',
  "/snap/bundle.json": '{"v":1}',
  "/snap/config.yaml": "ui: {}\n",
  "/snap/metrics.txt": "up 1\n",
  "/snap/all.json": JSON.stringify(otlp(7)),
};

async function deps(): Promise<Deps> {
  const routes: Manifest["routes"] = {};
  for (const [method, path, body, answer] of RECORDED) {
    routes[await requestKey(method, new URL(ORIGIN + path), body)] = answer;
  }
  const m: Manifest = {
    csp: "", frames: [0], length_ms: 4000, routes,
    signals: { "tail-traces": "traces", "tail-logs": "logs" },
  };
  const files: Record<string, string> = { ...FILES, [MANIFEST_PATH]: JSON.stringify(m) };
  return {
    asset: (p) => Promise.resolve(files[p] === undefined ? new Response("no", { status: 404 }) : new Response(files[p])),
    addBanner: (r) => r,
    now: () => NOW,
  };
}

const get = async (path: string): Promise<Response> => handle(new Request(ORIGIN + path), await deps());
const resend = async (body: unknown): Promise<Response> =>
  handle(
    new Request(ORIGIN + "/api/v1/compose/from-capture", {
      method: "POST",
      body: typeof body === "string" ? body : JSON.stringify(body),
    }),
    await deps(),
  );

beforeEach(resetManifest);

describe("filters of the item lists", () => {
  const seqs = async (query: string): Promise<number[]> => {
    const res = await get(`/api/v1/captures/tail-traces/rows?limit=200${query}`);
    expect(res.status).toBe(200);
    return ((await res.json()) as { items: { seq: number }[] }).items.map((i) => i.seq);
  };
  const ago = (ms: number): string => encodeURIComponent(new Date(NOW - ms).toISOString());

  it.each([
    ["", [3, 2, 1]],
    ["&q=CHARGE", [2]],
    ["&q=nothing", []],
    // The search does not look at the answer of the backend.
    ["&q=failed", []],
    ["&service=payment", [2, 1]],
    ["&service=payment&name=refund", [1]],
    ["&status=ok", [3, 1]],
    ["&errors=true", [2]],
    [`&trace_id=${TRACE}`, [3]],
    [`&from=${ago(30_000)}`, [3, 2]],
    [`&to=${ago(30_000)}`, [1]],
    [`&from=${ago(30_000)}&service=payment`, [2]],
  ])("cuts the recorded list for %j", async (query, want) => {
    expect(await seqs(query)).toEqual(want);
  });

  it("gives the rate of the rows that are left, and no next page", async () => {
    const page = (await (await get("/api/v1/captures/tail-traces/rows?limit=200&q=charge")).json()) as object;
    expect(page).toMatchObject({ rate: 10, total: 9 });
    expect(page).not.toHaveProperty("next_before");
  });

  it("gives the recorded groups, and 404 for a capture that is not there", async () => {
    expect(await (await get("/api/v1/captures/tail-traces/groups?limit=12&q=x")).json()).toEqual({ groups: [] });
    expect((await get("/api/v1/captures/other/rows?limit=200&q=x")).status).toBe(404);
  });
});

describe("the request lists", () => {
  it.each([
    ["?limit=2", [3, 2]],
    ["?limit=100&status=ok", [3, 1]],
    ["?status=failed", [2]],
  ])("cuts the recorded list for %s", async (query, want) => {
    const { requests } = (await (await get("/api/v1/requests/traces" + query)).json()) as { requests: { id: number }[] };
    expect(requests.map((r) => r.id)).toEqual(want);
  });
});

describe("Edit & resend", () => {
  const at = (n: number): string => (BigInt(NOW + n) * 1_000_000n).toString();
  const spans = async (body: unknown): Promise<unknown> => {
    const res = await resend(body);
    expect(res.status).toBe(200);
    const r = (await res.json()) as { items: number; signal: string; otlp: string };
    return { ...r, otlp: JSON.parse(r.otlp) as unknown };
  };

  it("gives one item, and joins more items, oldest first", async () => {
    expect(await spans({ capture: "tail-traces", seqs: [1] })).toEqual({
      signal: "traces", items: 1, otlp: { resourceSpans: [{ n: 1, at: at(1) }] },
    });
    expect(await spans({ capture: "tail-traces", seqs: [2, 1] })).toEqual({
      signal: "traces", items: 2, otlp: { resourceSpans: [{ n: 1, at: at(1) }, { n: 2, at: at(2) }] },
    });
  });

  it("gives the spans or the logs of a trace", async () => {
    expect(await spans({ capture: "tail-traces", trace_id: TRACE })).toMatchObject({ otlp: { resourceSpans: [{ n: 5 }] } });
    expect(await spans({ capture: "tail-logs", trace_id: TRACE })).toMatchObject({ signal: "logs" });
  });

  it("gives the recorded request of a complete capture", async () => {
    expect(await spans({ capture: "tail-traces", all: true })).toMatchObject({ otlp: { resourceSpans: [{ n: 7 }] } });
  });

  it.each([
    ["an item that is not in the recording", { capture: "tail-traces", seqs: [8] }],
    ["an item without its request", { capture: "tail-traces", seqs: [9] }],
    ["too many items", { capture: "tail-traces", seqs: Array.from({ length: 31 }, (_, i) => i) }],
    ["no items", { capture: "tail-traces", seqs: [] }],
    ["a bad seq", { capture: "tail-traces", seqs: ["x"] }],
    ["no capture", { seqs: [1] }],
    ["nothing", { capture: "tail-traces" }],
    ["the trace in a capture that is not there", { capture: "x", trace_id: TRACE }],
    ["no JSON", "{"],
  ])("refuses %s", async (_name, body) => {
    const res = await resend(body);
    expect(res.status).toBe(403);
    expect(res.headers.get(REFUSED_HEADER)).toBe("1");
  });

  it("does not join profiles", () => {
    expect(mergeResends([otlp(1, "profiles"), otlp(2, "profiles")])).toBeUndefined();
    expect(mergeResends([])).toBeUndefined();
  });
});

describe("downloads", () => {
  it.each([
    ["/api/v1/captures/tail-traces/export", "application/x-ndjson", "capture-tail-traces.jsonl", '{"seq":1}\n'],
    ["/api/v1/captures/tail-traces/bundle?download=1", "application/json", "bundle-tail-traces.json", '{"v":1}'],
    ["/api/v1/config?download=1", "application/yaml", "otel-swissknife.yaml", "ui: {}\n"],
  ])("gives %s as a file", async (path, type, name, text) => {
    const res = await get(path);
    expect(res.headers.get("Content-Type")).toBe(type);
    expect(res.headers.get("Content-Disposition")).toBe(`attachment; filename="${name}"`);
    expect(await res.text()).toBe(text);
  });

  it("gives the metrics as text", async () => {
    const res = await get("/metrics");
    expect(res.headers.get("Content-Type")).toContain("text/plain");
    expect(res.headers.get("Content-Disposition")).toBeNull();
    expect(await res.text()).toBe("up 1\n");
  });

  it("exports the picked items", async () => {
    const res = await get("/api/v1/captures/tail-traces/export?seq=2,1");
    expect(await res.text()).toBe(`{"seq":2}\n{"seq":1,"at":"${new Date(NOW).toISOString()}"}\n`);
    expect((await get("/api/v1/captures/tail-traces/export?seq=2,8")).status).toBe(404);
  });
});
