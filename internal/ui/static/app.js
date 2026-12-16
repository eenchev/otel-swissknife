// OTEL swissknife web UI. Preact + htm, no build step.
import { h, render } from "preact";
import { useState, useEffect, useRef, useCallback } from "preact/hooks";
import htm from "htm";

const html = htm.bind(h);
const SIGNALS = ["traces", "metrics", "logs"];
const SIGNAL_TITLES = { traces: "Traces", metrics: "Metrics", logs: "Logs" };

// ---------- helpers ----------

async function api(path, opts = {}) {
  const res = await fetch("/api/v1" + path, {
    headers: opts.body ? { "Content-Type": "application/json" } : {},
    ...opts,
    body: opts.body ? JSON.stringify(opts.body) : undefined,
  });
  const text = await res.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch { data = { error: text }; }
  if (!res.ok) {
    const e = new Error((data && data.error) || res.statusText);
    e.status = res.status;
    throw e;
  }
  return data;
}

function fmtNum(n, digits = 1) {
  if (n == null || isNaN(n)) return "–";
  const abs = Math.abs(n);
  if (abs >= 1e9) return (n / 1e9).toFixed(digits) + "G";
  if (abs >= 1e6) return (n / 1e6).toFixed(digits) + "M";
  if (abs >= 1e4) return (n / 1e3).toFixed(digits) + "k";
  if (Number.isInteger(n)) return n.toLocaleString();
  return n.toFixed(abs < 10 ? 2 : 1);
}
function fmtBytes(n) {
  if (!n) return "0 B";
  const u = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return (i === 0 ? n : n.toFixed(1)) + " " + u[i];
}
function fmtTime(t) {
  if (!t) return "–";
  const d = new Date(t);
  return d.toLocaleTimeString([], { hour12: false }) + "." + String(d.getMilliseconds()).padStart(3, "0");
}
function ago(t) {
  if (!t) return "never";
  const s = (Date.now() - new Date(t).getTime()) / 1000;
  if (s < 2) return "just now";
  if (s < 60) return Math.round(s) + "s ago";
  if (s < 3600) return Math.round(s / 60) + "m ago";
  return Math.round(s / 3600) + "h ago";
}

// usePoll calls fn now and every `ms` while `active`. Returns [data, error, reload].
function usePoll(fn, deps, ms = 2000, active = true) {
  const [data, setData] = useState(null);
  const [error, setError] = useState(null);
  const fnRef = useRef(fn);
  fnRef.current = fn;
  const load = useCallback(async () => {
    try { setData(await fnRef.current()); setError(null); } catch (e) { setError(e.message); }
  }, []);
  useEffect(() => {
    load();
    if (!active) return;
    const id = setInterval(load, ms);
    return () => clearInterval(id);
  }, [...deps, active]);
  return [data, error, load];
}

function useHash() {
  const [hash, setHash] = useState(location.hash.slice(1) || "/");
  useEffect(() => {
    const on = () => setHash(location.hash.slice(1) || "/");
    addEventListener("hashchange", on);
    return () => removeEventListener("hashchange", on);
  }, []);
  return hash;
}

const Pill = ({ state, children }) => html`<span class="pill ${state}">${children || state}</span>`;

// ---------- theme ----------

function ThemeToggle() {
  const [theme, setTheme] = useState(localStorage.getItem("osk-theme") || "auto");
  const set = (t) => {
    setTheme(t);
    if (t === "auto") { localStorage.removeItem("osk-theme"); delete document.documentElement.dataset.theme; }
    else { localStorage.setItem("osk-theme", t); document.documentElement.dataset.theme = t; }
  };
  return html`<div class="seg" role="group" aria-label="Theme">
    ${["auto", "light", "dark"].map((t) => html`<button class=${theme === t ? "on" : ""} onClick=${() => set(t)}>${t}</button>`)}
  </div>`;
}

// ---------- chart ----------
// Single-series line+area over time with a crosshair tooltip.

function niceMax(v) {
  if (v <= 0) return 1;
  const p = Math.pow(10, Math.floor(Math.log10(v)));
  for (const m of [1, 2, 2.5, 5, 10]) if (m * p >= v) return m * p;
  return 10 * p;
}

function TimeChart({ points: all, value, unit, height = 160, compact = false, label }) {
  const [hover, setHover] = useState(null);
  const points = all.slice(0, -1); // the current second is still filling up
  const W = 800, H = height;
  const padL = compact ? 0 : 44, padR = 8, padT = 8, padB = compact ? 2 : 20;
  const vals = points.map(value);
  const max = niceMax(Math.max(...vals, 0));
  const n = Math.max(points.length - 1, 1);
  const x = (i) => padL + (i / n) * (W - padL - padR);
  const y = (v) => padT + (1 - v / max) * (H - padT - padB);
  const line = vals.map((v, i) => `${i ? "L" : "M"}${x(i).toFixed(1)},${y(v).toFixed(1)}`).join("");
  const area = line + `L${x(vals.length - 1)},${y(0)}L${x(0)},${y(0)}Z`;
  const grid = compact ? [] : [0, 0.5, 1].map((f) => f * max);
  const span = points.length;
  const ticks = compact ? [] : [];
  if (!compact) for (let k = 0; k * 60 <= span - 1; k++) ticks.push(span - 1 - k * 60);
  const onMove = (e) => {
    const r = e.currentTarget.getBoundingClientRect();
    const px = ((e.clientX - r.left) / r.width) * W;
    const i = Math.max(0, Math.min(vals.length - 1, Math.round(((px - padL) / (W - padL - padR)) * n)));
    setHover({ i, left: (x(i) / W) * 100, top: (y(vals[i]) / H) * 100 });
  };
  return html`<div class="chart" role="img" aria-label=${label || "time series"}>
    <svg viewBox="0 0 ${W} ${H}" onMouseMove=${onMove} onMouseLeave=${() => setHover(null)}>
      ${grid.map((g) => html`<line class="gridline" x1=${padL} x2=${W - padR} y1=${y(g)} y2=${y(g)} />
        <text class="axis-label" x=${padL - 6} y=${y(g) + 4} text-anchor="end">${fmtNum(g)}</text>`)}
      ${ticks.map((i) => html`<text class="axis-label" x=${x(i)} y=${H - 4}
          text-anchor=${i === 0 ? "start" : i === span - 1 ? "end" : "middle"}>
          ${i === span - 1 ? "now" : "-" + Math.round((span - 1 - i) / 60) + "m"}</text>`)}
      <path class="area" d=${area} />
      <path class="line" d=${line} />
      ${hover && html`<line class="cross" x1=${x(hover.i)} x2=${x(hover.i)} y1=${padT} y2=${H - padB} />
        <circle class="marker" cx=${x(hover.i)} cy=${y(vals[hover.i])} r="4" />`}
      <rect x="0" y="0" width=${W} height=${H} fill="transparent" />
    </svg>
    ${hover && html`<div class="tooltip" style=${{ left: hover.left + "%", top: hover.top + "%" }}>
      <b>${fmtNum(vals[hover.i], 2)}</b> ${unit}<br/>
      <span class="muted">${new Date(points[hover.i].t * 1000).toLocaleTimeString([], { hour12: false })}</span>
    </div>`}
  </div>`;
}

// ---------- overview ----------

function Overview({ live }) {
  const [data, err] = usePoll(() => api("/stats/overview"), [], 2000, live);
  if (err) return html`<div class="banner error">${err}</div>`;
  if (!data) return html`<div class="empty">Loading…</div>`;
  const noDest = data.destinations.length === 0;
  return html`<div class="stack">
    ${noDest && html`<div class="banner">No destinations configured: received data is inspected and then dropped (sink mode). <a href="#/destinations">Add a destination</a>.</div>`}
    ${data.inspection.dropped > 0 && html`<div class="banner">${fmtNum(data.inspection.dropped)} requests were forwarded but not inspected because the inspection queue was full.</div>`}
    <div class="row">
      ${data.signals.map((s) => html`<a class="card" href=${"#/" + s.signal} style="color:inherit;text-decoration:none">
        <div class="head"><h2>${SIGNAL_TITLES[s.signal]}</h2><span class="hint">${s.last_seen ? "last " + ago(s.last_seen) : "no data yet"}</span></div>
        <div class="tiles" style="grid-template-columns:repeat(3,1fr)">
          <div><div class="tile-label muted small">${s.item_noun}/s</div><div style="font-size:20px;font-weight:600">${fmtNum(s.items_per_sec)}</div></div>
          <div><div class="muted small">requests/s</div><div style="font-size:20px;font-weight:600">${fmtNum(s.requests_per_sec)}</div></div>
          <div><div class="muted small">total ${s.item_noun}</div><div style="font-size:20px;font-weight:600">${fmtNum(s.items)}</div></div>
        </div>
        <div style="margin-top:10px"><${TimeChart} points=${s.history} value=${(p) => p.items} unit=${s.item_noun + "/s"} height=${60} compact label=${s.item_noun + " per second, last minute"} /></div>
        <div class="hint" style="margin-top:6px">${s.error_items ? fmtNum(s.error_items) + " error items · " : ""}${s.rejected ? fmtNum(s.rejected) + " rejected requests · " : ""}${fmtBytes(s.bytes)} received</div>
      </a>`)}
    </div>
    <div class="row">
      <div class="card flush" style="flex:2 1 500px">
        <div class="head"><h2>Destinations</h2><span class="inline"><span class="hint">response mode: <b>${data.mode}</b></span><a href="#/destinations">Manage</a></span></div>
        <${DestTable} dests=${data.destinations} />
      </div>
      <div class="card flush">
        <div class="head"><h2>Receivers</h2><a href="#/settings">Manage</a></div>
        <table><tbody>
          ${data.receivers.map((r) => html`<tr><td>OTLP/${r.kind === "grpc" ? "gRPC" : "HTTP"}</td>
            <td class="mono">${r.address || r.config.listen || "–"}</td>
            <td>${r.running ? html`<${Pill} state="ok">listening<//>` : r.error ? html`<${Pill} state="error">error<//>` : html`<${Pill} state="disabled">off<//>`}</td></tr>
            ${r.error && html`<tr><td colspan="3" class="small" style="color:var(--bad)">${r.error}</td></tr>`}`)}
        </tbody></table>
      </div>
    </div>
    <div class="card flush">
      <div class="head"><h2>Captures</h2></div>
      <${CaptureTable} caps=${data.captures} />
    </div>
  </div>`;
}

