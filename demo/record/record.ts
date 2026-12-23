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

import { mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { chromium, type Page } from "playwright";
import { prettyJSON } from "../../web/src/lib/json";
import { EXAMPLES } from "../../web/src/lib/processors";
import { MANIFEST_PATH, assetHeaders } from "../src/handler";
import { DOWNLOAD_MAX, REQUESTS_MAX, RESEND, downloadType } from "../src/queries";
import { LINKED_AT_S, type LoadSpec, WAVE_STEP_S, linked, otlpRequests, waveLoads } from "../src/seed";
import {
  AGENTS,
  FRAME_MS,
  agentIds,
  agentPath,
  type Manifest,
  encode,
  flamePath,
  itemPath,
  itemSeqs,
  lastPage,
  listCapture,
  PACK,
  packEntry,
  packed,
  requestKey,
  sha256,
  tokenize,
  tracePath,
  withoutItems,
  withoutOpAMPClient,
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
  /** An answer that the recorder already has (addSends, addDownloads). */
  value?: unknown;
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
      // The sender shows on the Traffic view: a name in place of "node".
      const headers = { "Content-Type": "application/json", "User-Agent": "demo-load" };
      fetch(url, { method: "POST", headers, body: r.body })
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
  for (const spec of waveLoads(step, t)) {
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
  RESEND,
];

const SEND = "/api/v1/compose/send";

// The item stream (server-sent events) never ends: the demo has none, and
// the UI polls the rows instead (docs/item-feed.md).
const isRecorded = (method: string, path: string): boolean =>
  (method === "GET" && !path.endsWith("/stream")) || (method === "POST" && COMPUTE.includes(path));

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
  // First with the choices of a fresh page, as a visitor clicks them, then
  // with a choice in each list.
  await clickEach(page, done, `fresh ${route}`);
  await fillSelects(page);
  await pickStartCapture(page, done);
  await clickEach(page, done, route);
}

async function clickEach(page: Page, done: Set<string>, route: string): Promise<void> {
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

/** Opens each agent of the Agents page: its config gets a lint. */
async function clickAgents(page: Page): Promise<void> {
  const rows = page.locator("tr.clickable");
  for (let i = 0; i < (await rows.count()); i++) {
    await rows.nth(i).click();
    await sleep(1000);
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
        const req = {
          method: r.method(),
          path: url.pathname + url.search,
          body: r.postData() ?? "",
        };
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
    if (route === "#/agents") {
      await clickAgents(tab);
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
      const req = {
        method: "GET",
        path: `/api/v1/compose/template?signal=${signal}&kind=${kind}`,
        body: "",
      };
      reqs.set(`${req.method} ${req.path} ${req.body}`, req);
    }
  }
}

/**
 * Adds the item list of each capture (a click on a capture of the Overview
 * opens it) and the flame graph of each profiles capture. It returns the
 * signal of each capture.
 */
async function addCaptures(reqs: Map<string, Req>): Promise<Map<string, string>> {
  const res = await fetch(BASE + "/api/v1/captures");
  if (!res.ok) {
    throw new Error(`captures: ${res.status}`);
  }
  const { captures } = (await res.json()) as { captures: { id: string; signal: string }[] };
  const add = (path: string): void => {
    reqs.set(`GET ${path} `, { method: "GET", path, body: "" });
  };
  for (const { id, signal } of captures) {
    add(`/api/v1/captures/${encodeURIComponent(id)}/rows?limit=200`);
    if (signal === "profiles") {
      add(flamePath(id));
    }
  }
  const live = (id: string): number => (id.startsWith("tail-") ? 0 : 1);
  return new Map(captures.toSorted((a, b) => live(a.id) - live(b.id)).map((c) => [c.id, c.signal]));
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
      const req = {
        method: "GET",
        path: `/api/v1/stats/${signal}/history?range=${range}&top=20`,
        body: "",
      };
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
    const req = {
      method: "GET",
      path: `/api/v1/cardinality/metric?name=${encodeURIComponent(m.name)}`,
      body: "",
    };
    reqs.set(`${req.method} ${req.path} ${req.body}`, req);
  }
}

/** Adds a POST that only calculates an answer. */
function addPost(reqs: Map<string, Req>, path: string, body: unknown): void {
  const req = { method: "POST", path, body: JSON.stringify(body) };
  reqs.set(`${req.method} ${req.path} ${req.body}`, req);
}

/**
 * Adds the checks that the crawler does not pick: the Collector configs that
 * it saw, for each Collector release, and each example line of a new filter
 * or transform step, for each signal and context.
 */
async function addLints(reqs: Map<string, Req>): Promise<void> {
  const get = async <T>(path: string): Promise<T> => (await (await fetch(BASE + "/api/v1" + path)).json()) as T;
  const { distributions } = await get<{ distributions: { name: string; versions: string[] }[] }>(
    "/lint/collector/targets",
  );
  const lint = "/api/v1/lint/collector";
  const generated = await Promise.all(
    [...reqs.values()]
      .filter((r) => r.path.startsWith("/api/v1/collector-config"))
      .map(async (r) => (await get<{ yaml: string }>(r.path.slice("/api/v1".length))).yaml),
  );
  const seen = [...reqs.values()].filter((r) => r.path === lint).map((r) => (JSON.parse(r.body) as { config: string }).config);
  for (const config of new Set([...generated, ...seen])) {
    for (const { name: distribution, versions } of distributions) {
      for (const version of versions) {
        addPost(reqs, lint, { config, target: { distribution, version } });
      }
    }
  }
  const { contexts } = await get<{ contexts: Record<string, string[]> }>("/processors");
  for (const [type, examples] of Object.entries(EXAMPLES)) {
    for (const [signal, list] of Object.entries(contexts)) {
      for (const context of list) {
        for (const exprs of [[], ...examples.map((e) => [e.line])]) {
          addPost(reqs, "/api/v1/lint/ottl", { type, signal, context, exprs });
        }
      }
    }
  }
}

/** The paths of one ingestor on Main (web/src/lib/features.ts, ofIngestor). */
const OF_INGESTOR = [
  "/receivers",
  "/processors",
  "/sampling",
  "/destinations",
  "/pipeline/simulate/draft",
  "/collector-config",
];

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
  const dests = await get<{ destinations: { config: { name: string } }[] }>("/destinations");
  const names = (dests?.destinations ?? []).map((d) => d.config.name);
  const batches = names.map((name) => `/destinations/${name}/batches`);
  batches.forEach(add);
  // Test connection: a black hole has nothing to connect to, and says so.
  const tests = names.map((name) => `/api/v1/destinations/${name}/test`);
  const addTest = (path: string): void => {
    reqs.set(`POST ${path} `, { method: "POST", path, body: "" });
  };
  tests.forEach(addTest);
  // The complete list of requests: the Worker cuts the others from it.
  for (const signal of ["traces", "metrics", "logs", "profiles"]) {
    add(`/requests/${signal}?limit=${String(REQUESTS_MAX)}`);
  }
  ["/config?download=1", "/config/file/download"].forEach(add);
  reqs.set("GET /metrics ", { method: "GET", path: "/metrics", body: "" });
  const page = await get<{ instances: { instance_id: string; role: string }[] }>("/cluster/instances?current=true");
  if (!page) {
    return; // The standalone role has no cluster.
  }
  for (const { instance_id: id, role } of page.instances) {
    if (role !== "main") {
      OF_INSTANCE.forEach((p) => add(`${p}?instance=${id}`));
      add(`/config?instance=${id}&download=1`);
    }
    if (role !== "ingestor") {
      continue;
    }
    [...OF_INGESTOR, ...batches].forEach((p) => add(`${p}?instance=${id}`));
    tests.forEach((p) => addTest(`${p}?instance=${id}`));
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

/**
 * Sends each Composer template to each target, as the Send button does with
 * a template that the visitor did not change (sendBody in
 * web/src/pages/sendOptions.tsx). The list of the sends then has them all.
 */
async function addSends(rec: Recorder, reqs: Map<string, Req>): Promise<void> {
  const get = async <T>(path: string): Promise<T> => (await rec.peek({ method: "GET", path, body: "" })) as T;
  const { destinations } = await get<{ destinations: { config: { name: string } }[] }>("/api/v1/destinations");
  const targets = [
    ...destinations.map(({ config }) => ({ route: "direct", target: { destination: config.name } })),
    { route: "proxy", target: undefined },
  ];
  for (const req of [...reqs.values()].filter((r) => r.path.startsWith("/api/v1/compose/template?"))) {
    const { otlp } = await get<{ otlp: string }>(req.path);
    for (const { route, target } of targets) {
      const body = JSON.stringify({
        signal: new URL(BASE + req.path).searchParams.get("signal"),
        otlp: prettyJSON(otlp),
        route,
        repeat: 1,
        origin: "composer",
        edits: { shift_to_now: false, new_ids: false },
        target,
      });
      const key = `POST ${SEND} ${body}`;
      if (!reqs.has(key)) {
        const send = { method: "POST", path: SEND, body };
        reqs.set(key, { ...send, value: await rec.peek(send) });
      }
    }
  }
}

/**
 * Adds the downloads of each capture and its items as a request to resend
 * (Start from, in the Composer), with the newest items only: the Worker has
 * little time for a request.
 */
async function addDownloads(rec: Recorder, reqs: Map<string, Req>, captures: Iterable<string>): Promise<void> {
  for (const capture of captures) {
    const path = `/api/v1/captures/${encodeURIComponent(capture)}`;
    const seqs = itemSeqs(await rec.peek({ method: "GET", path: `${path}/rows?limit=${String(DOWNLOAD_MAX)}`, body: "" }));
    if (seqs.length === 0) {
      continue;
    }
    const add = async (key: Req, real: Partial<Req>): Promise<void> => {
      const value = await rec.peek({ ...key, ...real });
      if (value !== undefined) {
        reqs.set(`${key.method} ${key.path} ${key.body}`, { ...key, value });
      }
    };
    const get = (p: string): Req => ({ method: "GET", path: path + p, body: "" });
    await Promise.all([
      add(get("/export"), get(`/export?seq=${seqs.join(",")}`)),
      add(get("/bundle?download=1"), get(`/bundle?download=1&limit=${String(DOWNLOAD_MAX)}`)),
      add(
        { method: "POST", path: RESEND, body: JSON.stringify({ capture, all: true }) },
        { body: JSON.stringify({ capture, seqs }) },
      ),
    ]);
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

/**
 * DETAIL_WORKERS is how many details the recorder gets at the same time. They
 * run next to the frames, and must leave time for the answers of a frame.
 */
const DETAIL_WORKERS = 12;

/**
 * urgency sorts the details: first the items of the live tails, which keep an
 * item only for a short time, and the oldest item first.
 */
function urgency(path: string): number {
  const seq = Number(/\/items\/(\d+)$/.exec(path)?.[1] ?? "Infinity");
  return path.includes("/tail-") ? seq : seq + Number.MAX_SAFE_INTEGER;
}

/**
 * fileText is the text of an answer in its file: JSON with tokens for the
 * times. A download keeps its own text; the lines of an export are JSON.
 */
function fileText(path: string, value: unknown, at: number): string {
  const file = downloadType(new URL(BASE + path));
  if (file?.type === "application/x-ndjson") {
    const lines = String(value).trimEnd().split("\n");
    return lines.map((l) => encode(tokenize(JSON.parse(l), at)) + "\n").join("");
  }
  return file && typeof value === "string" ? value : encode(tokenize(value, at));
}

class Recorder {
  /** The start of each frame (Unix ms). */
  readonly starts: number[] = [];
  private readonly frames: Record<string, string[]> = {};
  private readonly details: { frame: number; path: string; value: unknown; otlp: unknown }[] = [];
  private readonly written = new Set<string>();
  /** The details that the app did not have any more. */
  readonly lost = new Set<string>();
  /** The capture of each file with an item list. */
  private readonly lists = new Map<string, string>();

  /** @param signals the signal of each capture, the live tails first */
  constructor(private readonly signals: Map<string, string>) {}

  /** The answer of a request, or undefined when the app refuses it. */
  private async answer(req: Req): Promise<{ value: unknown } | undefined> {
    if (req.value !== undefined) {
      return { value: req.value };
    }
    const send = () =>
      fetch(BASE + req.path, {
        method: req.method,
        body: req.body === "" ? undefined : req.body,
        headers: req.body === "" ? {} : { "Content-Type": "application/json" },
      });
    let res = await send();
    // 409: the app does one compare of backends at a time.
    for (let i = 0; i < 20 && res.status === 409; i++) {
      await sleep(500);
      res = await send();
    }
    if (!res.ok) {
      return undefined;
    }
    // A YAML answer (/config) becomes a JSON string: the UI gets the same text.
    const json = res.headers.get("Content-Type")?.startsWith("application/json");
    if (req.path === RESEND) {
      // The request as an object: its times get tokens too.
      const answer = (await res.json()) as { otlp: string };
      return { value: { ...answer, otlp: JSON.parse(answer.otlp) as unknown } };
    }
    return { value: json ? withoutOpAMPClient(req.path, await res.json()) : await res.text() };
  }

  /** The answer of a request, without a record of it. */
  async peek(req: Req): Promise<unknown> {
    return (await this.answer(req))?.value;
  }

  /** Records the answer of one request in the newest frame. */
  async record(req: Req): Promise<unknown> {
    const frame = this.starts.length - 1;
    const got = await this.answer(req);
    if (!got) {
      return undefined;
    }
    const capture = listCapture(req.path);
    const value = capture === undefined ? got.value : lastPage(got.value);
    const text = fileText(req.path, value, this.starts[frame] ?? 0);
    const file = (await sha256(text)).slice(0, 20) + ".json";
    if (capture !== undefined && itemSeqs(value).length > 0) {
      this.lists.set(file, decodeURIComponent(capture));
    }
    if (!this.written.has(file)) {
      this.written.add(file);
      await write("/snap/" + file, text);
    }
    const key = await requestKey(req.method, new URL(BASE + req.path), req.body);
    const files = (this.frames[key] ??= []);
    // A frame with no answer keeps the answer of the frame before it.
    while (files.length < frame) {
      files.push(files.at(-1) ?? file);
    }
    files[frame] = file;
    return got.value;
  }

  /** Gets the answers that do not change, of the paths that the frame shows first. */
  async recordDetails(frame: number, paths: string[]): Promise<void> {
    const todo = paths.toSorted((a, b) => urgency(a) - urgency(b)).values();
    const worker = async (): Promise<void> => {
      for (const path of todo) {
        const [got, otlp] = await Promise.all([this.answer({ method: "GET", path, body: "" }), this.otlpOf(path)]);
        if (got) {
          this.details.push({ frame, path, value: got.value, otlp });
        } else {
          this.lost.add(path);
        }
      }
    };
    await Promise.all(Array.from({ length: DETAIL_WORKERS }, worker));
  }

  /** The OTLP request of an item, or of the spans and the logs of a trace; null when there is none. */
  private async otlpOf(path: string): Promise<unknown> {
    const get = async (body: object): Promise<unknown> =>
      (await this.answer({ method: "POST", path: RESEND, body: JSON.stringify(body) }))?.value;
    const [, capture, seq] = /^\/api\/v1\/captures\/([^/]+)\/items\/(\d+)$/.exec(path) ?? [];
    if (capture) {
      return get({ capture: decodeURIComponent(capture), seqs: [Number(seq)] });
    }
    const trace = /^\/api\/v1\/traces\/([0-9a-f]{32})$/.exec(path)?.[1];
    if (!trace) {
      return undefined;
    }
    // An older trace is only in a capture with a filter.
    const first = async (signal: string): Promise<unknown> => {
      for (const [capture] of [...this.signals].filter(([, s]) => s === signal)) {
        const found = await get({ capture, trace_id: trace });
        if (found) {
          return found;
        }
      }
      return undefined;
    };
    const [traces, logs] = await Promise.all([first("traces"), first("logs")]);
    return { traces, logs };
  }

  /** Writes the packs of the details, and returns the entry of each request key. */
  private async writeDetails(): Promise<Record<string, string>> {
    const entries: Record<string, string> = {};
    for (const [frame, details] of Map.groupBy(this.details, (d) => d.frame)) {
      for (const [n, { path }] of details.entries()) {
        entries[await requestKey("GET", new URL(BASE + path), "")] = packEntry(frame, n);
      }
      for (let n = 0; n < details.length; n += PACK) {
        const lines = (part: (d: (typeof details)[number]) => unknown): string =>
          details
            .slice(n, n + PACK)
            .map((d) => (part(d) === undefined ? "" : encode(tokenize(part(d), this.starts[0] ?? 0))))
            .join("\n");
        const { file, otlp } = packed(packEntry(frame, n));
        await write(file, lines((d) => d.value));
        await write(otlp, lines((d) => d.otlp));
      }
    }
    return entries;
  }

  /** Removes the rows of the lost details from the lists: a visitor cannot open them. */
  async dropLost(): Promise<void> {
    for (const [file, capture] of this.lists) {
      const text = await readFile(join(OUT, "snap", file), "utf8");
      const left = withoutItems(text, capture, this.lost);
      if (left !== text) {
        await write("/snap/" + file, left);
      }
    }
  }

  /** The manifest of the frames until the time end. */
  async manifest(csp: string, end: number): Promise<Manifest> {
    const first = this.starts[0] ?? 0;
    for (const files of Object.values(this.frames)) {
      while (files.length < this.starts.length) {
        files.push(files.at(-1) ?? "");
      }
    }
    return {
      csp,
      frames: this.starts.map((t) => t - first),
      length_ms: end - first,
      signals: Object.fromEntries(this.signals),
      routes: { ...(await this.writeDetails()), ...this.frames },
    };
  }
}

/** The paths that a frame shows first: the full item, the trace and the flame graph of each row. */
function detailPaths(req: Req, value: unknown, signals: Map<string, string>): string[] {
  const id = listCapture(req.path);
  if (id === undefined) {
    return [];
  }
  // The list has short rows: the detail of an item is its own request.
  const seqs = itemSeqs(value);
  return [
    ...seqs.map((seq) => itemPath(id, seq)),
    ...(signals.get(id) === "profiles" ? seqs.map((seq) => flamePath(id, seq)) : []),
    ...traceIds(value).map(tracePath),
  ];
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

/** The trace ids in an answer of an item list. */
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
  await addLints(reqs);
  const signals = await addCaptures(reqs);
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
  const rec = new Recorder(signals);
  await addSends(rec, reqs);
  const seen = new Set<string>();
  const newDetails = (answers: { req: Req; value: unknown }[]): string[] => {
    const all = new Set(answers.flatMap(({ req, value }) => detailPaths(req, value, signals)));
    const paths = [...all].filter((p) => !seen.has(p));
    paths.forEach((p) => seen.add(p));
    return paths;
  };
  // The oldest rows go away during the first frame: get their details before it.
  const lists = [...reqs.values()].filter((req) => listCapture(req.path) !== undefined);
  const before = await Promise.all(lists.map(async (req) => ({ req, value: await rec.peek(req) })));
  await rec.recordDetails(0, newDetails(before));
  await addDownloads(rec, reqs, signals.keys());
  // The details of a frame come after the next frame starts: then a trace is
  // complete, and each item has the results of its destinations.
  let late: string[] = [];
  let details = Promise.resolve();
  let end = 0;
  for (let f = 0; f < FRAMES; f++) {
    const t = Date.now();
    rec.starts.push(t);
    const shown = late;
    details = details.then(() => rec.recordDetails(f - 1, shown));
    // All requests of a frame at the same time, so they agree. The answers of
    // the buttons (POST) take long, and the downloads are large: the first
    // frame has them for all frames.
    const now = [...reqs.values()].filter((req) => f === 0 || (req.method === "GET" && !downloadType(new URL(BASE + req.path))));
    const values = await Promise.all(now.map(async (req) => ({ req, value: await rec.record(req) })));
    // The detail of each agent, in each frame: the agents change.
    const agents = values.flatMap(({ req, value }) => (req.path === AGENTS ? agentIds(value) : []));
    await Promise.all(agents.map((id) => rec.record({ method: "GET", path: agentPath(id), body: "" })));
    late = newDetails(values);
    await sleep(Math.max(0, t + FRAME_MS - Date.now()));
    end = Date.now();
  }
  await details;
  await rec.recordDetails(FRAMES - 1, late);
  driving = false;
  await driver;
  await rec.dropLost();
  const manifest = await rec.manifest(csp, end);
  await write(MANIFEST_PATH, JSON.stringify(manifest));
  await write("/_headers", assetHeaders());
  const slowest = Math.max(...manifest.frames.map((at, i) => (manifest.frames[i + 1] ?? manifest.length_ms) - at));
  console.log(
    `recorded ${FRAMES} frames (the slowest ${slowest} ms), ${Object.keys(manifest.routes).length} requests, ${seen.size} details, ${rec.lost.size} lost`,
  );
}

await main();
