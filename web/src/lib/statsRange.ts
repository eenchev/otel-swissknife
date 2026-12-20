// The time range of the rate chart: the live last 5 minutes, or a longer
// range from the stats history, which stays after the raw items expire.
import type { components } from "./api.gen";
import type { HistoryPoint, SignalDetail } from "./types";

type Schemas = components["schemas"];

/** HistoryAnswer is the stats history of a signal (GET /stats/{signal}/history). */
export type HistoryAnswer = Schemas["api.historyAnswer"];

/** LIVE is the range of the live per-second chart. */
export const LIVE = "5m";

export const RANGES: { value: string; label: string }[] = [
  { value: LIVE, label: "Last 5 minutes" },
  { value: "1h", label: "Last hour" },
  { value: "24h", label: "Last 24 hours" },
  { value: "7d", label: "Last 7 days" },
  { value: "30d", label: "Last 30 days" },
];

/** rangeLabel is the range for a title: "last 24 hours". */
export function rangeLabel(r: string): string {
  const label = RANGES.find((x) => x.value === r)?.label ?? RANGES[0]?.label ?? "";
  return label.charAt(0).toLowerCase() + label.slice(1);
}

const KEY = "osk-range";

/** chartRange is the range that the user chose last; the live 5 minutes by default. */
export function chartRange(): string {
  const r = localStorage.getItem(KEY);
  return RANGES.some((x) => x.value === r) && r ? r : LIVE;
}

export function setChartRange(r: string): void {
  if (r === LIVE) {
    localStorage.removeItem(KEY);
  } else {
    localStorage.setItem(KEY, r);
  }
}

/** perSecond turns a step total into the average per second of the step. */
export function perSecond(p: HistoryPoint, step: number): HistoryPoint {
  if (step <= 1) {
    return p;
  }
  const d = (v: number): number => v / step;
  return {
    ...p,
    requests: d(p.requests),
    items: d(p.items),
    bytes: d(p.bytes),
    errors: d(p.errors),
    rejected: d(p.rejected),
    failed: d(p.failed),
    samples: p.samples === undefined ? undefined : d(p.samples),
  };
}

/**
 * withHistory is the live detail with the chart and the window numbers of
 * the history: the points as per-second averages of each step, and the
 * totals and top lists of the range. The "now" numbers stay live.
 */
export function withHistory(d: SignalDetail, h: HistoryAnswer): SignalDetail {
  const step = h.step_seconds;
  return {
    ...d,
    history: (h.points ?? []).map((p) => perSecond(p, step)),
    events: h.totals.events ?? [],
    destinations: h.totals.destinations ?? [],
    latency_p95_ms: h.totals.latency_p95_ms ?? undefined,
    span_duration: h.totals.span_duration ?? undefined,
    top_names: h.top?.name ?? [],
    top_services: h.top?.service ?? [],
    range_items: h.totals.items,
  };
}

/** horizonOf is the raw horizon as Unix seconds, or undefined. */
export function horizonOf(iso: string | null | undefined): number | undefined {
  if (!iso) {
    return undefined;
  }
  const t = Date.parse(iso);
  return Number.isNaN(t) ? undefined : Math.floor(t / 1000);
}