function DestTable({ dests, actions }) {
  if (!dests.length) return html`<div class="empty">No destinations.</div>`;
  return html`<div class="table-wrap"><table>
    <thead><tr><th>Name</th><th>Endpoint</th><th>Signals</th><th>Health</th><th class="num">Sent</th><th class="num">Failed</th><th class="num">Dropped</th><th class="num">Retries</th><th class="num">Queue</th><th class="num">Avg latency</th>${actions && html`<th></th>`}</tr></thead>
    <tbody>${dests.map((d) => html`<tr>
      <td><b>${d.config.name}</b>${d.config.primary && html` <${Pill} state="ok">primary<//>`}</td>
      <td><span class="mono">${d.config.loadbalance ? (d.config.loadbalance.dns ? "dns:" + d.config.loadbalance.dns : "load balanced") : d.config.type === "blackhole" ? "black hole" : d.config.endpoint}</span>
        <div class="hint">${d.config.protocol}${d.config.loadbalance ? " · by " + d.config.loadbalance.routing + " · " + (d.backends || []).length + " backends" : ""}</div>
        ${d.backends && html`<div class="hint mono">${d.backends.join(", ")}</div>`}</td>
      <td class="small">${d.config.signals.join(", ")}</td>
      <td><${Pill} state=${d.health}>${d.health}<//>
        ${d.last_error && html`<div class="small" style="color:var(--bad);max-width:280px">${d.last_error}<span class="hint"> · ${ago(d.last_error_at)}</span></div>`}</td>
      <td class="num">${fmtNum(d.sent_requests)}<div class="hint">${fmtNum(d.sent_items)} items</div></td>
      <td class="num">${fmtNum(d.failed_requests)}${d.rejected_items ? html`<div class="hint">${fmtNum(d.rejected_items)} rejected</div>` : ""}</td>
      <td class="num">${fmtNum(d.dropped_requests)}</td>
      <td class="num">${fmtNum(d.retries)}</td>
      <td class="num">${d.queue_depth}/${d.queue_capacity}</td>
      <td class="num">${d.avg_latency_ms ? d.avg_latency_ms.toFixed(1) + " ms" : "–"}</td>
      ${actions && html`<td>${actions(d)}</td>`}
    </tr>`)}</tbody>
  </table></div>`;
}

function CaptureTable({ caps }) {
  return html`<div class="table-wrap"><table>
    <thead><tr><th>Capture</th><th>Signal</th><th>Filter</th><th class="num">Matched</th><th class="num">Buffered</th><th>State</th></tr></thead>
    <tbody>${caps.map((c) => html`<tr class="clickable" onClick=${() => (location.hash = `#/${c.signal}?capture=${c.id}`)}>
      <td><b>${c.name}</b></td><td>${c.signal}</td>
      <td class="small trunc">${c.tail ? "everything (live tail)" : describeFilter(c)}</td>
      <td class="num">${fmtNum(c.matched)}</td><td class="num">${c.buffered}/${c.capacity}</td>
      <td>${c.paused ? html`<${Pill} state="disabled">paused<//>` : html`<${Pill} state="ok">capturing<//>`}</td>
    </tr>`)}</tbody>
  </table></div>`;
}

function describeFilter(c) {
  const r = (x) => `${x.field} ${x.op}${x.op === "exists" || x.op === "not_exists" ? "" : " " + (x.values && x.values.length ? x.values.join(",") : x.value)}`;
  const parts = (c.match || []).map(r);
  if (c.any && c.any.length) parts.push("(" + c.any.map(r).join(" OR ") + ")");
  return parts.join(" AND ") || "everything";
}

// ---------- signal page ----------

function SignalPage({ signal, query, live }) {
  const [tab, setTab] = useState(query.get("tab") || "captures");
  const [detail] = usePoll(() => api(`/stats/${signal}`), [signal], 2000, live);
  return html`<div class="stack">
    <${SignalStats} signal=${signal} d=${detail} />
    <div class="spread">
      <div class="seg">
        ${[["captures", "Captured items"], ["requests", "Requests & backend answers"], ["breakdown", "Breakdown"]].map(([k, l]) =>
          html`<button class=${tab === k ? "on" : ""} onClick=${() => setTab(k)}>${l}</button>`)}
      </div>
    </div>
    ${tab === "captures" && html`<${Captures} signal=${signal} initial=${query.get("capture")} live=${live} />`}
    ${tab === "requests" && html`<${Requests} signal=${signal} live=${live} />`}
    ${tab === "breakdown" && html`<${Breakdown} signal=${signal} d=${detail} live=${live} />`}
  </div>`;
}

function SignalStats({ signal, d }) {
  const [metric, setMetric] = useState("items");
  if (!d) return html`<div class="empty">Loading…</div>`;
  const noun = d.item_noun;
  const units = { items: noun + "/s", requests: "requests/s", bytes: "bytes/s", errors: "error items/s" };
  return html`<div class="stack">
    <div class="tiles">
      <div class="tile"><div class="label">${noun}/s</div><div class="value">${fmtNum(d.items_per_sec)}</div><div class="sub">10 s average</div></div>
      <div class="tile"><div class="label">requests/s</div><div class="value">${fmtNum(d.requests_per_sec)}</div><div class="sub">${d.requests_per_sec ? fmtNum(d.items_per_sec / d.requests_per_sec) + " " + noun + "/request" : "–"}</div></div>
      <div class="tile"><div class="label">throughput</div><div class="value">${fmtBytes(d.bytes_per_sec)}/s</div><div class="sub">uncompressed</div></div>
      <div class="tile"><div class="label">total ${noun}</div><div class="value">${fmtNum(d.items)}</div><div class="sub">${fmtNum(d.requests)} requests</div></div>
      <div class="tile"><div class="label">error ${noun}</div><div class="value">${fmtNum(d.error_items)}</div><div class="sub">${signal === "metrics" ? "n/a for metrics" : signal === "traces" ? "status ERROR" : "severity ≥ ERROR"}</div></div>
      <div class="tile"><div class="label">rejected requests</div><div class="value">${fmtNum(d.rejected)}</div><div class="sub">could not be decoded</div></div>
      <div class="tile"><div class="label">by transport</div><div class="sub" style="margin-top:4px">${Object.entries(d.by_transport).map(([k, v]) => html`<div>${k}: <b>${fmtNum(v)}</b></div>`)}${Object.keys(d.by_transport).length === 0 && "–"}</div></div>
    </div>
    <div class="card">
      <div class="head"><h3>Last 5 minutes · ${units[metric]}</h3>
        <div class="inline">
          <div class="seg">${Object.keys(units).map((k) => html`<button class=${metric === k ? "on" : ""} onClick=${() => setMetric(k)}>${k}</button>`)}</div>
          <button class="ghost small" onClick=${async () => { if (confirm("Reset all counters for " + signal + "?")) await api(`/stats/${signal}/reset`, { method: "POST" }); }}>Reset counters</button>
        </div>
      </div>
      <${TimeChart} points=${d.history} value=${(p) => p[metric]} unit=${units[metric]} label=${units[metric] + " over the last 5 minutes"} />
    </div>
  </div>`;
}

function TopTable({ title, rows, total }) {
  const max = Math.max(1, ...rows.map((r) => r.count));
  return html`<div class="card flush"><div class="head"><h3>${title}</h3></div>
    ${rows.length === 0 ? html`<div class="empty">No data yet.</div>` : html`<table><tbody>
      ${rows.map((r) => html`<tr><td class="bar-cell trunc"><div class="bar" style=${{ width: (r.count / max) * 100 + "%" }}></div><span>${r.key}</span></td>
        <td class="num" style="width:90px">${fmtNum(r.count)}</td>
        <td class="num hint" style="width:60px">${total ? ((r.count / total) * 100).toFixed(1) + "%" : ""}</td></tr>`)}
    </tbody></table>`}</div>`;
}

function Breakdown({ signal, d, live }) {
  const [attrs] = usePoll(() => api(`/stats/${signal}/attributes`), [signal], 5000, live);
  if (!d) return null;
  const nameTitle = { traces: "Top span names", metrics: "Top metric names", logs: "Severities" }[signal];
  return html`<div class="stack">
    <div class="row">
      <${TopTable} title=${nameTitle} rows=${d.top_names} total=${d.items} />
      <${TopTable} title="Top services (service.name)" rows=${d.top_services} total=${d.items} />
      <${TopTable} title=${{ traces: "Span kinds", metrics: "Metric types", logs: "Severity classes" }[signal]} rows=${d.types} total=${d.items} />
    </div>
    ${attrs && html`<div class="row">
      <${AttrTable} title="Resource attributes seen" rows=${attrs.resource} prefix="resource." />
      <${AttrTable} title=${"Item attributes seen"} rows=${attrs.item} prefix="attributes." />
    </div>`}
  </div>`;
}

