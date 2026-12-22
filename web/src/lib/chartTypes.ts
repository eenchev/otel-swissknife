// Shapes of the rate chart data in the stats answers (internal/stats).

import type { components } from "./api.gen";

type Schemas = components["schemas"];

// HistoryPoint is one second of a signal's history.
export type HistoryPoint = Schemas["stats.Point"];

// ChartEvent is a mark on the rate chart: a config reload, faults on or
// off, or a destination down or up again.
export type ChartEvent = Schemas["stats.Event"];

// ChartStats are the window numbers next to the chart.
export interface ChartStats {
  latency_p95_ms?: number; // p95 send latency to destinations, last 5 minutes
  span_duration?: { p50_ms: number; p95_ms: number; p99_ms: number }; // traces, last 5 minutes
}

export interface Histogram {
  bounds: number[];
  counts: number[];
  count: number;
  sum: number;
  p50: number;
  p95: number;
  p99: number;
}
