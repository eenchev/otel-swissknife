// Checks a recorded demo (docs/demo.md) like a visitor sees it: it serves
// OUT with the Worker handler on 127.0.0.1 and opens every page, tab, lens
// and Pipeline stage, each capture, and the first and the last item or agent
// of each list. It fails
// when a page shows the "Not available in the demo" notice or a red error
// box without a click on a change, or when a page or a detail asks for an
// answer that the recording does not have. Then it clicks each button
// that changes something (Apply, Save, Add, Edit and so on) on each page:
// a click must show the notice or change the page, and a refused change
// must show only the notice, never also a red box with the refusal text.
// It also uses the pages as a visitor does: a search, "Edit & resend" of an
// item, the downloads, older requests, and the send of a template.
//
//   OUT=dist npx tsx record/check.ts

import { readFile } from "node:fs/promises";
import { createServer } from "node:http";
import { extname, join, normalize } from "node:path";
import { chromium, type Locator, type Page } from "playwright";
import { BANNER_LINK, bannerHTML } from "../src/banner";
import { MANIFEST_PATH, handle } from "../src/handler";
import { NOTICE_SCRIPT, RECORDED_START } from "../src/notice";
import type { Manifest } from "../src/snapshot";

// The request of the capture list: the check opens each capture.
const CAPTURES = "GET /api/v1/captures";

const OUT = process.env.OUT ?? "dist";
const PORT = Number(process.env.CHECK_PORT ?? "8788");
const WORKERS = Number(process.env.CHECK_WORKERS ?? "6");
// CHECK_CLICKS=0 skips the clicks of the change buttons.
const CLICKS = process.env.CHECK_CLICKS !== "0";

const TYPES: Record<string, string> = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json",
  ".svg": "image/svg+xml",
};

async function asset(path: string): Promise<Response> {
  const file = join(OUT, normalize(path).replace(/^(\.\.[/\\])+/, ""));
  try {
    const body = await readFile(file);
    return new Response(body, { headers: { "Content-Type": TYPES[extname(file)] ?? "application/octet-stream" } });
  } catch {
    return new Response("not found", { status: 404 });
  }
}

// The Worker adds the bar with HTMLRewriter, which Node does not have.
async function addBannerText(res: Response, ua: string): Promise<Response> {
  const html = (await res.text())
    .replace("</head>", BANNER_LINK + NOTICE_SCRIPT + "</head>")
    .replace(/<body([^>]*)>/, `<body$1>${bannerHTML(ua)}`);
  return new Response(html, res);
}

/** captureRoutes are the item lists of the captures, which the Overview links to. */
async function captureRoutes(manifest: Manifest): Promise<string[]> {
  const file = join(OUT, "snap", manifest.routes[CAPTURES]?.[0] ?? "");
  // The tokens of times are no JSON: read the fields that the links need.
  const text = await readFile(file, "utf8");
  return [...text.matchAll(/"id":"([^"]+)","name":"[^"]*","signal":"(\w+)"/g)].map(
    ([, id = "", signal = ""]) => `#/${signal}?capture=${id}`,
  );
}

/** ROUTES are the pages to open, with their tabs, lenses and stages. */
export function routes(cluster: boolean): string[] {
  const out = [
    "#/overview",
    ...["traces", "metrics", "logs", "profiles"].map((s) => `#/composer?signal=${s}`),
    "#/composer?signal=traces&mode=replay",
    "#/collector",
    "#/agents",
    "#/settings",
    "#/traces?tab=spanmetrics",
    "#/profiles?tab=functions",
  ];
  if (cluster) {
    out.push("#/cluster");
    out.push(...["instances", "partitions", "telemetry", "settings"].map((t) => `#/cluster?tab=${t}`));
  } else {
    out.push("#/health", "#/health?tab=telemetry");
  }
  for (const st of ["receivers", "transforms", "sampling", "destinations", "simulate"]) {
    out.push(`#/pipeline?stage=${st}`);
  }
  const lenses = ["checks", "clock", "duplicates", "pii", "arrow", "contracts", "diff", "backends"];
  for (const s of ["traces", "metrics", "logs", "profiles"]) {
    out.push(`#/${s}?tab=captures`, `#/${s}?tab=requests`, `#/${s}?tab=breakdown`);
    out.push(...lenses.map((l) => `#/${s}?tab=insights&lens=${l}`));
  }
  return out;
}