function AttrTable({ title, rows, prefix }) {
  return html`<div class="card flush"><div class="head"><h3>${title}</h3><span class="hint">${rows.length} keys</span></div>
    ${rows.length === 0 ? html`<div class="empty">No data yet.</div>` : html`<div class="table-wrap" style="max-height:420px;overflow:auto"><table>
      <thead><tr><th>Key</th><th class="num">Count</th><th>Sample values</th></tr></thead>
      <tbody>${rows.map((r) => html`<tr><td class="mono">${prefix}${r.key}</td><td class="num">${fmtNum(r.count)}</td>
        <td class="small">${r.values.slice(0, 6).map((v) => html`<code style="margin-right:8px">${v.key}</code>`)}${r.values.length > 6 ? "…" : ""}</td></tr>`)}</tbody>
    </table></div>`}</div>`;
}

// ---------- requests ----------

function Requests({ signal, live }) {
  const [status, setStatus] = useState("");
  const [open, setOpen] = useState(null);
  const [data, err, reload] = usePoll(() => api(`/requests/${signal}?limit=200${status ? "&status=" + status : ""}`), [signal, status], 2000, live);
  const reqs = (data && data.requests) || [];
  const sel = open && reqs.find((r) => r.id === open);
  return html`<div class="split">
    <div class="card flush">
      <div class="head"><h3>Recent export requests</h3>
        <div class="inline">
          <select value=${status} onChange=${(e) => setStatus(e.target.value)}>
            <option value="">all</option><option value="pending">pending</option><option value="ok">ok</option>
            <option value="partial">partial</option><option value="error">error</option><option value="none">no destination</option>
          </select>
          <button class="ghost" onClick=${async () => { await api(`/requests/${signal}`, { method: "DELETE" }); reload(); }}>Clear</button>
        </div>
      </div>
      ${err && html`<div class="banner error">${err}</div>`}
      ${reqs.length === 0 ? html`<div class="empty">No requests yet.</div>` : html`<div class="table-wrap"><table>
        <thead><tr><th>Received</th><th>Transport</th><th>Client</th><th class="num">Items</th><th class="num">Size</th><th>Backend answer</th></tr></thead>
        <tbody>${reqs.map((r) => html`<tr class="clickable ${open === r.id ? "selected" : ""}" onClick=${() => setOpen(r.id)}>
          <td class="mono">${fmtTime(r.received)}</td><td class="small">${r.transport}</td>
          <td class="small trunc">${r.peer}<div class="hint trunc">${r.user_agent}</div></td>
          <td class="num">${fmtNum(r.items)}</td><td class="num">${fmtBytes(r.bytes)}</td>
          <td><${Pill} state=${r.status}>${r.status === "none" ? "no destination" : r.status}<//></td>
        </tr>`)}</tbody></table></div>`}
    </div>
    <div class="card detail">${sel ? html`<${RequestDetail} r=${sel} />` : html`<div class="empty">Select a request to see its headers and what every destination answered.</div>`}</div>
  </div>`;
}

function RequestDetail({ r }) {
  return html`<div>
    <h3>Request #${r.id}</h3>
    <div class="kv" style="margin-top:10px">
      <span>received</span><span>${new Date(r.received).toISOString()}</span>
      <span>transport</span><span>${r.transport}</span>
      <span>client</span><span>${r.peer || "–"}</span>
      <span>user agent</span><span>${r.user_agent || "–"}</span>
      <span>items</span><span>${r.items}</span>
      <span>size</span><span>${fmtBytes(r.bytes)}</span>
    </div>
    <div class="section-title">Destinations</div>
    ${r.destinations.length === 0 ? html`<div class="hint">Not forwarded (no destination wants ${r.signal}).</div>` : html`<table><tbody>
      ${r.destinations.map((d) => html`<tr><td><b>${d.destination}</b></td><td><${Pill} state=${d.state} /></td>
        <td class="small">${d.code && html`<code>${d.code}</code> `}${d.latency_ms ? d.latency_ms.toFixed(1) + " ms" : ""}${d.attempts > 1 ? ` · ${d.attempts} attempts` : ""}
          ${d.rejected ? html`<div>${d.rejected} items rejected</div>` : ""}
          ${d.error && html`<div style="color:var(--bad);word-break:break-word">${d.error}</div>`}</td></tr>`)}
    </tbody></table>`}
    ${r.headers && html`<div class="section-title">Inbound headers</div>
      <div class="kv">${Object.entries(r.headers).sort().map(([k, v]) => html`<span>${k}</span><span>${v}</span>`)}</div>`}
  </div>`;
}

// ---------- captures ----------

function Captures({ signal, initial, live }) {
  const [sel, setSel] = useState(initial || "tail-" + signal);
  const [editing, setEditing] = useState(null); // null | "new" | spec
  const [caps, err, reload] = usePoll(() => api(`/captures?signal=${signal}`), [signal], 2000, live);
  useEffect(() => { setSel(initial || "tail-" + signal); }, [signal, initial]);
  const list = (caps && caps.captures) || [];
  const cur = list.find((c) => c.id === sel) || list[0];
  const act = async (id, action) => { await api(`/captures/${id}/${action}`, { method: "POST" }); reload(); };
  return html`<div class="stack">
    ${err && html`<div class="banner error">${err}</div>`}
    <div class="spread">
      <div class="capture-list">
        ${list.map((c) => html`<div class="capture-chip ${cur && cur.id === c.id ? "active" : ""}" onClick=${() => setSel(c.id)}>
          <span class="name">${c.name}${c.paused ? html` <${Pill} state="disabled">paused<//>` : ""}</span>
          <span class="meta">${c.tail ? "everything" : fmtNum(c.matched) + " matched"} · ${c.buffered}/${c.capacity} kept</span>
        </div>`)}
      </div>
      <button class="primary" onClick=${() => setEditing("new")}>+ New capture filter</button>
    </div>
    ${editing && html`<${CaptureForm} signal=${signal} spec=${editing === "new" ? null : editing}
        onClose=${() => setEditing(null)} onSaved=${(info) => { setEditing(null); setSel(info.id); reload(); }} />`}
    ${cur && html`<div class="card">
      <div class="spread">
        <div><h3>${cur.name}</h3><div class="hint">${cur.tail ? "Live tail: the last " + cur.capacity + " " + signal + " items, no filter." : describeFilter(cur)}${describeSampling(cur.sampling)}${cur.matched && cur.kept_ratio < 1 ? ` · kept ${(cur.kept_ratio * 100).toFixed(1)}% of matches` : ""}${cur.persist ? " · persisted" : ""}</div></div>
        <div class="inline">
          ${cur.paused ? html`<button onClick=${() => act(cur.id, "resume")}>Resume</button>` : html`<button onClick=${() => act(cur.id, "pause")}>Pause</button>`}
          <button onClick=${() => act(cur.id, "clear")}>Clear</button>
          <a class="btn" href=${`/api/v1/captures/${cur.id}/export`}>Export JSONL</a>
          <button onClick=${() => openInComposer({ capture: cur.id, all: true })} title="Newest 1000 items as one request">Edit & resend all</button>
          ${!cur.tail && html`<button onClick=${() => setEditing(cur)}>Edit</button>
            <button class="danger" onClick=${async () => { if (confirm("Delete capture " + cur.name + "?")) { await api(`/captures/${cur.id}`, { method: "DELETE" }); setSel("tail-" + signal); reload(); } }}>Delete</button>`}
        </div>
      </div>
    </div>`}
    ${cur && html`<${ItemBrowser} key=${cur.id} capture=${cur} signal=${signal} live=${live} />`}
  </div>`;
}

const ITEM_COLUMNS = {
  traces: [["Span", (r) => r.name], ["Kind", (r) => r.type], ["Duration", (r) => (r.item.duration_ms != null ? r.item.duration_ms.toFixed(2) + " ms" : "–")], ["Status", (r) => r.item.status && r.item.status.code]],
  metrics: [["Metric", (r) => r.name], ["Type", (r) => r.type], ["Value", (r) => metricValue(r.item)], ["Attributes", (r) => attrsShort(r.item.attributes)]],
  logs: [["Severity", (r) => r.item.severity_text || r.type], ["Body", (r) => r.name], ["Attributes", (r) => attrsShort(r.item.attributes)]],
};
function metricValue(it) {
  if (it.value != null) return fmtNum(it.value, 2);
  if (it.count != null) return `count ${fmtNum(it.count)}${it.sum != null ? " · sum " + fmtNum(it.sum, 2) : ""}`;
  return "–";
}
function attrsShort(a) {
  if (!a) return "";
  return Object.entries(a).slice(0, 4).map(([k, v]) => `${k}=${typeof v === "object" ? JSON.stringify(v) : v}`).join(" ");
}

