// The rate chart of a signal: items per second with errors and drops on
// the same scale, event marks, and the key numbers next to it.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { TimeChart, type Overlay } from "../components/chart";
import { api, message } from "../lib/api";
import { fmtMs, fmtNum } from "../lib/format";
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

function Legend(props: { noun: string; overlays: Overlay[] }): JSX.Element {
  return (
    <div class="legend" aria-label="legend">
      <span class="key">{props.noun}/s</span>
      {props.overlays.map((o) => (
        <span key={o.name} class={"key " + o.cls}>
          {o.name}
        </span>
      ))}
    </div>
  );
}

export function RateChart({ signal, d }: { signal: Signal; d: SignalDetail }): JSX.Element {
  const noun = d.item_noun;
  const overlays = overlaysOf(signal);
  const st = rateStats(signal, d.history);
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
        <h3>Last 5 minutes</h3>
        <div class="inline">
          <Legend noun={noun} overlays={overlays} />
          <button class="ghost small" onClick={() => void reset()}>
            Reset counters
          </button>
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
          value={(p: HistoryPoint) => p.items}
          unit={noun + "/s"}
          overlays={overlays}
          events={d.events}
          label={noun + ", errors and drops per second over the last 5 minutes"}
        />
        <div class="stats">
          <Stat label={noun + "/s now"} value={fmtNum(d.items_per_sec)} sub="10 s average" />
          <Stat label="peak/s" value={fmtNum(st.peak)} sub={clock(st.peakAt)} />
          <Stat label="p95 latency" value={fmtMs(d.latency_p95_ms)} sub="send to destinations" />
          {ERROR_NOTE[signal] && (
            <Stat label="error %" value={fmtPct(st.errorPct)} sub={ERROR_NOTE[signal]} />
          )}
          <FailedStat dests={d.destinations ?? []} />
        </div>
      </div>
    </div>
  );
}
