// The rate chart of a signal, made for the view under it: items with
// errors and drops (Items), requests with refusals (Requests), bytes
// (Breakdown) or profiles (Flame graph). Each has event marks and the key
// numbers of its view next to it.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { TimeChart, type Overlay } from "../components/chart";
import { HeadAction } from "../components/ui";
import { api, message } from "../lib/api";
import { fmtBytes, fmtMs, fmtNum } from "../lib/format";
import type { DestFailed, HistoryPoint, Signal, SignalDetail } from "../lib/types";

// ERROR_NOTE tells what an error item is; metrics and profiles have none.
export const ERROR_NOTE: Partial<Record<Signal, string>> = {
  traces: "status ERROR",
  logs: "severity ≥ ERROR",
};

const dropped = (p: HistoryPoint): number => p.failed + p.rejected;

/** overlaysOf are the lines on top of the items: errors (when the signal has them) and drops. */
export function overlaysOf(signal: Signal): Overlay[] {
  const out: Overlay[] = [];
  if (ERROR_NOTE[signal]) {
    out.push({ name: "errors/s", value: (p) => p.errors, cls: "bad" });
  }
  out.push({ name: "dropped/s", value: dropped, cls: "warn" });
  return out;
}

/** RateStats are the numbers next to the chart. */
export interface RateStats {
  peak: number;
  peakAt: number | null;
  errorPct: number | null; // error items of all items; null for signals with no error items
}

/** rateStats is the peak of the complete seconds and the error share of the window. */
export function rateStats(signal: Signal, history: HistoryPoint[]): RateStats {
  const done = history.slice(0, -1); // the current second is still filling up
  let peak = 0;
  let peakAt: number | null = null;
  let items = 0;
  let errors = 0;
  for (const p of done) {
    if (p.items > peak) {
      peak = p.items;
      peakAt = p.t;
    }
    items += p.items;
    errors += p.errors;
  }
  const errorPct = ERROR_NOTE[signal] && items ? (errors / items) * 100 : null;
  return { peak, peakAt, errorPct };
}

const pctOf = (failed: number, items: number): number | null =>
  items ? (Math.min(failed, items) / items) * 100 : null;

/**
 * failedPct is the share of the sends that failed: the items that the
 * destinations failed of all items sent to them. Each destination counts its
 * own sends, so the total is never over 100%.
 */
export function failedPct(dests: DestFailed[]): number | null {
  let items = 0;
  let failed = 0;
  for (const d of dests) {
    items += d.items;
    failed += Math.min(d.failed, d.items);
  }
  return pctOf(failed, items);
}

const fmtPct = (v: number | null): string => (v === null ? "–" : fmtNum(v, 2) + "%");