function ItemBrowser({ capture, signal, live }) {
  const [q, setQ] = useState("");
  const [qDebounced, setQD] = useState("");
  const [status, setStatus] = useState("");
  const [errorsOnly, setErrorsOnly] = useState(false);
  const [open, setOpen] = useState(null);
  const [traceId, setTraceId] = useState("");
  const [follow, setFollow] = useState(true);
  useEffect(() => { const t = setTimeout(() => setQD(q), 300); return () => clearTimeout(t); }, [q]);
  const params = new URLSearchParams({ limit: "200" });
  if (qDebounced) params.set("q", qDebounced);
  if (status) params.set("status", status);
  if (errorsOnly) params.set("errors", "1");
  if (traceId) params.set("trace_id", traceId);
  const [page, err] = usePoll(() => api(`/captures/${capture.id}/items?${params}`), [capture.id, qDebounced, status, errorsOnly, traceId], 2000, live && follow);
  const items = (page && page.items) || [];
  const sel = open && (items.find((r) => r.seq === open.seq) || open);
  const cols = ITEM_COLUMNS[signal];
  return html`<div class="split">
    <div class="card flush">
      <div class="head">
        <div class="inline">
          <input type="search" placeholder="Search text in items…" value=${q} onInput=${(e) => setQ(e.target.value)} style="width:240px" />
          ${signal !== "metrics" && html`<input placeholder="trace id" value=${traceId} onInput=${(e) => setTraceId(e.target.value.trim())} style="width:150px" class="mono" />`}
          <select value=${status} onChange=${(e) => setStatus(e.target.value)} title="Backend answer for the request the item came in">
            <option value="">any backend answer</option><option value="pending">pending</option><option value="ok">ok</option>
            <option value="partial">partial</option><option value="error">error</option><option value="none">no destination</option>
          </select>
          ${signal !== "metrics" && html`<label class="check"><input type="checkbox" checked=${errorsOnly} onChange=${(e) => setErrorsOnly(e.target.checked)} /> errors only</label>`}
        </div>
        <div class="inline"><span class="hint">${page ? `${items.length} shown of ${page.total} kept` : ""}</span>
          <label class="check"><input type="checkbox" checked=${follow} onChange=${(e) => setFollow(e.target.checked)} /> auto-refresh</label></div>
      </div>
      ${err && html`<div class="banner error">${err}</div>`}
      ${items.length === 0 ? html`<div class="empty">${capture.matched || capture.buffered ? "Nothing matches the search." : "Nothing captured yet. Items that pass the filter show up here."}</div>` : html`<div class="table-wrap"><table>
        <thead><tr><th>Received</th><th>Service</th>${cols.map(([l]) => html`<th>${l}</th>`)}<th>Backend</th></tr></thead>
        <tbody>${items.map((r) => html`<tr class="clickable ${sel && sel.seq === r.seq ? "selected" : ""}" onClick=${() => setOpen(r)}>
          <td class="mono">${fmtTime(r.captured)}</td><td class="small trunc">${r.service || "–"}</td>
          ${cols.map(([, f]) => html`<td class="small trunc" style=${r.error ? "color:var(--bad)" : ""}>${f(r)}</td>`)}
          <td><${Pill} state=${r.request ? r.request.status : ""}>${r.request ? (r.request.status === "none" ? "–" : r.request.status) : "?"}<//></td>
        </tr>`)}</tbody></table></div>`}
      ${page && page.next_before ? html`<div class="hint" style="padding:10px 16px">Showing the newest 200. Narrow the search to see older items.</div>` : ""}
    </div>
    <div class="card detail">${sel ? html`<${ItemDetail} r=${sel} capture=${capture} onTrace=${(t) => setTraceId(t)} />` : html`<div class="empty">Select an item to see its attributes, resource, request and what each backend answered.</div>`}</div>
  </div>`;
}

function ItemDetail({ r, capture, onTrace }) {
  const [raw, setRaw] = useState(false);
  const [trace, setTrace] = useState(null);
  // Fetch the item's OTLP right away: a busy live tail can evict it
  // before the user clicks "Edit & resend".
  const [snap, setSnap] = useState(null);
  const [traceSnap, setTraceSnap] = useState(null);
  useEffect(() => {
    setTrace(null); setSnap(null); setTraceSnap(null);
    api("/compose/from-capture", { method: "POST", body: { capture: capture.id, seqs: [r.seq] } }).then(setSnap).catch(() => {});
    if (r.trace_id) api("/compose/from-capture", { method: "POST", body: { capture: capture.id, trace_id: r.trace_id } }).then(setTraceSnap).catch(() => {});
  }, [r.seq]);
  const it = r.item || {};
  const loadTrace = async () => setTrace(await api(`/captures/${capture.id}/traces/${r.trace_id}`));
  const { attributes, events, links, ...rest } = it;
  return html`<div>
    <div class="inline" style="margin-bottom:10px">
      <button class="primary" onClick=${() => openInComposer(snap || { capture: capture.id, seqs: [r.seq] })}>Edit & resend</button>
      ${r.trace_id && html`<button onClick=${() => openInComposer(traceSnap || { capture: capture.id, trace_id: r.trace_id })}>Edit & resend whole trace${traceSnap ? ` (${traceSnap.items})` : ""}</button>`}
    </div>
    <div class="spread"><h3 style="word-break:break-all">${r.name || "(no name)"}</h3>
      <div class="seg"><button class=${!raw ? "on" : ""} onClick=${() => setRaw(false)}>fields</button><button class=${raw ? "on" : ""} onClick=${() => setRaw(true)}>JSON</button></div></div>
    ${raw ? html`<pre class="json" style="margin-top:10px">${JSON.stringify(r, null, 2)}</pre>` : html`
      <div class="section-title">${r.signal === "traces" ? "Span" : r.signal === "metrics" ? "Data point" : "Log record"}</div>
      <div class="kv">${Object.entries(rest).filter(([, v]) => v !== "" && v != null && !(Array.isArray(v) && !v.length)).map(([k, v]) =>
        html`<span>${k}</span><span>${typeof v === "object" ? JSON.stringify(v) : String(v)}</span>`)}</div>
      ${r.trace_id && html`<div class="inline" style="margin-top:8px">
        <button onClick=${loadTrace}>Show this trace's items in capture</button>
        <button class="ghost" onClick=${() => onTrace(r.trace_id)}>Filter list by trace</button></div>`}
      ${trace && html`<${Waterfall} items=${trace.items} />`}
      <div class="section-title">Attributes</div>
      <${KV} obj=${attributes} />
      ${events && events.length > 0 && html`<div class="section-title">Events (${events.length})</div>
        ${events.map((e) => html`<div class="small"><b>${e.name}</b> <span class="hint">${e.time}</span><${KV} obj=${e.attributes} /></div>`)}`}
      ${links && links.length > 0 && html`<div class="section-title">Links (${links.length})</div><pre class="json">${JSON.stringify(links, null, 2)}</pre>`}
      <div class="section-title">Resource</div>
      <${KV} obj=${r.resource} />
      <div class="section-title">Scope</div>
      <div class="kv"><span>name</span><span>${r.scope.name || "–"}</span><span>version</span><span>${r.scope.version || "–"}</span></div>
      <${KV} obj=${r.scope.attributes} />
      ${r.request && html`<div class="section-title">Request & backend answers</div><${RequestDetail} r=${r.request} />`}`}
  </div>`;
}

function KV({ obj }) {
  const entries = Object.entries(obj || {}).sort(([a], [b]) => a.localeCompare(b));
  if (!entries.length) return html`<div class="hint">none</div>`;
  return html`<div class="kv">${entries.map(([k, v]) => html`<span>${k}</span><span>${typeof v === "object" ? JSON.stringify(v) : String(v)}</span>`)}</div>`;
}

function Waterfall({ items }) {
  const spans = items.filter((r) => r.signal === "traces" && r.item.start_time).map((r) => ({
    r, start: Date.parse(r.item.start_time), end: Date.parse(r.item.end_time),
  })).sort((a, b) => a.start - b.start);
  if (!spans.length) return html`<div class="hint" style="margin-top:8px">${items.length} items of this trace are in the capture (no spans with timing).</div>`;
  const t0 = Math.min(...spans.map((s) => s.start));
  const t1 = Math.max(...spans.map((s) => s.end));
  const total = Math.max(t1 - t0, 1);
  return html`<div style="margin-top:10px">
    <div class="hint">${spans.length} spans of this trace in the capture · ${total} ms</div>
    <div class="waterfall" style="margin-top:6px">${spans.map((s) => html`<div class="wf-row" title=${s.r.name}>
      <span class="wf-name">${s.r.service} · ${s.r.name}</span>
      <div class="wf-track"><div class="wf-bar ${s.r.error ? "err" : ""}" style=${{ left: ((s.start - t0) / total) * 100 + "%", width: ((s.end - s.start) / total) * 100 + "%" }}></div></div>
    </div>`)}</div></div>`;
}

// ---------- capture form ----------

const NO_VALUE_OPS = ["exists", "not_exists"];

