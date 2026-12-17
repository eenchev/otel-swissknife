// A signal's page: stats, then captured items, requests or a breakdown.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { TimeChart } from "../components/chart";
import { Loading, Seg } from "../components/ui";
import { api } from "../lib/api";
import { fmtBytes, fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { AttrStat, AttrStats, Count, HistoryPoint, Signal, SignalDetail } from "../lib/types";
import { ArrowSizes } from "./arrowSizes";
import { CaptureDiff } from "./captureDiff";
import { Captures } from "./captures";
import { Cardinality } from "./cardinality";
import { Checks } from "./checks";
import { ClockSkew } from "./clockSkew";
import { Duplicates } from "./duplicates";
import { PII } from "./pii";
import { ProfileFunctions } from "./profileFunctions";
import { Requests } from "./requests";
import { SpanMetrics } from "./spanMetrics";
import { TailSampling } from "./tailSampling";

type Tab =
  | "captures"
  | "requests"
  | "breakdown"
  | "checks"
  | "cardinality"
  | "sampling"
  | "clock"
  | "duplicates"
  | "pii"
  | "arrow"
  | "diff"
  | "spanmetrics"
  | "functions";
const TABS: readonly (readonly [Tab, string])[] = [
  ["captures", "Captured items"],
  ["requests", "Requests & backend answers"],
  ["breakdown", "Breakdown"],
  ["checks", "Checks"],
  ["clock", "Clock skew"],
  ["duplicates", "Duplicates"],
  ["pii", "PII"],
  ["arrow", "OTel Arrow"],
  ["diff", "Compare"],
];
const METRIC_TABS = [...TABS, ["cardinality", "Cardinality"] as const];
const TRACE_TABS = [
  ...TABS,
  ["sampling", "Tail sampling"] as const,
  ["spanmetrics", "Span metrics"] as const,
];
const PROFILE_TABS = [...TABS, ["functions", "Functions"] as const];
const SIGNAL_TABS: Partial<Record<Signal, readonly (readonly [Tab, string])[]>> = {
  metrics: METRIC_TABS,
  traces: TRACE_TABS,
  profiles: PROFILE_TABS,
};

function tabsFor(s: Signal): readonly (readonly [Tab, string])[] {
  return SIGNAL_TABS[s] ?? TABS;
}

// tabOf is the tab in the URL, when the signal has it.
export function tabOf(s: Signal, q: string | null): Tab {
  return tabsFor(s).find(([k]) => k === q)?.[0] ?? "captures";
}

// SignalTab shows the tabs that only one signal has.
function SignalTab(props: { signal: Signal; tab: Tab; live: boolean }): JSX.Element | null {
  const { signal, tab, live } = props;
  if (tab === "cardinality" && signal === "metrics") {
    return <Cardinality live={live} />;
  }
  if (tab === "sampling" && signal === "traces") {
    return <TailSampling />;
  }
  if (tab === "spanmetrics" && signal === "traces") {
    return <SpanMetrics />;
  }
  if (tab === "functions" && signal === "profiles") {
    return <ProfileFunctions live={live} />;
  }
  return null;
}

export function SignalPage(props: {
  signal: Signal;
  query: URLSearchParams;
  live: boolean;
}): JSX.Element {
  const { signal, query, live } = props;
  // The tab is in the URL: links and the back button work, and a tab
  // that the next signal does not have falls back to the captures.
  const tab = tabOf(signal, query.get("tab"));
  const setTab = (t: Tab): void => {
    location.hash = `#/${signal}?tab=${t}`;
  };
  const [detail] = usePoll(() => api<SignalDetail>(`/stats/${signal}`), [signal], 2000, live);
  return (
    <div class="stack">
      <SignalStats signal={signal} d={detail} />
      <div class="spread">
        <Seg options={tabsFor(signal)} value={tab} onChange={setTab} />
      </div>
      <TabBody tab={tab} signal={signal} query={query} live={live} detail={detail} />
    </div>
  );
}

// TabBody is the content of the chosen tab.
function TabBody(props: {
  tab: Tab;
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
      {tab === "checks" && <Checks signal={signal} live={live} />}
      {tab === "clock" && <ClockSkew signal={signal} live={live} />}
      {tab === "duplicates" && <Duplicates signal={signal} live={live} />}
      {tab === "pii" && <PII signal={signal} live={live} />}
      {tab === "arrow" && <ArrowSizes signal={signal} live={live} />}
      {tab === "diff" && <CaptureDiff signal={signal} />}
      <SignalTab signal={signal} tab={tab} live={live} />
      {tab === "breakdown" && detail && <Breakdown signal={signal} d={detail} live={live} />}
    </>
  );
}

type Metric = "items" | "requests" | "bytes" | "errors";
// ERROR_NOTE tells what an error item is; metrics and profiles have none.
const ERROR_NOTE: Partial<Record<Signal, string>> = {
  traces: "status ERROR",
  logs: "severity ≥ ERROR",
};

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
      <Tile label={noun + "/s"} value={fmtNum(d.items_per_sec)} sub="10 s average" />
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

function SignalStats({ signal, d }: { signal: Signal; d: SignalDetail | null }): JSX.Element {
  const [metric, setMetric] = useState<Metric>("items");
  if (!d) {
    return <Loading />;
  }
  const units: Record<Metric, string> = {
    items: d.item_noun + "/s",
    requests: "requests/s",
    bytes: "bytes/s",
    errors: "error items/s",
  };
  const metrics = (Object.keys(units) as Metric[])
    .filter((k) => k !== "errors" || ERROR_NOTE[signal])
    .map((k) => [k, k] as const);
  const reset = async (): Promise<void> => {
    if (confirm("Reset all counters for " + signal + "?")) {
      await api(`/stats/${signal}/reset`, { method: "POST" });
    }
  };
  return (
    <div class="stack">
      <Tiles signal={signal} d={d} />
      <div class="card">
        <div class="head">
          <h3>Last 5 minutes · {units[metric]}</h3>
          <div class="inline">
            <Seg options={metrics} value={metric} onChange={setMetric} />
            <button class="ghost small" onClick={() => void reset()}>
              Reset counters
            </button>
          </div>
        </div>
        <TimeChart
          points={d.history}
          value={(p: HistoryPoint) => p[metric]}
          unit={units[metric]}
          label={units[metric] + " over the last 5 minutes"}
        />
      </div>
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
        <h3>{title}</h3>
      </div>
      {rows.length === 0 ? (
        <div class="empty">No data yet.</div>
      ) : (
        <table>
          <tbody>
            {rows.map((r) => (
              <tr key={r.key}>
                <td class="bar-cell trunc">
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
        <h3>{title}</h3>
        <span class="hint">{rows.length} keys</span>
      </div>
      {rows.length === 0 ? (
        <div class="empty">No data yet.</div>
      ) : (
        <div class="table-wrap" style={{ maxHeight: "420px", overflow: "auto" }}>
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
