// The rate chart of a signal: items per second with errors and drops on
// the same scale, event marks, and the key numbers next to it.
import type { JSX } from "preact";

import { TimeChart, type Overlay } from "../components/chart";
import { api } from "../lib/api";
import { fmtMs, fmtNum } from "../lib/format";
import type { HistoryPoint, Signal, SignalDetail } from "../lib/types";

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
  errorPct: number | null;
}

/**
 * rateStats is the peak of the complete seconds and the error share of the
 * window: error items for traces and logs, failed items for the others.
 */
export function rateStats(signal: Signal, history: HistoryPoint[]): RateStats {
  const done = history.slice(0, -1); // the current second is still filling up
  let peak = 0;
  let peakAt: number | null = null;
  let items = 0;
  let bad = 0;
  for (const p of done) {
    if (p.items > peak) {
      peak = p.items;
      peakAt = p.t;
    }
    items += p.items;
    bad += ERROR_NOTE[signal] ? p.errors : p.failed;
  }
  return { peak, peakAt, errorPct: items ? (bad / items) * 100 : null };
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
  const reset = async (): Promise<void> => {
    if (confirm("Reset all counters for " + signal + "?")) {
      await api(`/stats/${signal}/reset`, { method: "POST" });
    }
  };
  const pct = st.errorPct === null ? "–" : fmtNum(st.errorPct, 2) + "%";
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
          <Stat
            label={ERROR_NOTE[signal] ? "error %" : "failed %"}
            value={pct}
            sub={ERROR_NOTE[signal] ?? "at destinations"}
          />
        </div>
      </div>
    </div>
  );
}