function CaptureForm({ signal, spec, onClose, onSaved }) {
  const [meta, setMeta] = useState(null);
  const [attrs, setAttrs] = useState(null);
  const [form, setForm] = useState(() => spec ? JSON.parse(JSON.stringify(spec)) : { name: "", signal, match: [{ field: "", op: "eq", value: "" }], any: [], limits: { max_items: 1000 }, sampling: {} });
  const [error, setError] = useState(null);
  useEffect(() => { api(`/meta/${signal}`).then(setMeta); api(`/stats/${signal}/attributes`).then(setAttrs); }, [signal]);
  const fieldOptions = meta ? [
    ...meta.fields,
    ...((attrs && attrs.resource) || []).map((a) => "resource." + a.key),
    ...((attrs && attrs.item) || []).map((a) => "attributes." + a.key),
  ] : [];
  const valuesFor = (field) => {
    if (!attrs || !meta) return [];
    if (["type", "kind", "metric.type", "severity"].includes(field)) return meta.types;
    if (field === "status.code") return ["UNSET", "OK", "ERROR"];
    if (field === "error") return ["true", "false"];
    if (field === "service") field = "resource.service.name";
    const [list, key] = field.startsWith("resource.") ? [attrs.resource, field.slice(9)] : field.startsWith("attributes.") ? [attrs.item, field.slice(11)] : [null];
    const a = list && list.find((x) => x.key === key);
    return a ? a.values.map((v) => v.key) : [];
  };
  const set = (patch) => setForm({ ...form, ...patch });
  const setRule = (group, i, patch) => { const g = [...(form[group] || [])]; g[i] = { ...g[i], ...patch }; set({ [group]: g }); };
  const save = async () => {
    setError(null);
    const clean = (rs) => (rs || []).filter((r) => r.field).map((r) => ({ field: r.field, op: r.op, value: r.value || "" }));
    const body = { ...form, signal, match: clean(form.match), any: clean(form.any), sampling: cleanSampling(form.sampling) };
    delete body.tail; delete body.created; delete body.buffered; delete body.capacity; delete body.matched; delete body.stored; delete body.skipped; delete body.kept_ratio;
    try {
      const info = spec ? await api(`/captures/${spec.id}`, { method: "PUT", body }) : await api(`/captures`, { method: "POST", body });
      onSaved(info);
    } catch (e) { setError(e.message); }
  };
  const ruleRows = (group) => html`<div class="rules">
    ${(form[group] || []).map((r, i) => html`<div class="rule">
      <input list="osk-fields" placeholder="field, e.g. resource.service.name" value=${r.field} onInput=${(e) => setRule(group, i, { field: e.target.value })} class="mono" />
      <select value=${r.op} onChange=${(e) => setRule(group, i, { op: e.target.value })}>${(meta ? meta.ops : ["eq"]).map((o) => html`<option>${o}</option>`)}</select>
      ${NO_VALUE_OPS.includes(r.op) ? html`<span></span>` : html`<input list=${"osk-vals-" + group + i} placeholder=${r.op === "in" ? "a,b,c" : r.field === "duration" ? "e.g. 250ms" : "value"} value=${r.value} onInput=${(e) => setRule(group, i, { value: e.target.value })} class="mono" />`}
      <datalist id=${"osk-vals-" + group + i}>${valuesFor(r.field).map((v) => html`<option value=${v} />`)}</datalist>
      <button class="ghost" title="Remove" onClick=${() => set({ [group]: form[group].filter((_, j) => j !== i) })}>✕</button>
    </div>`)}
    <div><button class="ghost" onClick=${() => set({ [group]: [...(form[group] || []), { field: "", op: "eq", value: "" }] })}>+ condition</button></div>
  </div>`;
  return html`<div class="card">
    <div class="head"><h3>${spec ? "Edit capture" : "New capture filter"} · ${signal}</h3><button class="ghost" onClick=${onClose}>Close</button></div>
    <datalist id="osk-fields">${fieldOptions.map((f) => html`<option value=${f} />`)}</datalist>
    <div class="stack">
      <div class="form-grid">
        <label class="field">Name<input value=${form.name} onInput=${(e) => set({ name: e.target.value })} placeholder="e.g. checkout errors" /></label>
        <label class="field">Keep at most (items)<input type="number" min="1" value=${form.limits.max_items || 1000} onInput=${(e) => set({ limits: { ...form.limits, max_items: +e.target.value } })} /></label>
      </div>
      <${SamplingForm} signal=${signal} s=${form.sampling || {}} onChange=${(sampling) => set({ sampling })} fields=${fieldOptions} />
      <div class="inline">
        <label class="check"><input type="checkbox" checked=${!!form.limits.stop_when_full} onChange=${(e) => set({ limits: { ...form.limits, stop_when_full: e.target.checked } })} /> stop when full (keep the first items instead of the newest)</label>
        <label class="check"><input type="checkbox" checked=${!!form.persist} onChange=${(e) => set({ persist: e.target.checked })} /> persist to disk (needs --data-dir)</label>
      </div>
      <div><div class="section-title">All of these must match</div>${ruleRows("match")}</div>
      <div><div class="section-title">…and at least one of these (optional)</div>${ruleRows("any")}</div>
      <div class="hint">Fields: ${meta ? meta.fields.join(", ") : ""}, resource.&lt;key&gt;, attributes.&lt;key&gt;, scope.attributes.&lt;key&gt;. Leave all conditions empty to capture everything.</div>
      ${error && html`<div class="banner error">${error}</div>`}
      <div class="inline"><button class="primary" onClick=${save}>${spec ? "Save" : "Start capturing"}</button><button onClick=${onClose}>Cancel</button></div>
    </div>
  </div>`;
}

function cleanSampling(sm) {
  if (!sm) return undefined;
  const out = {};
  if (sm.mode) { out.mode = sm.mode; out.percent = +sm.percent || 0; }
  if (+sm.per_second > 0) { out.per_second = +sm.per_second; if (+sm.burst > 0) out.burst = +sm.burst; }
  if (sm.key && +sm.max_per_key > 0) { out.key = sm.key; out.max_per_key = +sm.max_per_key; if (sm.window) out.window = sm.window; }
  if (+sm.max_items_per_request > 0) out.max_items_per_request = +sm.max_items_per_request;
  return Object.keys(out).length ? out : undefined;
}

function SamplingForm({ signal, s, onChange }) {
  const set = (p) => onChange({ ...s, ...p });
  return html`<div>
    <div class="section-title">Sampling (applied after the filter; forwarding and stats always see 100%)</div>
    <div class="form-grid">
      <label class="field">Probabilistic<select value=${s.mode || ""} onChange=${(e) => set({ mode: e.target.value, percent: s.percent || 10 })}>
        <option value="">keep all matches</option><option value="percent">percent of items</option>
        ${signal !== "metrics" && html`<option value="trace">percent of traces (whole traces kept)</option>`}</select></label>
      ${s.mode && html`<label class="field">Percent: ${s.percent || 0}%<input type="range" min="0.1" max="100" step="0.1" value=${s.percent || 10} onInput=${(e) => set({ percent: +e.target.value })} /></label>`}
      <label class="field">Max items / second<input type="number" min="0" value=${s.per_second || ""} placeholder="no limit" onInput=${(e) => set({ per_second: e.target.value })} /></label>
      <label class="field">Burst<input type="number" min="0" value=${s.burst || ""} placeholder="= rate" onInput=${(e) => set({ burst: e.target.value })} /></label>
      <label class="field">Max per key<input type="number" min="0" value=${s.max_per_key || ""} placeholder="no limit" onInput=${(e) => set({ max_per_key: e.target.value })} /></label>
      <label class="field">Key field<input list="osk-fields" class="mono" value=${s.key || ""} placeholder=${signal === "metrics" ? "metric.name" : signal === "traces" ? "name" : "resource.service.name"} onInput=${(e) => set({ key: e.target.value })} /></label>
      <label class="field">Key window<input value=${s.window || ""} placeholder="1m" onInput=${(e) => set({ window: e.target.value })} /></label>
      <label class="field">Max items per request<input type="number" min="0" value=${s.max_items_per_request || ""} placeholder="no limit" onInput=${(e) => set({ max_items_per_request: e.target.value })} /></label>
    </div>
  </div>`;
}

function describeSampling(sm) {
  if (!sm) return "";
  const p = [];
  if (sm.mode === "percent") p.push(sm.percent + "% of items");
  if (sm.mode === "trace") p.push(sm.percent + "% of traces");
  if (sm.per_second) p.push("≤" + sm.per_second + "/s");
  if (sm.max_per_key) p.push("≤" + sm.max_per_key + " per " + sm.key + " per " + (sm.window || "1m"));
  if (sm.max_items_per_request) p.push("≤" + sm.max_items_per_request + " per request");
  return p.length ? " · sampling: " + p.join(", ") : "";
}

// ---------- destinations ----------

function Destinations({ live }) {
  const [data, err, reload] = usePoll(() => api("/destinations"), [], 2000, live);
  const [editing, setEditing] = useState(null);
  const [msg, setMsg] = useState(null);
  const run = async (fn) => { setMsg(null); try { await fn(); reload(); } catch (e) { setMsg(e.message); } };
  if (!data) return html`<div class="empty">Loading…</div>`;
  return html`<div class="stack">
    ${err && html`<div class="banner error">${err}</div>`}
    ${msg && html`<div class="banner error">${msg}</div>`}
    <${UnsavedBanner} live=${live} />
    <div class="card">
      <div class="spread">
        <div><h3>Response to clients</h3>
          <div class="hint">${data.mode === "primary" ? "Clients wait for the primary destination and get its answer (errors, partial success, back-pressure). Other destinations get a copy in the background." : "Clients get OK as soon as the request is queued. Backend errors are only visible here."}</div></div>
        <div class="seg">${["primary", "async"].map((m) => html`<button class=${data.mode === m ? "on" : ""} onClick=${() => run(() => api("/settings", { method: "PUT", body: { response_mode: m } }))}>${m}</button>`)}</div>
      </div>
    </div>
    <div class="card flush">
      <div class="head"><h2>Destinations</h2><button class="primary" onClick=${() => setEditing("new")}>+ Add destination</button></div>
      <${DestTable} dests=${data.destinations} actions=${(d) => html`<div class="inline" style="flex-wrap:nowrap">
        ${d.config.disabled ? html`<button onClick=${() => run(() => api(`/destinations/${d.config.name}/enable`, { method: "POST" }))}>Enable</button>`
          : html`<button onClick=${() => run(() => api(`/destinations/${d.config.name}/disable`, { method: "POST" }))}>Disable</button>`}
        <button onClick=${() => setEditing(d.config)}>Edit</button>
        <button class="danger" onClick=${() => confirm("Remove destination " + d.config.name + "?") && run(() => api(`/destinations/${d.config.name}`, { method: "DELETE" }))}>Remove</button>
      </div>`} />
    </div>
    ${editing && html`<${DestForm} spec=${editing === "new" ? null : editing} onClose=${() => setEditing(null)} onSaved=${() => { setEditing(null); reload(); }} />`}
  </div>`;
}