// WRITE are the labels of the buttons that change something. The sweep
// also clicks each switch and the Response choice.
const WRITE =
  /^\+?\s*(Apply|Save|Set|Add|Edit|Delete|Remove|Start|Send|Reset|Clear|Test|Simulate|Stop|Enable|Disable|Replace|Import|Discard|Overwrite)\b/i;

// COMPUTE are the buttons that only calculate a result: the recording has
// their answers for a fresh page, so a click on one must not show the notice.
const COMPUTE = /^(Run simulation|Preview|Compare|Compare backends|Check contract)$/;

// MENU_WORKS are the actions of the ⋯ menus that the recording has an answer
// for. NO_CHANGE are the ones that do not show on the page: a file dialog,
// the downloads (use checks these), and Move up of the first step.
const MENU_WORKS = /^(Batches|Test|Edit & resend all|Replay|Columns…)$/;
const NO_CHANGE = /^(Import bundle|Export |Download|Move up)/;
const MENUS = 'main button[aria-haspopup="menu"]:visible:enabled';

// SAME are the buttons that change nothing on a fresh page: Reset of the
// Simulation loads the live pipeline, which the draft already is.
const SAME = new Set(["#/pipeline?stage=simulate Reset"]);

// ERRORS are the places where the app shows an error.
const ERRORS = '.banner.error, [role="alert"], .text-bad, .dim-err, .bad-text';

// A target is a control that changes something: a button by its label, or
// the nth switch (or primary/async choice) of the page.
interface Target {
  name: string;
  /** The control only calculates: the demo must not refuse it. */
  works?: boolean;
  /** The control is in the nth ⋯ menu of the page: open it first. */
  menu?: number;
  find: (page: Page) => Locator;
}

/** targets are the controls of the page that change something. */
async function targets(page: Page): Promise<Target[]> {
  const labels = await page
    .locator("main button:visible:enabled")
    .allInnerTexts()
    .then((ts) => ts.map((t) => t.trim()));
  const out: Target[] = [...new Set(labels.filter((l) => WRITE.test(l) || COMPUTE.test(l)))].map((l) => ({
    name: l,
    works: COMPUTE.test(l),
    find: (p) => p.locator("main button:visible:enabled", { hasText: l }).first(),
  }));
  const switches = await page.locator("main label:has(input.switch):visible").count();
  for (let i = 0; i < switches; i++) {
    out.push({
      name: `switch ${String(i + 1)}`,
      find: (p) => p.locator("main label:has(input.switch):visible").nth(i),
    });
  }
  for (const mode of ["primary", "async"]) {
    if ((await page.locator(`main .seg[aria-label="Response mode"] button:has-text("${mode}")`).count()) > 0) {
      out.push({
        name: `Response ${mode}`,
        find: (p) => p.locator(`main .seg[aria-label="Response mode"] button:has-text("${mode}")`).first(),
      });
    }
  }
  return out;
}

/** menuTargets are the actions of the ⋯ menus of the page, each one once. */
async function menuTargets(page: Page): Promise<Target[]> {
  const out = new Map<string, Target>();
  const menus = page.locator(MENUS);
  for (let i = 0; i < (await menus.count()); i++) {
    await menus.nth(i).click();
    for (const text of await page.getByRole("menuitem").allInnerTexts()) {
      const label = text.trim();
      if (!NO_CHANGE.test(label) && !out.has(label)) {
        out.set(label, {
          name: `⋯ ${label}`,
          works: MENU_WORKS.test(label),
          menu: i,
          find: (p) => p.getByRole("menuitem", { name: label, exact: true }),
        });
      }
    }
    await page.keyboard.press("Escape");
  }
  return [...out.values()];
}

/** Clicks is the count of the clicks of the sweep, and of the notices they showed. */
const clicks = { total: 0, notices: 0 };

/**
 * clickWrite clicks the target on a fresh page. It returns a problem, or ""
 * when the click shows the notice or changes the page. With the notice, no
 * red error may show (the notice is the only report of a refusal).
 */
