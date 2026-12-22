// A signal's page: stats, then captured items, requests or a breakdown.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { viewsOf } from "../components/sidebar";
import { Loading, scrollRegion } from "../components/ui";
import { api } from "../lib/api";
import { onMain } from "../lib/features";
import { fmtBytes, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import { useMorph } from "../lib/morph";
import type { AttrStat, AttrStats, Count, Signal, SignalDetail } from "../lib/types";
import { Captures } from "./captures";
import { Cardinality } from "./cardinality";
import { Insights } from "./insights";
import { ProfileFlame } from "./profileFlame";
import { Requests } from "./requests";
import { chartOpen } from "./chartStrip";
import type { ChartRange } from "./chartRange";
import { ERROR_NOTE, RateChart } from "./signalChart";
import {
  chartRange,
  horizonOf,
  LIVE,
  rangeLabel,
  setChartRange,
  withHistory,
  type HistoryAnswer,
} from "../lib/statsRange";
import { SpanMetrics } from "./spanMetrics";

// tabOf is the view in the URL (its "tab"), when the signal has it.
export function tabOf(s: Signal, q: string | null): string {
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
  const tab = tabOf(signal, query.get("tab"));
  const lens = query.get("lens");
  const [live5m] = usePoll(() => api<SignalDetail>(`/stats/${signal}`), [signal], 2000, live);
  const [range, detail] = useRange(signal, live, live5m);
  return (
    <div class="stack">
      <SignalStats signal={signal} d={detail} view={tab} range={range} />
      <TabBody
        tab={tab}
        lens={lens}
        signal={signal}
        query={query}
        live={live}
        detail={detail}
        range={range.value}
      />
    </div>
  );
}

// HISTORY_POLL is how often a longer range reads the stats history again.
const HISTORY_POLL = 15000;

/**
 * useRange is the time range of the chart. A range longer than the live
 * 5 minutes reads the stats history; the detail then has its chart, its
 * window numbers and its top lists.
 */
function useRange(
  signal: Signal,
  live: boolean,
  d: SignalDetail | null,
): [ChartRange, SignalDetail | null] {
  const [value, setValue] = useState(chartRange);
  const [instance, setInstance] = useState("");
  const of = instance ? `&instance=${encodeURIComponent(instance)}` : "";
  const [hist, err] = usePoll(
    () =>
      value === LIVE
        ? Promise.resolve(null)
        : api<HistoryAnswer>(`/stats/${signal}/history?range=${value}&top=20${of}`),
    [signal, value, instance],
    HISTORY_POLL,
    live,
  );
  const set = (r: string): void => {
    setChartRange(r);
    setValue(r);
  };
  const on = value !== LIVE && hist !== null;
  const range: ChartRange = {
    value,
    set,
    step: on ? hist.step_seconds : 1,
    horizon: on ? horizonOf(hist.raw_horizon) : undefined,
    err: value === LIVE ? null : err,
    instances: on && instance === "" ? (hist.instances ?? undefined) : undefined,
    missing: on ? (hist.missing ?? undefined) : undefined,
    instance,
    setInstance: onMain() && value !== LIVE ? setInstance : undefined,
  };
  return [range, d && on ? withHistory(d, hist) : d];
}

// TabBody is the content of the chosen tab.
function TabBody(props: {
  tab: string;
  lens: string | null;
  signal: Signal;
  query: URLSearchParams;
  live: boolean;
  detail: SignalDetail | null;
  range: string;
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
      {tab === "breakdown" && detail && (
        <Breakdown signal={signal} d={detail} live={live} range={props.range} />
      )}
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
        <div class="sub mt-1">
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
  range: ChartRange;
}): JSX.Element | null {
  const { signal, d, view } = props;
  // The tiles of Items show with the full chart only.
  const [open, setOpen] = useState(chartOpen);
  // The fold and unfold of the chart (and the tiles) is smooth.
  const morph = useMorph(open ? "open" : "folded");
  if (view === "insights") {
    return null;
  }
  if (!d) {
    return <Loading />;
  }
  return (
    <div class="stack" ref={morph}>
      {view === "captures" && open && <Tiles signal={signal} d={d} />}
      <RateChart signal={signal} d={d} view={view} onOpen={setOpen} range={props.range} />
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
                <td class="num w-90">{fmtNum(r.count)}</td>
                <td class="num hint w-60">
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

function Breakdown(props: {
  signal: Signal;
  d: SignalDetail;
  live: boolean;
  range: string;
}): JSX.Element {
  const { signal, d, live, range } = props;
  const [attrs] = usePoll(
    () => api<AttrStats>(`/stats/${signal}/attributes`),
    [signal],
    5000,
    live,
  );
  return (
    <div class="stack">
      {range !== LIVE && (
        <p class="hint m-0">
          Names and services: {rangeLabel(range)}, from the stats history (the top of each hour).
          Types and attributes: since the start or the last reset.
        </p>
      )}
      <div class="row">
        <TopTable title={NAME_TITLE[signal]} rows={d.top_names} total={d.range_items ?? d.items} />
        <TopTable
          title="Top services (service.name)"
          rows={d.top_services}
          total={d.range_items ?? d.items}
        />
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
        <div class="table-wrap scroll-420" {...scrollRegion(title)}>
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
                  <td class="small sample-values">
                    {r.values.slice(0, 6).map((v) => (
                      <code key={v.key} class="mr-2">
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