function DestForm({ spec, onClose, onSaved }) {
  const blank = { name: "", endpoint: "", protocol: "grpc", signals: [...SIGNALS], primary: false, tls: { insecure: true }, headers: {}, forward_headers: [], compression: "none", timeout: "10s", queue: { size: 1000, workers: 4 }, retry: { enabled: null } };
  const [f, setF] = useState(() => spec ? JSON.parse(JSON.stringify(spec)) : blank);
  const [lbOn, setLbOn] = useState(() => !!(spec && spec.loadbalance));
  const [lb, setLb] = useState(() => (spec && spec.loadbalance) ? { ...spec.loadbalance, endpointsText: (spec.loadbalance.endpoints || []).join("\n") } : { endpointsText: "", dns: "", routing: "trace_id" });
  const [headersText, setHT] = useState(() => Object.entries((spec && spec.headers) || {}).map(([k, v]) => `${k}: ${v}`).join("\n"));
  const [error, setError] = useState(null);
  const set = (p) => setF({ ...f, ...p });
  const save = async () => {
    setError(null);
    const headers = {};
    headersText.split("\n").map((l) => l.trim()).filter(Boolean).forEach((l) => {
      const i = l.indexOf(":");
      if (i > 0) headers[l.slice(0, i).trim()] = l.slice(i + 1).trim();
    });
    const body = { ...f, headers };
    delete body.loadbalance;
    if (f.type === "blackhole") {
      try {
        const bh = { name: f.name, type: "blackhole", signals: f.signals, primary: f.primary };
        if (spec) await api(`/destinations/${spec.name}`, { method: "PUT", body: bh });
        else await api(`/destinations`, { method: "POST", body: bh });
        onSaved();
      } catch (e) { setError(e.message); }
      return;
    }
    if (lbOn) {
      body.loadbalance = { routing: lb.routing, endpoints: lb.endpointsText.split("\n").map((x) => x.trim()).filter(Boolean) };
      if (lb.dns) { body.loadbalance.dns = lb.dns; delete body.loadbalance.endpoints; }
      if (!lb.dns && !body.loadbalance.endpoints.length) { setError("Load balancing needs endpoints or a DNS name"); return; }
      if (spec && spec.loadbalance && body.endpoint === spec.endpoint) body.endpoint = "";
    }
    if (typeof body.forward_headers === "string") body.forward_headers = body.forward_headers.split(",").map((s) => s.trim()).filter(Boolean);
    try {
      if (spec) await api(`/destinations/${spec.name}`, { method: "PUT", body });
      else await api(`/destinations`, { method: "POST", body });
      onSaved();
    } catch (e) { setError(e.message); }
  };
  const retryVal = f.retry.enabled == null ? "default" : f.retry.enabled ? "on" : "off";
  return html`<div class="card">
    <div class="head"><h3>${spec ? "Edit " + spec.name : "Add destination"}</h3><button class="ghost" onClick=${onClose}>Close</button></div>
    <div class="stack">
      <div class="form-grid">
        <label class="field">Name<input value=${f.name} disabled=${!!spec} onInput=${(e) => set({ name: e.target.value })} placeholder="e.g. prod-collector" /></label>
        <label class="field">Type<select value=${f.type || ""} onChange=${(e) => set({ type: e.target.value, protocol: e.target.value === "blackhole" ? "grpc" : f.protocol })}>
          <option value="">OTLP backend</option><option value="blackhole">black hole (send nothing, always answer OK)</option></select></label>
      </div>
      ${f.type === "blackhole" ? html`<div class="hint">A black hole accepts everything and sends nothing. As primary, exporters always get OK; data is still counted and captured.</div>
        <div class="inline">
          ${SIGNALS.map((s) => html`<label class="check"><input type="checkbox" checked=${f.signals.includes(s)} onChange=${(e) => set({ signals: e.target.checked ? [...f.signals, s] : f.signals.filter((x) => x !== s) })} /> ${s}</label>`)}
          <label class="check"><input type="checkbox" checked=${f.primary} onChange=${(e) => set({ primary: e.target.checked })} /> primary (clients get its answer)</label>
        </div>` : html`<${OTLPFields} f=${f} set=${set} lbOn=${lbOn} setLbOn=${setLbOn} lb=${lb} setLb=${setLb} headersText=${headersText} setHT=${setHT} retryVal=${retryVal} />`}
      ${spec && html`<div class="hint">Saving restarts the destination; requests still queued for it are dropped. Header values shown as &lt;redacted&gt; keep their current value.</div>`}
      ${error && html`<div class="banner error">${error}</div>`}
      <div class="inline"><button class="primary" onClick=${save}>${spec ? "Save" : "Add"}</button><button onClick=${onClose}>Cancel</button></div>
    </div>
  </div>`;
}

function OTLPFields({ f, set, lbOn, setLbOn, lb, setLb, headersText, setHT, retryVal }) {
  return html`<div class="stack">
      <div class="form-grid">
        <label class="field">Protocol<select value=${f.protocol} onChange=${(e) => set({ protocol: e.target.value })}><option>grpc</option><option>http/protobuf</option><option>http/json</option></select></label>
        ${!lbOn && html`<label class="field" style="grid-column:span 2">Endpoint<input class="mono" value=${f.endpoint} onInput=${(e) => set({ endpoint: e.target.value })} placeholder=${f.protocol === "grpc" ? "collector:4317" : "http://collector:4318"} /></label>`}
        <label class="field">Compression<select value=${f.compression || "none"} onChange=${(e) => set({ compression: e.target.value })}><option>none</option><option>gzip</option></select></label>
        <label class="field">Timeout<input value=${f.timeout} onInput=${(e) => set({ timeout: e.target.value })} /></label>
        <label class="field">Queue size<input type="number" value=${f.queue.size} onInput=${(e) => set({ queue: { ...f.queue, size: +e.target.value } })} /></label>
        <label class="field">Workers<input type="number" value=${f.queue.workers} onInput=${(e) => set({ queue: { ...f.queue, workers: +e.target.value } })} /></label>
        <label class="field">Proxy retries<select value=${retryVal} onChange=${(e) => set({ retry: { ...f.retry, enabled: e.target.value === "default" ? null : e.target.value === "on" } })}>
          <option value="default">default (off for primary, on for others)</option><option value="on">on</option><option value="off">off</option></select></label>
      </div>
      <div class="inline">
        ${SIGNALS.map((s) => html`<label class="check"><input type="checkbox" checked=${f.signals.includes(s)} onChange=${(e) => set({ signals: e.target.checked ? [...f.signals, s] : f.signals.filter((x) => x !== s) })} /> ${s}</label>`)}
        <label class="check"><input type="checkbox" checked=${f.primary} onChange=${(e) => set({ primary: e.target.checked })} /> primary (clients get its answer)</label>
        <label class="check"><input type="checkbox" checked=${!!f.tls.insecure} onChange=${(e) => set({ tls: { ...f.tls, insecure: e.target.checked } })} /> plaintext (no TLS)</label>
        <label class="check"><input type="checkbox" checked=${!!f.tls.insecure_skip_verify} onChange=${(e) => set({ tls: { ...f.tls, insecure_skip_verify: e.target.checked } })} /> skip TLS verify</label>
      </div>
      <div>
        <label class="check"><input type="checkbox" checked=${lbOn} onChange=${(e) => setLbOn(e.target.checked)} /> load balance over several backends</label>
        ${lbOn && html`<div class="form-grid" style="margin-top:8px">
          <label class="field">Routing<select value=${lb.routing} onChange=${(e) => setLb({ ...lb, routing: e.target.value })}>
            <option value="trace_id">by trace id (keeps traces together)</option><option value="service">by service.name</option><option value="round_robin">round robin (whole requests)</option></select></label>
          <label class="field">DNS name (re-resolved every 30 s)<input class="mono" value=${lb.dns || ""} placeholder="collectors-headless:4317" onInput=${(e) => setLb({ ...lb, dns: e.target.value })} /></label>
          <label class="field" style="grid-column:span 2">…or static endpoints (one per line)<textarea rows="3" value=${lb.endpointsText} onInput=${(e) => setLb({ ...lb, endpointsText: e.target.value })} placeholder="collector-1:4317"></textarea></label>
        </div>`}
      </div>
      <div class="form-grid">
        <label class="field" style="grid-column:span 2">Headers (one "key: value" per line)<textarea rows="3" value=${headersText} onInput=${(e) => setHT(e.target.value)} placeholder="x-api-key: ..."></textarea></label>
        <label class="field" style="grid-column:span 2">Forward inbound headers (comma separated)<input class="mono" value=${Array.isArray(f.forward_headers) ? (f.forward_headers || []).join(", ") : f.forward_headers} onInput=${(e) => set({ forward_headers: e.target.value })} placeholder="authorization" /></label>
      </div>
    </div>`;
}

// ---------- receivers & settings ----------