async function clickWrite(page: Page, url: string, t: Target): Promise<string> {
  // A new hash alone keeps the page (and an open dialog): load it again.
  await page.goto("about:blank");
  await page.goto(url);
  await page.waitForTimeout(1500);
  if (t.menu !== undefined) {
    await page.locator(MENUS).nth(t.menu).click({ timeout: 3000 });
  }
  // A string: this file has no DOM types. It counts the elements that the
  // page adds after the click.
  await page.evaluate(`(() => {
    window.oskAdded = 0;
    new MutationObserver((ms) => {
      for (const m of ms) window.oskAdded += [...m.addedNodes].filter((n) => n instanceof Element).length;
    }).observe(document.body, { childList: true, subtree: true });
  })()`);
  const target = t.find(page);
  if ((await target.count()) === 0) {
    return "";
  }
  // A switch that flips is a change of the page too.
  const sw = target.locator("input.switch");
  const before = (await sw.count()) > 0 ? await sw.isChecked() : undefined;
  // force: the demo marks the controls that it refuses at once with
  // aria-disabled, and a visitor can still click them.
  await target.click({ timeout: 3000, force: true }).catch(() => undefined);
  await page.waitForTimeout(1200);
  clicks.total++;
  const notice = (await page.locator(".osk-demo-notice:not([hidden])").count()) > 0;
  if (notice) {
    clicks.notices++;
    if (t.works) {
      return `"${t.name}": the recording has no answer`;
    }
  }
  const added = await page.evaluate<number>("window.oskAdded");
  const flipped = before !== undefined && (await sw.isChecked()) !== before;
  // The red text in a list is the data: an item with an error.
  const errors = page.locator(ERRORS).filter({ visible: true });
  const data = await errors.and(page.locator("tr.clickable *")).allInnerTexts();
  for (const e of await errors.allInnerTexts()) {
    if ((notice && !data.includes(e)) || e.includes(RECORDED_START)) {
      return `"${t.name}": the notice and also the error "${e.slice(0, 80)}"`;
    }
  }
  return notice || added > 0 || flipped ? "" : `"${t.name}": the click does nothing`;
}

/** more waits until there are more than min of the elements, and gives a problem when there are not. */
async function more(l: Locator, min: number, what: string): Promise<string> {
  for (let i = 0; i < 25; i++) {
    if ((await l.count()) > min) {
      return "";
    }
    await l.page().waitForTimeout(200);
  }
  return `${what}: nothing shows`;
}

/** The downloads of a page answer with a file. */
async function downloads(page: Page, paths: string[]): Promise<string> {
  for (const path of paths) {
    const res = await page.request.get(`http://127.0.0.1:${String(PORT)}/api/v1${path}`);
    if (!res.ok() || !res.headers()["content-disposition"] || (await res.body()).length < 100) {
      return `download ${path}: ${String(res.status())}, or no file`;
    }
  }
  return "";
}

/** useItems searches in a list, opens an item in the Composer, and downloads the capture. */
async function useItems(page: Page, signal: string): Promise<string> {
  await page.getByPlaceholder("Search text in items").fill("payment");
  await page.waitForTimeout(1500);
  const rows = page.locator("tr.clickable");
  const none = await more(rows, 0, "search");
  if (none) {
    return none;
  }
  await rows.first().click();
  await page.waitForTimeout(1000);
  await page.getByRole("button", { name: "Edit & resend", exact: true }).click();
  const capture = `/captures/tail-${signal}`;
  return (
    (await more(page.getByText("Edit & resend captured data"), 0, "Edit & resend")) ||
    (await downloads(page, [`${capture}/export`, `${capture}/bundle?download=1`, "/config?download=1"]))
  );
}

/** useRequests loads the older requests. */
async function useRequests(page: Page): Promise<string> {
  const rows = page.locator("tr.clickable");
  const button = page.getByRole("button", { name: /^Load \d+ older/ });
  if ((await button.count()) === 0) {
    return ""; // a short recording has few requests
  }
  const before = await rows.count();
  await button.click();
  return more(rows, before, "older requests");
}

