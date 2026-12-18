// Shapes of the rate chart data in the stats answers (internal/stats).

// HistoryPoint is one second of a signal's history.
export interface HistoryPoint {
  t: number;
  items: number;
  requests: number;
  bytes: number;
  errors: number;
  rejected: number; // requests that the proxy refused
  failed: number; // items that destinations failed or refused
  samples?: number; // samples in the profiles (profiles)
  duration_p50_ms?: number; // span duration percentiles of the second (traces)
  duration_p95_ms?: number;
  duration_p99_ms?: number;
}

// ChartEvent is a mark on the rate chart: a config reload, faults on or
// off, or a destination down or up again.
export interface ChartEvent {
  t: number; // Unix seconds
  kind: string;
  text: string;
}

// ChartStats are the window numbers next to the chart.
export interface ChartStats {
  latency_p95_ms?: number; // p95 send latency to destinations, last 5 minutes
  span_duration?: { p50_ms: number; p95_ms: number; p99_ms: number }; // traces, last 5 minutes
}