function Settings({ live }) {
  const [data, err, reload] = usePoll(() => api("/receivers"), [], 3000, live);
  if (!data) return html`<div class="empty">Loading…</div>`;
  return html`<div class="stack">
    ${err && html`<div class="banner error">${err}</div>`}
    <div class="row">${data.receivers.map((r) => html`<${ReceiverCard} key=${r.kind} r=${r} onDone=${reload} />`)}</div>
    <${ConfigFileCard} live=${live} onReloaded=${reload} />
  </div>`;
}

function UnsavedBanner({ live }) {
  const [st] = usePoll(() => api("/config/file").catch(() => null), [], 5000, live);
  if (!st || !st.modified) return null;
  return html`<div class="banner">Receivers or destinations differ from ${st.path ? html`<span class="mono">${st.path}</span>` : "the config file"}. <a href="#/settings">Review and save</a></div>`;
}

function ConfigFileCard({ live, onReloaded }) {
  const [st, err, reload] = usePoll(() => api("/config/file"), [], 3000, live);
  const [path, setPath] = useState("");
  const [msg, setMsg] = useState(null);
  const [showDiff, setShowDiff] = useState(false);
  const run = async (fn, done) => {
    setMsg(null);
    try { await fn(); setMsg({ ok: true, text: done }); reload(); onReloaded(); }
    catch (e) { setMsg({ ok: false, text: e.message, conflict: e.status === 409 }); }
  };
  const save = (force) => run(() => api("/config/save", { method: "POST", body: { path: st.path ? "" : path, force } }), "Saved. The previous version is kept as .bak.");
  const discard = () => run(() => api("/config/reload", { method: "POST", body: {} }), "Reloaded from the file.");
  if (!st) return html`<div class="card">${err ? html`<div class="banner error">${err}</div>` : "Loading…"}</div>`;
  const changes = st.diff.filter((l) => l.op !== " ").length;
  const state = st.changed_on_disk ? html`<${Pill} state="error">changed on disk<//>` : st.modified ? html`<${Pill} state="warn">unsaved changes<//>` : html`<${Pill} state="ok">saved<//>`;
  return html`<div class="card">
    <div class="head"><h3>Configuration file</h3>${st.path && state}</div>
    <div class="stack">
      <div class="hint">Receivers, the response mode and destinations load from the file and can be edited in the UI. Saving writes them back, keeping comments and \${env:VAR} references, and keeps the previous file as .bak. Captures and other settings are not changed.</div>
      ${st.path ? html`<div>File: <span class="mono">${st.path}</span></div>`
        : html`<label class="field">Started without --config. Save to<input class="mono" value=${path} placeholder="/etc/otel-swissknife/config.yaml" onInput=${(e) => setPath(e.target.value)} /></label>`}
      ${st.path && !st.writable && html`<div class="banner">Save is not available: ${st.reason}. Download the YAML and apply it yourself (for example to the ConfigMap or Helm values); UI changes last until restart.</div>`}
      ${msg && html`<div class="banner ${msg.ok ? "ok" : "error"}">${msg.text}
        ${msg.conflict && html` <button class="ghost" onClick=${() => save(true)}>Overwrite anyway</button> <button class="ghost" onClick=${discard}>Reload from file</button>`}</div>`}
      <div class="inline">
        <button class="primary" disabled=${!st.modified || (st.path ? !st.writable : !path)} onClick=${() => save(false)}>Save to config file</button>
        ${st.path && html`<button disabled=${!st.modified} onClick=${() => { if (confirm("Discard the UI changes and reload receivers and destinations from the file?")) discard(); }}>Discard (reload from file)</button>`}
        <button class="ghost" disabled=${!changes} onClick=${() => setShowDiff(!showDiff)}>${showDiff ? "Hide" : "Show"} changes (${changes})</button>
        <a class="btn" href="/api/v1/config?download=1">Download YAML</a>
        <a class="btn" href="/metrics" target="_blank">Prometheus /metrics</a>
      </div>
      ${showDiff && html`<pre class="json diff">${st.diff.map((l) => html`<div class=${l.op === "+" ? "add" : l.op === "-" ? "del" : ""}>${l.op} ${l.text}</div>`)}</pre>`}
    </div>
  </div>`;
}