/** useComposer sends the template of the page to a destination. */
async function useComposer(page: Page): Promise<string> {
  await page.locator("label.field", { hasText: /^\s*Target/ }).getByRole("combobox").click();
  await page.locator('.listbox [role=option][data-value="backend"]').click();
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Send", exact: true }).click();
  return more(page.getByRole("heading", { name: /^Send #/ }), 0, "send");
}

/** use does what a visitor does on the page. It gives a problem, or "". */
async function use(page: Page, route: string): Promise<string> {
  const [, signal = ""] = /^#\/(\w+)\?tab=captures$/.exec(route) ?? [];
  if (signal) {
    return useItems(page, signal);
  }
  if (route.endsWith("?tab=requests")) {
    return useRequests(page);
  }
  return /^#\/composer\?signal=\w+$/.test(route) ? useComposer(page) : "";
}

async function main(): Promise<void> {
  const server = createServer((req, res) => {
    void (async () => {
      const chunks: Buffer[] = [];
      for await (const c of req) {
        chunks.push(c as Buffer);
      }
      const body = chunks.length > 0 ? Buffer.concat(chunks) : undefined;
      const request = new Request(`http://127.0.0.1:${String(PORT)}${req.url ?? "/"}`, {
        method: req.method,
        headers: req.headers as Record<string, string>,
        body: req.method === "GET" || req.method === "HEAD" ? undefined : body,
      });
      let banner: Promise<Response> | undefined;
      const out = await handle(request, {
        asset,
        addBanner: (r, ua) => {
          banner = addBannerText(r.clone(), ua);
          return r;
        },
        now: () => Date.now(),
      });
      const final = banner ? await banner : out;
      const headers = Object.fromEntries(out.headers.entries());
      res.writeHead(final.status, headers);
      res.end(Buffer.from(await final.arrayBuffer()));
    })();
  });
  await new Promise<void>((r) => server.listen(PORT, "127.0.0.1", r));
  const browser = await chromium.launch({ channel: process.env.PW_CHANNEL });
  const problems: string[] = [];
  // WORKERS pages check the routes at the same time. A page opens a route
  // once and checks it, then opens the first item and checks the detail.
  // CHECK_ONLY (a regular expression) checks only the routes that match.
  const only = new RegExp(process.env.CHECK_ONLY ?? "");
  // The recording of the distributed demo has the cluster API of Main.
  const manifest = JSON.parse(await readFile(join(OUT, MANIFEST_PATH), "utf8")) as Manifest;
  const all = [...routes("GET /api/v1/cluster" in manifest.routes), ...(await captureRoutes(manifest))];
  const queue = all.filter((r) => only.test(r));
  const worker = async (): Promise<void> => {
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    let missing: string[] = [];
    // where is the route, and the button of the sweep, for a page error.
    let where = "";
    page.on("response", (r) => {
      const path = new URL(r.url()).pathname;
      // The item stream is never recorded: the UI then polls the rows.
      if (r.status() === 404 && path.startsWith("/api/") && !path.endsWith("/stream")) {
        missing.push(r.request().method() + " " + r.url().replace(/^https?:\/\/[^/]+/, ""));
      }
    });
    page.on("pageerror", (e) => problems.push(`${where}: page error: ${String(e)}`));
    const check = async (where: string): Promise<void> => {
      if ((await page.locator(".osk-demo-notice:not([hidden])").count()) > 0) {
        problems.push(`${where}: the demo notice shows without a change`);
      }
      for (const t of await page.locator(".banner.error:visible").allInnerTexts()) {
        problems.push(`${where}: error box "${t}"`);
      }
      for (const m of new Set(missing)) {
        problems.push(`${where}: not in the recording: ${m}`);
      }
      missing = [];
    };
    for (let route = queue.shift(); route !== undefined; route = queue.shift()) {
      missing = [];
      where = route;
      await page.goto(`http://127.0.0.1:${String(PORT)}/${route}`);
      await page.waitForTimeout(2000);
      await check(route);
      const rows = page.locator("tr.clickable");
      for (const row of [rows.first(), rows.last()]) {
        if ((await row.count()) > 0) {
          // A list can change before the click: the next row takes its place.
          await row.click({ timeout: 5000 }).catch(() => undefined);
          await page.waitForTimeout(1200);
          await check(route + " (detail)");
        }
      }
      await page.goto("about:blank");
      await page.goto(`http://127.0.0.1:${String(PORT)}/${route}`);
      await page.waitForTimeout(1500);
      const failed = await use(page, route).catch((e: unknown) => String(e).split("\n")[0] ?? "");
      if (failed) {
        problems.push(`${route}: ${failed}`);
      }
      await check(route + " (use)");
      if (!CLICKS) {
        continue;
      }
      const url = `http://127.0.0.1:${String(PORT)}/${route}`;
      await page.goto("about:blank");
      await page.goto(url);
      await page.waitForTimeout(1500);
      for (const t of [...(await targets(page)), ...(await menuTargets(page))]) {
        if (SAME.has(`${route} ${t.name}`)) {
          continue;
        }
        where = `${route} "${t.name}"`;
        const p = await clickWrite(page, url, t);
        if (p) {
          problems.push(`${route}: ${p}`);
        }
      }
      await page.goto("about:blank");
    }
    await page.close();
  };
  await Promise.all(Array.from({ length: WORKERS }, worker));
  await browser.close();
  server.close();
  if (problems.length > 0) {
    console.error(problems.join("\n"));
    process.exit(1);
  }
  console.log(
    `checked ${String(all.length)} routes: no notice, no error box, no missing answer; ` +
      `${String(clicks.total)} clicks on changes, ${String(clicks.notices)} with the notice, none with a second report`,
  );
}

await main();
