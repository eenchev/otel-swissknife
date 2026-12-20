// Checks a recorded demo (docs/demo.md) like a visitor sees it: it serves
// OUT with the Worker handler on 127.0.0.1 and opens every page, tab, lens
// and Pipeline stage, and the first item or agent of each list. It fails
// when a page shows the "Not available in the demo" notice or a red error
// box without a click on a change, or when a page or a detail asks for an
// answer that the recording does not have.
//
//   OUT=dist npx tsx record/check.ts

import { readFile } from "node:fs/promises";
import { createServer } from "node:http";
import { extname, join, normalize } from "node:path";
import { chromium } from "playwright";
import { BANNER_LINK, bannerHTML } from "../src/banner";
import { handle } from "../src/handler";
import { NOTICE_SCRIPT } from "../src/notice";

const OUT = process.env.OUT ?? "dist";
const PORT = Number(process.env.CHECK_PORT ?? "8788");
const WORKERS = Number(process.env.CHECK_WORKERS ?? "6");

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

/** ROUTES are the pages to open, with their tabs, lenses and stages. */
export function routes(): string[] {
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
  const queue = routes();
  const worker = async (): Promise<void> => {
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    let missing: string[] = [];
    page.on("response", (r) => {
      const path = new URL(r.url()).pathname;
      // The item stream is never recorded: the UI then polls the rows.
      if (r.status() === 404 && path.startsWith("/api/") && !path.endsWith("/stream")) {
        missing.push(r.request().method() + " " + r.url().replace(/^https?:\/\/[^/]+/, ""));
      }
    });
    page.on("pageerror", (e) => problems.push("page error: " + String(e)));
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
      await page.goto(`http://127.0.0.1:${String(PORT)}/${route}`);
      await page.waitForTimeout(2000);
      await check(route);
      const row = page.locator("tr.clickable").first();
      if ((await row.count()) > 0) {
        await row.click();
        await page.waitForTimeout(1200);
        await check(route + " (detail)");
      }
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
  console.log(`checked ${String(routes().length)} routes: no notice, no error box, no missing answer`);
}

await main();
