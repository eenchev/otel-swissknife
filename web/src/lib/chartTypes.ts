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
}

// ChartEvent is a mark on the rate chart: a config reload, faults on or
// off, or a destination down or up again.
export interface ChartEvent {
  t: number; // Unix seconds
  kind: string;
  text: string;
}
