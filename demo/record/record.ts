// Records the demo (docs/demo.md). It needs a running otel-swissknife with
// demo/config.yaml at OSK_URL. It starts the synthetic load, clicks through
// each page and tab of the UI in a headless browser to learn the API
// requests of the UI, then records the answers of these requests for FRAMES
// frames. It writes the UI files, the answers and snap/manifest.json to OUT.
//
//   OSK_URL=http://127.0.0.1:8080 OUT=dist npx tsx record/record.ts
//
// For the distributed demo, OSK_URL is Main, and OTLP_URLS has the OTLP/HTTP
// addresses of the ingestors (with commas): the load goes to them in turn.

import { mkdir, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { chromium, type Page } from "playwright";
import { MANIFEST_PATH, assetHeaders } from "../src/handler";
import { LINKED_AT_S, type LoadSpec, WAVE_STEP_S, linked, otlpRequests, waveLoads } from "../src/seed";
import {
  AGENTS,
  FRAME_MS,
  agentIds,
  agentPath,
  type Manifest,
  PROFILES,
  encode,
  flamePath,
  itemPath,
  itemSeqs,
  listCapture,
  requestKey,
  sha256,
  tokenize,
} from "../src/snapshot";

const BASE = process.env.OSK_URL ?? "http://127.0.0.1:8080";
const OTLP_URLS = (process.env.OTLP_URLS ?? "").split(",").filter((u: string) => u !== "");
const OUT = process.env.OUT ?? "dist";
const WARMUP_S = Number(process.env.WARMUP_S ?? "60");
const FRAMES = Number(process.env.FRAMES ?? "30");

// Buttons that only read or compute: the crawler clicks them to learn
// their requests. Nothing that deletes, resets or saves.
const ACTIONS = [
  "Compare",
  "Preview",
  "Regenerate",
  "Simulate",
  "Run simulation",
  "Run the draft",
  "Copy the live steps",
  "Check contract",
  "Compare backends",
  "Edit and resend",
];

interface Req {
  method: string;
  path: string;
  body: string;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function write(path: string, data: string | Uint8Array): Promise<void> {
  const file = join(OUT, path);
  await mkdir(dirname(file), { recursive: true });
  await writeFile(file, data);
}

let sent = 0;

/** Sends a run to the ingestors, one after the other, and does not wait for its end. */
function sendLoad(spec: LoadSpec): void {
  for (const r of otlpRequests(spec, Date.now())) {
    setTimeout(() => {
      const url = OTLP_URLS[sent++ % OTLP_URLS.length] + r.path;
      fetch(url, { method: "POST", headers: { "Content-Type": "application/json" }, body: r.body })
        .then(async (res) => {
          if (!res.ok) {
            console.warn(`${url}: ${res.status} ${await res.text()}`);
          }
        })
        .catch((e: unknown) => console.warn(`${url}: ${String(e)}`));
    }, r.at);
  }
}

async function startLoad(spec: LoadSpec): Promise<void> {
  if (OTLP_URLS.length > 0) {
    sendLoad(spec);
    return;
  }
  const res = await fetch(BASE + "/api/v1/loads", { method: "POST", body: JSON.stringify(spec) });
  if (!res.ok) {
    throw new Error(`load ${spec.signal}: ${res.status} ${await res.text()}`);
  }
}

// startLoads starts the wave runs of a step, then (after they stop) the
// linked trace and logs.
async function startLoads(step: number): Promise<void> {
  const t = Date.now();
  for (const spec of waveLoads(step)) {
    await startLoad(spec);
  }
  await sleep(Math.max(0, t + LINKED_AT_S * 1000 - Date.now()));
  for (const spec of linked(Date.now())) {
    await startLoad(spec);
  }
}

let driving = true;

/** Starts the runs of each step until the recording ends. */
async function drive(): Promise<void> {
  const t0 = Date.now();
  for (let step = 1; driving; step++) {
    await sleep(Math.max(0, t0 + step * WAVE_STEP_S * 1000 - Date.now()));
    // A late step only loses a little data: keep going.
    await startLoads(step).catch((e: unknown) => console.warn(String(e)));
  }
}

/** Starts the loads. It gives the driver back in an object: an async
 * function would wait for a promise that it returns. */
async function seed(): Promise<{ driver: Promise<void> }> {
  await startLoads(0);
  const driver = drive();
  // A reload puts an event mark on the rate chart of every signal.
  const res = await fetch(BASE + "/api/v1/config/reload", { method: "POST" });
  if (!res.ok) {
    throw new Error(`reload: ${res.status} ${await res.text()}`);
  }
  return { driver };
}

// The writes that only compute an answer. The crawler blocks every other
// write, so the recording never changes the proxy.
const COMPUTE = [
  "/api/v1/captures/diff",
  "/api/v1/contracts/check",
  "/api/v1/compare",
  "/api/v1/traces/spanmetrics",
  "/api/v1/lint/collector",
  "/api/v1/lint/ottl",
  "/api/v1/sampling/simulate",
  "/api/v1/processors/preview",
  "/api/v1/pipeline/simulate",
  "/api/v1/compose/from-capture",
];

// The item stream (server-sent events) never ends: the demo has none, and
// the UI polls the rows instead (docs/item-feed.md).
const isRecorded = (method: string, path: string): boolean =>
  (method === "GET" && !path.endsWith("/stream")) || (method === "POST" && COMPUTE.includes(path));

/** DETAILS is how many items of each list a frame records the detail of. */
const DETAILS = 40;

/** Picks the first choice in each empty Select (web/src/components/select.tsx), so the actions have input. */
async function fillSelects(page: Page): Promise<void> {
  const selects = page.locator(".card button[role=combobox]");
  const n = await selects.count();
  for (let i = 0; i < n; i++) {
    const s = selects.nth(i);
    if (!(await s.isVisible()) || !(await s.isEnabled())) {
      continue;
    }
    await s.click();
    const cur = await page.locator('.listbox [aria-selected="true"]').getAttribute("data-value");
    const first = page.locator('.listbox [role=option]:not([data-value=""]):not([aria-disabled])').first();
    if (cur === "" && (await first.count()) > 0) {
      // A DOM click: in app 0.0.9 a list that opens above its button can be off screen.
      // A poll can redraw the list between the count and the click: then skip it.
      await first.dispatchEvent("click", undefined, { timeout: 3000 }).catch(() => undefined);
    } else {
      await page.keyboard.press("Escape");
    }
    await closeList(page, s);
  }
}

/** Closes a list that stayed open, so it does not cover the next Select. */
async function closeList(page: Page, s: ReturnType<Page["locator"]>): Promise<void> {
  const list = page.locator(".listbox");
  if ((await list.count()) > 0 && (await list.first().isVisible())) {
    await s.dispatchEvent("click");
    await sleep(100);
  }
}

/**
 * Loads a capture into the Compose editor once, from its Start from picker
 * (app 0.1.5 and newer; older apps have the Resend tab and its button).
 */
async function pickStartCapture(page: Page, done: Set<string>): Promise<void> {
  const start = page.locator('button[role=combobox][aria-label="Start from"]').first();
  if (done.has("start from") || (await start.count()) === 0 || !(await start.isVisible())) {
    return;
  }
  done.add("start from");
  await start.click();
  const cap = page.locator('.listbox [role=option][data-value^="c:"]:not([aria-disabled])').first();
  if ((await cap.count()) > 0) {
    await cap.dispatchEvent("click");
    await sleep(1500);
  } else {
    await page.keyboard.press("Escape");
  }
}

async function clickActions(page: Page, done: Set<string>, route: string): Promise<void> {
  await fillSelects(page);
  await pickStartCapture(page, done);
  for (const action of ACTIONS) {
    const b = page.locator(`.card button:text-is("${action}")`).first();
    const label = `action ${action} ${route} ${page.url()}`;
    if (done.has(label) || (await b.count()) === 0 || !(await b.isVisible()) || !(await b.isEnabled())) {
      continue;
    }
    done.add(label);
    await b.click();
    await sleep(1500);
  }
}

/** Clicks each segment button of the page once, and the actions of each view. */
async function clickTabs(page: Page, route: string): Promise<void> {
  const done = new Set<string>();
  await clickActions(page, done, route);
  for (let i = 0; i < 80; i++) {
    const buttons = page.locator(".seg button");
    const n = await buttons.count();
    let clicked = false;
    for (let j = 0; j < n && !clicked; j++) {
      const b = buttons.nth(j);
      const label = `${route} ${(await b.innerText()).trim()}`;
      if (done.has(label) || !(await b.isVisible()) || !(await b.isEnabled())) {
        continue;
      }
      done.add(label);
      await b.click();
      await sleep(1500);
      await clickActions(page, done, route);
      clicked = true;
    }
    if (!clicked) {
      return;
    }
  }
}

// The links that lead to the pages and views to crawl.
// .top-config is the top bar of app 0.1.4 and older; the newer sidebar has those links.
// .cog-links are the links of the settings cog menu (app 0.1.6 and newer).
const LINKS =
  "#nav-pages a, .top-config a, .signal-chips a, .lens-list a, .pipeline-stages a, .page-tabs a, .cog-links a";

/** Opens the settings cog menu (app 0.1.6 and newer), so its links can be read. */
async function openCog(tab: Page): Promise<void> {
  const cog = tab.locator('button[aria-label="Settings menu"]');
  if ((await cog.count()) > 0) {
    await cog.click();
    await sleep(200);
  }
}

/** Closes the settings cog menu, so it does not cover the page. */
async function closeCog(tab: Page): Promise<void> {
  if ((await tab.locator(".cog-links").count()) > 0) {
    await tab.keyboard.press("Escape");
    await sleep(100);
  }
}
const CONCURRENCY = 6;

/** Clicks through the UI and returns the API requests it made, and the files. */
async function crawl(): Promise<{ reqs: Map<string, Req>; files: Set<string>; csp: string }> {
  // PW_CHANNEL=chrome uses the installed Chrome: no browser download.
  const browser = await chromium.launch({ channel: process.env.PW_CHANNEL || undefined });
  const context = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const reqs = new Map<string, Req>();
  const files = new Set<string>(["/index.html", "/logo.svg"]);
  await context.route("**/*", (route) => {
    const r = route.request();
    const url = new URL(r.url());
    if (url.pathname.startsWith("/api/") && !isRecorded(r.method(), url.pathname)) {
      return route.abort();
    }
    return route.continue();
  });
  context.on("request", (r) => {
    const url = new URL(r.url());
    if (url.origin !== new URL(BASE).origin) {
      return;
    }
    if (url.pathname.startsWith("/api/")) {
      if (isRecorded(r.method(), url.pathname)) {
        const req = { method: r.method(), path: url.pathname + url.search, body: r.postData() ?? "" };
        reqs.set(`${req.method} ${req.path} ${req.body}`, req);
      }
    } else if (url.pathname !== "/" && !url.pathname.startsWith("/auth/")) {
      files.add(url.pathname);
    }
  });
  const page = await context.newPage();
  const first = await page.goto(BASE + "/");
  const csp = (await first?.allHeaders())?.["content-security-policy"] ?? "";
  await sleep(2000);
  await page.close();
  // Each route in its own tab, a few at a time. A route adds the links that
  // it shows (the sidebar, the signal chips, the Insights lenses), so each
  // view of each signal is crawled once.
  const seen = new Set<string>(["#/overview"]);
  const todo = ["#/overview"];
  const visit = async (route: string): Promise<void> => {
    const tab = await context.newPage();
    await tab.goto(BASE + "/" + route);
    await sleep(2500);
    await openCog(tab);
    const links = await tab.locator(LINKS).evaluateAll((as) => as.map((a) => a.getAttribute("href") ?? ""));
    await closeCog(tab);
    for (const l of links) {
      if (l.startsWith("#/") && !seen.has(l)) {
        seen.add(l);
        todo.push(l);
      }
    }
    await clickTabs(tab, route);
    await tab.close();
  };
  const workers = Array.from({ length: CONCURRENCY }, async () => {
    // A worker waits a little for the links of the routes that are open.
    for (let idle = 0; idle < 20; idle++) {
      const route = todo.shift();
      if (route === undefined) {
        await sleep(500);
        continue;
      }
      idle = 0;
      await visit(route);
    }
  });
  await Promise.all(workers);
  console.log(`crawled ${seen.size} routes`);
  await browser.close();
  return { reqs, files, csp };
}

/**
 * Adds the Composer template of each signal and kind. The crawler does not
 * pick templates, but the Send page of each signal shows them.
 */
async function addTemplates(reqs: Map<string, Req>): Promise<void> {
  const res = await fetch(BASE + "/api/v1/compose/templates");
  if (!res.ok) {
    throw new Error(`templates: ${res.status}`);
  }
  const kinds = (await res.json()) as Record<string, string[]>;
  for (const [signal, list] of Object.entries(kinds)) {
    for (const kind of ["", ...list]) {
      const req = { method: "GET", path: `/api/v1/compose/template?signal=${signal}&kind=${kind}`, body: "" };
      reqs.set(`${req.method} ${req.path} ${req.body}`, req);
    }
  }
}

/**
 * addGroups adds the largest groups of each item list (web/src/pages/fastFeed.tsx),
 * and the rows and groups of each group as a filter (a click on a group). The UI
 * asks for them only while the list is too fast, so the crawl may miss them.
 */
async function addGroups(reqs: Map<string, Req>): Promise<void> {
  const add = (path: string): void => {
    reqs.set(`GET ${path} `, { method: "GET", path, body: "" });
  };
  const ids = new Set([...reqs.values()].map((r) => listCapture(r.path)).filter((id) => id !== undefined));
  for (const id of ids) {
    const base = `/api/v1/captures/${encodeURIComponent(id)}`;
    add(`${base}/groups?limit=12`);
    const res = await fetch(BASE + `${base}/groups?limit=12`);
    const { groups } = res.ok ? ((await res.json()) as { groups?: { service: string; name: string }[] }) : {};
    for (const g of groups ?? []) {
      const f = new URLSearchParams({ service: g.service, name: g.name }).toString();
      add(`${base}/groups?limit=12&${f}`);
      add(`${base}/rows?limit=200&${f}`);
    }
  }
}

/**
 * Adds the data flow of each signal (the Signal filter of the Overview map
 * asks for it, and the crawler does not pick filters) and the data of the
 * capture filter form of each signal.
 */
function addMapSignals(reqs: Map<string, Req>): void {
  for (const signal of ["traces", "metrics", "logs", "profiles"]) {
    // The capture filter form (+ New capture filter) asks for the fields, the
    // operators and the attribute values of its signal.
    for (const path of [
      `/api/v1/map?signal=${signal}`,
      `/api/v1/meta/${signal}`,
      `/api/v1/stats/${signal}/attributes`,
    ]) {
      reqs.set(`GET ${path} `, { method: "GET", path, body: "" });
    }
  }
}

/**
 * Adds the stats history of each signal and time range: the range control of
 * the rate chart asks for it (web/src/lib/statsRange.ts), and the crawler does
 * not pick ranges.
 */
function addHistory(reqs: Map<string, Req>): void {
  for (const signal of ["traces", "metrics", "logs", "profiles"]) {
    for (const range of ["1h", "24h", "7d", "30d"]) {
      const req = { method: "GET", path: `/api/v1/stats/${signal}/history?range=${range}&top=20`, body: "" };
      reqs.set(`${req.method} ${req.path} ${req.body}`, req);
    }
  }
}

/**
 * Adds the detail of each metric of the cardinality report: a click on a
 * metric of the Breakdown view asks for it.
 */
async function addCardinality(reqs: Map<string, Req>): Promise<void> {
  const res = await fetch(BASE + "/api/v1/cardinality");
  if (!res.ok) {
    throw new Error(`cardinality: ${res.status}`);
  }
  const { metrics } = (await res.json()) as { metrics: { name: string }[] };
  for (const m of metrics) {
    const req = { method: "GET", path: `/api/v1/cardinality/metric?name=${encodeURIComponent(m.name)}`, body: "" };
    reqs.set(`${req.method} ${req.path} ${req.body}`, req);
  }
}

/** The paths of one ingestor on Main (web/src/lib/features.ts, ofIngestor). */
const OF_INGESTOR = ["/receivers", "/processors", "/sampling", "/destinations", "/pipeline/simulate/draft", "/collector-config"];

/** The paths of each other process on Main: its config and its own metrics and logs. */
const OF_INSTANCE = ["/config", "/self-metrics", "/self-telemetry"];

/**
 * Adds the batches of each destination (its Batches button), and on Main
 * the views that the crawler does not pick: the filters of the Cluster page,
 * and the pipeline, the settings and the history of each ingestor.
 */
async function addPicks(reqs: Map<string, Req>): Promise<void> {
  const add = (path: string): void => {
    reqs.set(`GET /api/v1${path} `, { method: "GET", path: "/api/v1" + path, body: "" });
  };
  const get = async <T>(path: string): Promise<T | undefined> => {
    const res = await fetch(BASE + "/api/v1" + path);
    return res.ok ? ((await res.json()) as T) : undefined;
  };
  const dests = await get<{ destinations: { name: string }[] }>("/destinations");
  const batches = (dests?.destinations ?? []).map((d) => `/destinations/${d.name}/batches`);
  batches.forEach(add);
  const page = await get<{ instances: { instance_id: string; role: string }[] }>("/cluster/instances?current=true");
  if (!page) {
    return; // The standalone role has no cluster.
  }
  for (const { instance_id: id, role } of page.instances) {
    if (role !== "main") {
      OF_INSTANCE.forEach((p) => add(`${p}?instance=${id}`));
    }
    if (role !== "ingestor") {
      continue;
    }
    [...OF_INGESTOR, ...batches].forEach((p) => add(`${p}?instance=${id}`));
    add(`/cluster/settings/${id}`);
    for (const signal of ["traces", "metrics", "logs", "profiles"]) {
      for (const range of ["1h", "24h", "7d", "30d"]) {
        add(`/stats/${signal}/history?range=${range}&top=20&instance=${id}`);
      }
    }
  }
  for (const role of ["", "main", "ingestor", "analyzer"]) {
    for (const health of ["", "up", "stale", "offline"]) {
      for (const current of ["", "true"]) {
        const picked = Object.entries({ role, health, current }).filter(([, v]) => v !== "");
        add(`/cluster/instances?${new URLSearchParams([["offset", "0"], ["limit", "50"], ...picked]).toString()}`);
      }
    }
  }
}

/** Saves the UI files, and the chunks that the scripts load later. */
async function saveFiles(files: Set<string>): Promise<void> {
  const todo = [...files];
  const seen = new Set(todo);
  while (todo.length > 0) {
    const path = todo.pop()!;
    const res = await fetch(BASE + (path === "/index.html" ? "/" : path));
    if (!res.ok) {
      throw new Error(`file ${path}: ${res.status}`);
    }
    const data = new Uint8Array(await res.arrayBuffer());
    await write(path, data);
    if (path.endsWith(".js") || path.endsWith(".html")) {
      for (const m of new TextDecoder().decode(data).matchAll(/assets\/[A-Za-z0-9._-]+\.(?:js|css)/g)) {
        const p = "/" + m[0];
        if (!seen.has(p)) {
          seen.add(p);
          todo.push(p);
        }
      }
    }
  }
}

class Recorder {
  readonly routes: Record<string, string[]> = {};
  private readonly written = new Set<string>();

  /** Records the answer of one request at the time t. */
  async record(req: Req, t: number): Promise<unknown> {
    const res = await fetch(BASE + req.path, {
      method: req.method,
      body: req.body === "" ? undefined : req.body,
      headers: req.body === "" ? {} : { "Content-Type": "application/json" },
    });
    if (!res.ok) {
      return undefined;
    }
    // A YAML answer (/config) becomes a JSON string: the UI gets the same text.
    const json = res.headers.get("Content-Type")?.startsWith("application/json");
    const value: unknown = json ? await res.json() : await res.text();
    const text = encode(tokenize(value, t));
    const file = (await sha256(text)).slice(0, 20) + ".json";
    if (!this.written.has(file)) {
      this.written.add(file);
      await write("/snap/" + file, text);
    }
    const key = await requestKey(req.method, new URL(BASE + req.path), req.body);
    (this.routes[key] ??= []).push(file);
    return value;
  }
}

/**
 * Fails when the demo feed (cmd/demofeed) is not there: the OpAMP agents
 * must be connected and the Kafka receiver must have data.
 */
async function checkFeed(): Promise<void> {
  const agents = await (await fetch(BASE + AGENTS)).json();
  const requests = await (await fetch(BASE + "/api/v1/requests/logs")).text();
  if (agentIds(agents).length === 0 || !requests.includes('"kafka"')) {
    throw new Error("no OpAMP agents or no Kafka data: is demofeed running?");
  }
}

/** The trace ids in an answer of a traces item list. */
function traceIds(value: unknown): string[] {
  const items = (value as { items?: { trace_id?: string; traceId?: string }[] } | undefined)?.items ?? [];
  return items.map((i) => i.trace_id ?? i.traceId ?? "").filter((id) => /^[0-9a-f]{32}$/.test(id));
}

async function main(): Promise<void> {
  const seeded = Date.now();
  const { driver } = await seed();
  await sleep(5000);
  const { reqs, files, csp } = await crawl();
  await addTemplates(reqs);
  addMapSignals(reqs);
  addHistory(reqs);
  await addPicks(reqs);
  await addGroups(reqs);
  console.log(`crawled: ${reqs.size} API requests, ${files.size} files`);
  await saveFiles(files);
  // The crawl is part of the warm-up: wait only for the rest of it.
  const left = seeded + WARMUP_S * 1000 - Date.now();
  console.log(`warming up ${Math.max(0, Math.round(left / 1000))} s more`);
  await sleep(Math.max(0, left));
  await checkFeed();
  // After the warm-up: the own metrics of the proxy come each 30 s, and the
  // Breakdown view lists them too.
  await addCardinality(reqs);
  const rec = new Recorder();
  const traces = new Set<string>();
  const profiles = new Set<number>();
  const details = new Set<string>();
  const isList = (path: string): boolean => ["tail-traces", "tail-logs"].includes(listCapture(path) ?? "");
  for (let f = 0; f < FRAMES; f++) {
    const t = Date.now();
    // All requests of a frame at the same time, so they agree.
    const values = await Promise.all([...reqs.values()].map(async (req) => ({ req, value: await rec.record(req, t) })));
    const ids = values.flatMap(({ req, value }) => (isList(req.path) ? traceIds(value) : []));
    const fresh = [...new Set(ids)].filter((id) => !traces.has(id));
    for (const id of fresh) {
      traces.add(id);
    }
    const seqs = values.flatMap(({ req, value }) => (listCapture(req.path) === PROFILES ? itemSeqs(value) : []));
    // The list has short rows: the detail of an item is its own request.
    const items = values.flatMap(({ req, value }) => {
      const id = listCapture(req.path);
      return id
        ? itemSeqs(value)
            .slice(0, DETAILS)
            .map((seq) => itemPath(id, seq))
        : [];
    });
    const newItems = [...new Set(items)].filter((p) => !details.has(p));
    for (const p of newItems) {
      details.add(p);
    }
    const newSeqs = [...new Set(seqs)].filter((seq) => !profiles.has(seq));
    for (const seq of newSeqs) {
      profiles.add(seq);
    }
    // The detail of each agent, in each frame: the agents change.
    const agents = values.flatMap(({ req, value }) => (req.path === AGENTS ? agentIds(value) : []));
    await Promise.all([
      ...fresh.map((id) => rec.record({ method: "GET", path: "/api/v1/traces/" + id, body: "" }, t)),
      ...agents.map((id) => rec.record({ method: "GET", path: agentPath(id), body: "" }, t)),
      ...newSeqs.map((seq) => rec.record({ method: "GET", path: flamePath(seq), body: "" }, t)),
      ...newItems.map((path) => rec.record({ method: "GET", path, body: "" }, t)),
    ]);
    await sleep(Math.max(0, t + FRAME_MS - Date.now()));
  }
  driving = false;
  await driver;
  const manifest: Manifest = { csp, routes: rec.routes };
  await write(MANIFEST_PATH, JSON.stringify(manifest));
  await write("/_headers", assetHeaders());
  console.log(
    `recorded ${FRAMES} frames, ${Object.keys(rec.routes).length} requests, ${traces.size} traces, ${details.size} item details, ${profiles.size} profile flame graphs`,
  );
}

await main();