function ReceiverCard({ r, onDone }) {
  const [listen, setListen] = useState(r.config.listen);
  const [max, setMax] = useState(r.config.max_request_mib);
  const [error, setError] = useState(null);
  const apply = async (disabled) => {
    setError(null);
    try { await api(`/receivers/${r.kind}`, { method: "PUT", body: { listen, max_request_mib: +max, disabled } }); onDone(); }
    catch (e) { setError(e.message); onDone(); }
  };
  return html`<div class="card">
    <div class="head"><h3>OTLP/${r.kind === "grpc" ? "gRPC" : "HTTP"} receiver</h3>
      ${r.running ? html`<${Pill} state="ok">listening on ${r.address}<//>` : html`<${Pill} state=${r.error ? "error" : "disabled"}>${r.error ? "error" : "off"}<//>`}</div>
    <div class="form-grid">
      <label class="field">Listen address<input class="mono" value=${listen} onInput=${(e) => setListen(e.target.value)} placeholder=${r.kind === "grpc" ? "0.0.0.0:4317" : "0.0.0.0:4318"} /></label>
      <label class="field">Max request (MiB)<input type="number" value=${max} onInput=${(e) => setMax(e.target.value)} /></label>
    </div>
    ${(error || r.error) && html`<div class="banner error" style="margin-top:10px">${error || r.error}</div>`}
    <div class="inline" style="margin-top:12px">
      <button class="primary" onClick=${() => apply(false)}>${r.running ? "Apply & restart" : "Start"}</button>
      ${r.running && html`<button onClick=${() => apply(true)}>Stop</button>`}
    </div>
    ${r.kind === "http" && html`<div class="hint" style="margin-top:8px">Paths: /v1/traces, /v1/metrics, /v1/logs · protobuf or JSON · gzip</div>`}
  </div>`;
}

// ---------- composer ----------

// openInComposer loads captured data into the composer. `source` is either
// a from-capture request or an already fetched {signal, otlp}.
async function openInComposer(source) {
  try {
    const res = source.otlp ? source : await api("/compose/from-capture", { method: "POST", body: source });
    sessionStorage.setItem("osk-composer-load", JSON.stringify({ signal: res.signal, otlp: res.otlp, origin: "resend" }));
    location.hash = "#/composer";
  } catch (e) { alert(e.message); }
}

function Composer({ live }) {
  const loaded = (() => { const v = sessionStorage.getItem("osk-composer-load"); sessionStorage.removeItem("osk-composer-load"); return v ? JSON.parse(v) : null; })();
  const [signal, setSignal] = useState(loaded ? loaded.signal : "traces");
  const [origin, setOrigin] = useState(loaded ? "resend" : "composer");
  const [text, setText] = useState(loaded ? loaded.otlp : "");
  const [kinds, setKinds] = useState(null);
  const [kind, setKind] = useState("");
  const [edits, setEdits] = useState({ shift_to_now: !!loaded, new_ids: false, service: "" });
  const [route, setRoute] = useState("direct");
  const [destName, setDestName] = useState("");
  const [adhoc, setAdhoc] = useState({ endpoint: "localhost:4317", protocol: "grpc", insecure: true, headers: "" });
  const [repeat, setRepeat] = useState(1);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const [open, setOpen] = useState(null);
  const [dests] = usePoll(() => api("/destinations"), [], 5000, live);
  const [results, , reloadResults] = usePoll(() => api("/compose/results"), [], 3000, live);
  const [drafts, setDrafts] = useState(() => JSON.parse(localStorage.getItem("osk-drafts") || "{}"));
  useEffect(() => { api("/compose/templates").then(setKinds); }, []);
  const loadTemplate = async (sig, k) => {
    const t = await api(`/compose/template?signal=${sig}&kind=${k || ""}`);
    setText(t.otlp); setOrigin("composer");
  };
  useEffect(() => { if (!loaded) loadTemplate("traces", ""); }, []);
  const destList = (dests && dests.destinations) || [];
  const target = route === "proxy" ? "the proxy pipeline (all destinations)" : destName ? `destination "${destName}"` : `${adhoc.protocol} ${adhoc.endpoint}`;
  const send = async () => {
    setError(null);
    if (!confirm(`Send this ${signal} request ${repeat > 1 ? repeat + " times " : ""}to ${target}?`)) return;
    const body = { signal, otlp: text, route, repeat: +repeat, origin, edits: { shift_to_now: edits.shift_to_now, new_ids: edits.new_ids } };
    if (edits.service) body.edits.set_resource = { "service.name": edits.service };
    if (route === "direct") {
      if (destName) body.target = { destination: destName };
      else {
        const headers = {};
        adhoc.headers.split("\n").map((l) => l.trim()).filter(Boolean).forEach((l) => { const i = l.indexOf(":"); if (i > 0) headers[l.slice(0, i).trim()] = l.slice(i + 1).trim(); });
        body.target = { adhoc: { name: "ad-hoc", endpoint: adhoc.endpoint, protocol: adhoc.protocol, tls: { insecure: adhoc.insecure }, headers } };
      }
    }
    setBusy(true);
    try { const r = await api("/compose/send", { method: "POST", body }); setOpen(r.id); reloadResults(); }
    catch (e) { setError(e.message); }
    setBusy(false);
  };
  const format = () => {
    try { setText(JSON.stringify(JSON.parse(text), null, 2)); setError(null); } catch (e) { setError("Not valid JSON: " + e.message); }
  };
  const saveDraft = () => {
    const name = prompt("Draft name");
    if (!name) return;
    const d = { ...drafts, [name]: { signal, otlp: text } };
    localStorage.setItem("osk-drafts", JSON.stringify(d)); setDrafts(d);
  };
  const list = (results && results.results) || [];
  const sel = list.find((r) => r.id === open) || null;
  return html`<div class="split">
    <div class="stack">
      <div class="card">
        <div class="head"><h3>${origin === "resend" ? "Edit & resend captured data" : "Compose a custom OTLP request"}</h3>
          <div class="inline">
            <select value=${signal} onChange=${(e) => { setSignal(e.target.value); setKind(""); loadTemplate(e.target.value, ""); }}>${SIGNALS.map((x) => html`<option>${x}</option>`)}</select>
            <select value=${kind} onChange=${(e) => { setKind(e.target.value); loadTemplate(signal, e.target.value); }}>
              ${((kinds && kinds[signal]) || []).map((k) => html`<option value=${k}>template: ${k}</option>`)}</select>
            ${Object.keys(drafts).length > 0 && html`<select value="" onChange=${(e) => { const d = drafts[e.target.value]; if (d) { setSignal(d.signal); setText(d.otlp); } }}>
              <option value="">load draft…</option>${Object.keys(drafts).map((n) => html`<option>${n}</option>`)}</select>`}
          </div>
        </div>
        <textarea rows="26" spellcheck="false" value=${text} onInput=${(e) => setText(e.target.value)}></textarea>
        <div class="spread" style="margin-top:6px">
          <span class="hint">OTLP/JSON (hex trace/span ids). Placeholders: {{now}}, {{now-5s}}, {{trace_id}}, {{span_id}}, {{span_id:name}}, {{seq}}.</span>
          <span class="inline"><button class="ghost" onClick=${format}>Format</button><button class="ghost" onClick=${saveDraft}>Save draft</button></span>
        </div>
      </div>
      <div class="card">
        <div class="form-grid">
          <label class="field">Route<select value=${route} onChange=${(e) => setRoute(e.target.value)}>
            <option value="direct">direct to one target</option><option value="proxy">through the proxy (counted, captured, fanned out)</option></select></label>
          ${route === "direct" && html`<label class="field">Target<select value=${destName} onChange=${(e) => setDestName(e.target.value)}>
            <option value="">ad-hoc endpoint…</option>${destList.map((d) => html`<option value=${d.config.name}>${d.config.name} (${d.config.protocol} ${d.config.endpoint})</option>`)}</select></label>`}
          <label class="field">Repeat<input type="number" min="1" max="100" value=${repeat} onInput=${(e) => setRepeat(e.target.value)} /></label>
        </div>
        ${route === "direct" && !destName && html`<div class="form-grid" style="margin-top:12px">
          <label class="field" style="grid-column:span 2">Endpoint<input class="mono" value=${adhoc.endpoint} onInput=${(e) => setAdhoc({ ...adhoc, endpoint: e.target.value })} /></label>
          <label class="field">Protocol<select value=${adhoc.protocol} onChange=${(e) => setAdhoc({ ...adhoc, protocol: e.target.value })}><option>grpc</option><option>http/protobuf</option><option>http/json</option></select></label>
          <label class="check" style="align-self:end"><input type="checkbox" checked=${adhoc.insecure} onChange=${(e) => setAdhoc({ ...adhoc, insecure: e.target.checked })} /> plaintext</label>
          <label class="field" style="grid-column:1/-1">Headers ("key: value" per line)<textarea rows="2" value=${adhoc.headers} onInput=${(e) => setAdhoc({ ...adhoc, headers: e.target.value })}></textarea></label>
        </div>`}
        <div class="inline" style="margin-top:12px">
          <label class="check"><input type="checkbox" checked=${edits.shift_to_now} onChange=${(e) => setEdits({ ...edits, shift_to_now: e.target.checked })} /> shift timestamps to now</label>
          <label class="check"><input type="checkbox" checked=${edits.new_ids} onChange=${(e) => setEdits({ ...edits, new_ids: e.target.checked })} /> new trace/span ids</label>
          <label class="check">service.name <input value=${edits.service} placeholder="unchanged" onInput=${(e) => setEdits({ ...edits, service: e.target.value })} /></label>
        </div>
        ${error && html`<div class="banner error" style="margin-top:10px">${error}</div>`}
        <div class="inline" style="margin-top:12px"><button class="primary" disabled=${busy} onClick=${send}>${busy ? "Sending…" : "Send"}</button>
          <span class="hint">to ${target}. Requests carry the header x-otel-swissknife-resend, so the proxy never captures its own replays.</span></div>
      </div>
    </div>
    <div class="stack detail">
      <div class="card flush"><div class="head"><h3>Sends</h3></div>
        ${list.length === 0 ? html`<div class="empty">Nothing sent yet.</div>` : html`<table><tbody>${list.map((r) => html`<tr class="clickable ${sel && sel.id === r.id ? "selected" : ""}" onClick=${() => setOpen(r.id)}>
          <td class="mono">${fmtTime(r.at)}</td><td class="small">${r.origin} · ${r.signal} · ${r.items} items</td><td class="small trunc">${r.target}</td>
          <td>${summaryPills(r.attempts)}</td></tr>`)}</tbody></table>`}
      </div>
      ${sel && html`<div class="card"><${SendDetail} r=${sel} /></div>`}
    </div>
  </div>`;
}

function summaryPills(attempts) {
  const counts = {};
  attempts.forEach((a) => (counts[a.state] = (counts[a.state] || 0) + 1));
  return Object.entries(counts).map(([k, v]) => html`<${Pill} state=${k}>${v > 1 ? v + "× " : ""}${k}<//> `);
}

function SendDetail({ r }) {
  const [showBody, setShowBody] = useState(false);
  return html`<div>
    <h3>Send #${r.id}</h3>
    <div class="kv" style="margin-top:10px">
      <span>route</span><span>${r.route}</span><span>target</span><span>${r.target}${r.protocol ? " (" + r.protocol + ")" : ""}</span>
      ${r.url && html`<span>url</span><span>${r.url}</span>`}
      <span>items</span><span>${r.items}</span><span>size</span><span>${fmtBytes(r.bytes)} (protobuf)</span>
    </div>
    <div class="section-title">Backend answers</div>
    <table><tbody>${r.attempts.map((a) => html`<tr><td class="small">#${a.seq}</td><td><${Pill} state=${a.state} /></td>
      <td class="small">${a.code && html`<code>${a.code}</code> `}${a.latency_ms.toFixed(1)} ms${a.request_id ? html` · <a href="#/${r.signal}?tab=requests">request #${a.request_id}</a>` : ""}
        ${a.rejected ? html`<div>${a.rejected} items rejected${a.partial_message ? ": " + a.partial_message : ""}</div>` : ""}
        ${a.error && html`<div style="color:var(--bad);word-break:break-word">${a.error}</div>`}
        ${a.response_body && html`<pre class="json" style="margin-top:4px">${a.response_body}</pre>`}</td></tr>`)}</tbody></table>
    ${r.headers && html`<div class="section-title">Headers sent</div><div class="kv">${Object.entries(r.headers).map(([k, v]) => html`<span>${k}</span><span>${v}</span>`)}</div>`}
    ${r.reproduce && html`<div class="section-title">Reproduce</div>
      <pre class="json" style="max-height:140px;overflow:auto">${r.reproduce}</pre>
      <button class="ghost" style="margin-top:4px" onClick=${() => navigator.clipboard.writeText(r.reproduce)}>Copy command</button>`}
    <div class="section-title">Request sent</div>
    <button class="ghost" onClick=${() => setShowBody(!showBody)}>${showBody ? "Hide" : "Show"} OTLP/JSON body</button>
    ${showBody && html`<pre class="json" style="margin-top:6px">${(() => { try { return JSON.stringify(JSON.parse(r.body), null, 2); } catch { return r.body; } })()}</pre>`}
  </div>`;
}

// ---------- app shell ----------

function App() {
  const hash = useHash();
  const [live, setLive] = useState(true);
  const [path, qs] = hash.split("?");
  const query = new URLSearchParams(qs || "");
  const page = path.replace(/^\//, "") || "overview";
  const tabs = [["overview", "Overview"], ...SIGNALS.map((s) => [s, SIGNAL_TITLES[s]]), ["composer", "Composer"], ["destinations", "Destinations"], ["settings", "Receivers & settings"]];
  let body;
  if (SIGNALS.includes(page)) body = html`<${SignalPage} key=${page} signal=${page} query=${query} live=${live} />`;
  else if (page === "composer") body = html`<${Composer} live=${live} />`;
  else if (page === "destinations") body = html`<${Destinations} live=${live} />`;
  else if (page === "settings") body = html`<${Settings} live=${live} />`;
  else body = html`<${Overview} live=${live} />`;
  return html`<header class="top">
      <div class="brand">OTEL swissknife<span>OTLP troubleshooter</span></div>
      <nav class="tabs">${tabs.map(([k, l]) => html`<a href=${"#/" + k} class=${page === k ? "active" : ""}>${l}</a>`)}</nav>
      <div class="top-controls">
        <button onClick=${() => setLive(!live)} title="Pause or resume auto-refresh">${live ? "❚❚ Pause" : "▶ Live"}</button>
        <${ThemeToggle} />
      </div>
    </header>
    <main>${body}</main>`;
}

render(html`<${App} />`, document.getElementById("app"));
