// A signal's page: stats, then captured items, requests or a breakdown.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { viewsOf } from "../components/sidebar";
import { Loading, scrollRegion } from "../components/ui";
import { api } from "../lib/api";
import { fmtBytes, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { AttrStat, AttrStats, Count, Signal, SignalDetail } from "../lib/types";
import { Captures } from "./captures";
import { Cardinality } from "./cardinality";
import { Insights } from "./insights";
import { ProfileFlame } from "./profileFlame";
import { Requests } from "./requests";
import { chartOpen } from "./chartStrip";
import { ERROR_NOTE, RateChart } from "./signalChart";
import { SpanMetrics } from "./spanMetrics";

// The view of the page is the "tab" of the URL. The analyses are lenses of
// the Insights view: their old tab names open their lens.
const LENSES = ["checks", "clock", "duplicates", "pii", "arrow", "diff"];

// tabOf is the view in the URL, when the signal has it. The old cardinality
// tab and lens open Breakdown, which has the cardinality now.
export function tabOf(s: Signal, q: string | null, lens: string | null = null): string {
  if (q === "cardinality" || (q === "insights" && lens === "cardinality")) {
    return "breakdown";
  }
  if (q && LENSES.includes(q)) {
    return "insights";
  }
  return viewsOf(s).find((v) => v.key === q)?.key ?? "captures";
}

// SignalTab shows the views that only one signal has.
function SignalTab(props: { signal: Signal; tab: string; live: boolean }): JSX.Element | null {
  const { signal, tab, live } = props;
  if (tab === "spanmetrics" && signal === "traces") {
    return <SpanMetrics />;
  }
  if (tab === "functions" && signal === "profiles") {
    return <ProfileFlame live={live} />;
  }
  return null;
}

export function SignalPage(props: {
  signal: Signal;
  query: URLSearchParams;
  live: boolean;
}): JSX.Element {
  const { signal, query, live } = props;
  // The view is in the URL: links and the back button work, and a view
  // that the next signal does not have falls back to the items.
  const tab = tabOf(signal, query.get("tab"), query.get("lens"));
  const lens =
    query.get("lens") ?? (LENSES.includes(query.get("tab") ?? "") ? query.get("tab") : null);
  const [detail] = usePoll(() => api<SignalDetail>(`/stats/${signal}`), [signal], 2000, live);
  return (
    <div class="stack">
      <SignalStats signal={signal} d={detail} view={tab} />
      <TabBody tab={tab} lens={lens} signal={signal} query={query} live={live} detail={detail} />
    </div>
  );
}

// TabBody is the content of the chosen tab.
function TabBody(props: {
  tab: string;
  lens: string | null;
  signal: Signal;
  query: URLSearchParams;
  live: boolean;
  detail: SignalDetail | null;
}): JSX.Element {
  const { tab, signal, query, live, detail } = props;
  return (
    <>
      {tab === "captures" && (
        <Captures
          signal={signal}
          initial={query.get("capture")}
          trace={query.get("trace") ?? ""}
          live={live}
        />
      )}
      {tab === "requests" && <Requests signal={signal} live={live} />}
      {tab === "insights" && <Insights signal={signal} lens={props.lens} live={live} />}
      <SignalTab signal={signal} tab={tab} live={live} />
      {tab === "breakdown" && detail && <Breakdown signal={signal} d={detail} live={live} />}
    </>
  );
}

function Tile(props: { label: string; value: string; sub: JSX.Element | string }): JSX.Element {
  return (
    <div class="tile">
      <div class="label">{props.label}</div>
      <div class="value">{props.value}</div>
      <div class="sub">{props.sub}</div>
    </div>
  );
}

function Tiles({ signal, d }: { signal: Signal; d: SignalDetail }): JSX.Element {
  const noun = d.item_noun;
  const perRequest = d.requests_per_sec
    ? fmtNum(d.items_per_sec / d.requests_per_sec) + " " + noun + "/request"
    : "–";
  const transports = Object.entries(d.by_transport);
  return (
    <div class="tiles">
      <Tile label="requests/s" value={fmtNum(d.requests_per_sec)} sub={perRequest} />
      <Tile label="throughput" value={fmtBytes(d.bytes_per_sec) + "/s"} sub="uncompressed" />
      <Tile
        label={"total " + noun}
        value={fmtNum(d.items)}
        sub={fmtNum(d.requests) + " requests"}
      />
      {ERROR_NOTE[signal] && (
        <Tile label={"error " + noun} value={fmtNum(d.error_items)} sub={ERROR_NOTE[signal]} />
      )}
      <Tile label="rejected" value={fmtNum(d.rejected)} sub="requests not decoded" />
      <div class="tile">
        <div class="label">by transport</div>
        <div class="sub" style={{ marginTop: "4px" }}>
          {transports.map(([k, v]) => (
            <div key={k}>
              {k}: <b>{fmtNum(v)}</b>
            </div>
          ))}
          {transports.length === 0 && "–"}
        </div>
      </div>
    </div>
  );
}

// SignalStats: the tiles show on Items only. Each view has its own chart
// (signalChart.tsx chartView); Insights has none, because its chart would
// be the one of Items.
function SignalStats(props: {
  signal: Signal;
  d: SignalDetail | null;
  view: string;
}): JSX.Element | null {
  const { signal, d, view } = props;
  // The tiles of Items show with the full chart only.
  const [open, setOpen] = useState(chartOpen);
  if (view === "insights") {
    return null;
  }
  if (!d) {
    return <Loading />;
  }
  return (
    <div class="stack">
      {view === "captures" && open && <Tiles signal={signal} d={d} />}
      <RateChart signal={signal} d={d} view={view} onOpen={setOpen} />
    </div>
  );
}

function TopTable({
  title,
  rows,
  total,
}: {
  title: string;
  rows: Count[];
  total: number;
}): JSX.Element {
  const max = Math.max(1, ...rows.map((r) => r.count));
  return (
    <div class="card flush">
      <div class="head">
        <h2>{title}</h2>
      </div>
      {rows.length === 0 ? (
        <div class="empty">No data yet.</div>
      ) : (
        <table class="top-table">
          <tbody>
            {rows.map((r) => (
              <tr key={r.key}>
                <td class="bar-cell trunc" title={r.key}>
                  <div class="bar" style={{ width: String((r.count / max) * 100) + "%" }} />
                  <span>{r.key}</span>
                </td>
                <td class="num" style={{ width: "90px" }}>
                  {fmtNum(r.count)}
                </td>
                <td class="num hint" style={{ width: "60px" }}>
                  {total ? ((r.count / total) * 100).toFixed(1) + "%" : ""}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

const NAME_TITLE: Record<Signal, string> = {
  traces: "Top span names",
  metrics: "Top metric names",
  logs: "Severities",
  profiles: "Top sample types",
};
const TYPE_TITLE: Record<Signal, string> = {
  traces: "Span kinds",
  metrics: "Metric types",
  logs: "Severity classes",
  profiles: "Sample types",
};

function Breakdown(props: { signal: Signal; d: SignalDetail; live: boolean }): JSX.Element {
  const { signal, d, live } = props;
  const [attrs] = usePoll(
    () => api<AttrStats>(`/stats/${signal}/attributes`),
    [signal],
    5000,
    live,
  );
  return (
    <div class="stack">
      <div class="row">
        <TopTable title={NAME_TITLE[signal]} rows={d.top_names} total={d.items} />
        <TopTable title="Top services (service.name)" rows={d.top_services} total={d.items} />
        <TopTable title={TYPE_TITLE[signal]} rows={d.types} total={d.items} />
      </div>
      {attrs && (
        <div class="row">
          <AttrTable title="Resource attributes seen" rows={attrs.resource} prefix="resource." />
          <AttrTable title="Item attributes seen" rows={attrs.item} prefix="attributes." />
        </div>
      )}
      {signal === "metrics" && <Cardinality live={live} />}
    </div>
  );
}

function AttrTable({
  title,
  rows,
  prefix,
}: {
  title: string;
  rows: AttrStat[];
  prefix: string;
}): JSX.Element {
  return (
    <div class="card flush">
      <div class="head">
        <h2>{title}</h2>
        <span class="hint">{rows.length} keys</span>
      </div>
      {rows.length === 0 ? (
        <div class="empty">No data yet.</div>
      ) : (
        <div
          class="table-wrap"
          style={{ maxHeight: "420px", overflow: "auto" }}
          {...scrollRegion(title)}
        >
          <table>
            <thead>
              <tr>
                <th>Key</th>
                <th class="num">Count</th>
                <th>Sample values</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.key}>
                  <td class="mono">
                    {prefix}
                    {r.key}
                  </td>
                  <td class="num">{fmtNum(r.count)}</td>
                  <td class="small">
                    {r.values.slice(0, 6).map((v) => (
                      <code key={v.key} style={{ marginRight: "8px" }}>
                        {v.key}
                      </code>
                    ))}
                    {r.values.length > 6 ? "…" : ""}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