// FailedStat is the total failed share, with one line for each destination.
function FailedStat({ dests }: { dests: DestFailed[] }): JSX.Element {
  return (
    <div class="stat">
      <div class="label">failed %</div>
      <div class="value">{fmtPct(failedPct(dests))}</div>
      <div class="sub">{dests.length ? "of sends, all destinations" : "nothing sent"}</div>
      {dests.length > 1 && (
        <ul class="dest-failed" aria-label="failed % per destination">
          {dests.map((d) => (
            <li key={d.name} title={`${fmtNum(d.failed)} of ${fmtNum(d.items)} items failed`}>
              <span class="trunc">{d.name}</span>
              <span class={d.failed ? "bad" : ""}>{fmtPct(pctOf(d.failed, d.items))}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function Stat(props: { label: string; value: string; sub: string }): JSX.Element {
  return (
    <div class="stat">
      <div class="label">{props.label}</div>
      <div class="value">{props.value}</div>
      <div class="sub">{props.sub}</div>
    </div>
  );
}

function clock(t: number | null): string {
  return t === null ? "no traffic" : new Date(t * 1000).toLocaleTimeString([], { hour12: false });
}

// Totals are the sums of the complete seconds of the window.
interface Totals {
  items: number;
  requests: number;
  bytes: number;
}

function totalsOf(history: HistoryPoint[]): Totals {
  const t: Totals = { items: 0, requests: 0, bytes: 0 };
  for (const p of history.slice(0, -1)) {
    t.items += p.items;
    t.requests += p.requests;
    t.bytes += p.bytes;
  }
  return t;
}

/** peakOf is the highest complete second of one value, and its time. */
export function peakOf(
  history: HistoryPoint[],
  value: (p: HistoryPoint) => number,
): { peak: number; peakAt: number | null } {
  let peak = 0;
  let peakAt: number | null = null;
  for (const p of history.slice(0, -1)) {
    if (value(p) > peak) {
      peak = value(p);
      peakAt = p.t;
    }
  }
  return { peak, peakAt };
}

// per is a / b, or null when b is 0.
const per = (a: number, b: number): number | null => (b ? a / b : null);

/** ChartView is what the chart of one view shows. */
export interface ChartView {
  title: string; // what the chart is about
  line: string; // the name of the main line
  value: (p: HistoryPoint) => number;
  fmt?: (v: number) => string;
  overlays: Overlay[];
  stats: JSX.Element;
}

const rejected: Overlay = { name: "rejected/s", value: (p) => p.rejected, cls: "bad" };
const bytesFmt = (v: number): string => fmtBytes(v);

function itemsView(signal: Signal, d: SignalDetail): ChartView {
  const noun = d.item_noun;
  const st = rateStats(signal, d.history);
  return {
    title: noun,
    line: noun + "/s",
    value: (p) => p.items,
    overlays: overlaysOf(signal),
    stats: (
      <>
        <Stat label={noun + "/s now"} value={fmtNum(d.items_per_sec)} sub="10 s average" />
        <Stat label="peak/s" value={fmtNum(st.peak)} sub={clock(st.peakAt)} />
        {ERROR_NOTE[signal] && (
          <Stat label="error %" value={fmtPct(st.errorPct)} sub={ERROR_NOTE[signal]} />
        )}
        <FailedStat dests={d.destinations ?? []} />
      </>
    ),
  };
}

function requestsView(d: SignalDetail): ChartView {
  const st = peakOf(d.history, (p) => p.requests);
  const t = totalsOf(d.history);
  return {
    title: "requests",
    line: "requests/s",
    value: (p) => p.requests,
    overlays: [rejected],
    stats: (
      <>
        <Stat label="requests/s now" value={fmtNum(d.requests_per_sec)} sub="10 s average" />
        <Stat label="peak/s" value={fmtNum(st.peak)} sub={clock(st.peakAt)} />
        <Stat
          label={d.item_noun + "/request"}
          value={fmtNum(per(t.items, t.requests))}
          sub="average of the window"
        />
        <Stat label="p95 latency" value={fmtMs(d.latency_p95_ms)} sub="send to destinations" />
        <FailedStat dests={d.destinations ?? []} />
      </>
    ),
  };
}

function bytesView(d: SignalDetail): ChartView {
  const st = peakOf(d.history, (p) => p.bytes);
  const t = totalsOf(d.history);
  const size = (v: number | null): string => (v === null ? "–" : fmtBytes(Math.round(v)));
  return {
    title: "throughput",
    line: "bytes/s",
    value: (p) => p.bytes,
    fmt: bytesFmt,
    overlays: [],
    stats: (
      <>
        <Stat label="throughput now" value={fmtBytes(d.bytes_per_sec) + "/s"} sub="uncompressed" />
        <Stat label="peak" value={fmtBytes(st.peak) + "/s"} sub={clock(st.peakAt)} />
        <Stat
          label={"size per " + singular(d.item_noun)}
          value={size(per(t.bytes, t.items))}
          sub="average of the window"
        />
        <Stat
          label="size per request"
          value={size(per(t.bytes, t.requests))}
          sub="average of the window"
        />
      </>
    ),
  };
}

function profilesView(d: SignalDetail): ChartView {
  const noun = d.item_noun;
  const t = totalsOf(d.history);
  const st = peakOf(d.history, (p) => p.items);
  return {
    title: noun,
    line: noun + "/s",
    value: (p) => p.items,
    overlays: [],
    stats: (
      <>
        <Stat label={noun + "/s now"} value={fmtNum(d.items_per_sec)} sub="10 s average" />
        <Stat label="peak/s" value={fmtNum(st.peak)} sub={clock(st.peakAt)} />
        <Stat label={noun + " received"} value={fmtNum(t.items)} sub="in the window" />
        <Stat label="requests" value={fmtNum(t.requests)} sub="in the window" />
      </>
    ),
  };
}

const capital = (s: string): string => s.charAt(0).toUpperCase() + s.slice(1);

// singular is the noun of one item: "spans" is "span", "data points" is "data point".
export function singular(noun: string): string {
  return noun.endsWith("s") ? noun.slice(0, -1) : noun;
}

/** chartView is the chart of one view of the signal page. */
export function chartView(view: string, signal: Signal, d: SignalDetail): ChartView {
  switch (view) {
    case "requests":
      return requestsView(d);
    case "breakdown":
      return bytesView(d);
    case "functions":
      return profilesView(d);
    default:
      return itemsView(signal, d);
  }
}

function Legend(props: { line: string; overlays: Overlay[] }): JSX.Element {
  return (
    <div class="legend" aria-label="legend">
      <span class="key">{props.line}</span>
      {props.overlays.map((o) => (
        <span key={o.name} class={"key " + o.cls}>
          {o.name}
        </span>
      ))}
    </div>
  );
}

export function RateChart(props: { signal: Signal; d: SignalDetail; view?: string }): JSX.Element {
  const { signal, d } = props;
  const v = chartView(props.view ?? "captures", signal, d);
  const names = [v.line, ...v.overlays.map((o) => o.name)].join(", ");
  const [err, setErr] = useState("");
  const reset = async (): Promise<void> => {
    if (!confirm("Reset all counters for " + signal + "?")) {
      return;
    }
    try {
      await api(`/stats/${signal}/reset`, { method: "POST" });
      setErr("");
    } catch (e) {
      // For example the recorded demo, which cannot reset counters.
      setErr("Reset counters did not work: " + message(e));
    }
  };
  return (
    <div class="card">
      <div class="head">
        <h3>{capital(v.title)}, last 5 minutes</h3>
        <div class="inline">
          <Legend line={v.line} overlays={v.overlays} />
          <HeadAction
            icon="reset"
            label="Reset"
            title="Reset counters"
            onClick={() => void reset()}
          />
        </div>
      </div>
      {err && (
        <p class="hint" role="alert" style={{ color: "var(--bad)", margin: "0 0 8px" }}>
          {err}
        </p>
      )}
      <div class="rate-chart">
        <TimeChart
          points={d.history}
          value={v.value}
          fmt={v.fmt}
          unit={v.line}
          overlays={v.overlays}
          events={d.events}
          label={names + " over the last 5 minutes"}
        />
        <div class="stats">{v.stats}</div>
      </div>
    </div>
  );
}
