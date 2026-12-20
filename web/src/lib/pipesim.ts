// Types and helpers of the pipeline simulation (POST /pipeline/simulate).

export interface SimCount {
  requests: number;
  items: number;
  traces: number;
}

export interface SimReason {
  reason: string;
  items: number;
}

export interface SimStage {
  name: "input" | "transforms" | "sampling" | "routing";
  in: SimCount;
  out: SimCount;
  reasons: SimReason[];
}

export interface SimBackend {
  endpoint: string;
  items: number;
  traces: number;
}

/** SimDelivery is the replay of the queue, workers and retries. */
export interface SimDelivery {
  answers: "capture" | "faults" | "none";
  attempts: number;
  retried: number;
  failed: number;
  queue_full: number;
  max_queue: number;
  max_delay_ms: number;
}

export interface SimDestination {
  name: string;
  primary: boolean;
  disabled: boolean;
  signals: string[] | null;
  routed: SimCount;
  sent: SimCount;
  batching: boolean;
  backends?: SimBackend[];
  over_limit: number;
  delivery?: SimDelivery;
  reasons: SimReason[];
}

const ANSWERS: Record<SimDelivery["answers"], string> = {
  capture: "answers of the capture",
  faults: "fault injection",
  none: "no answers: all OK at once",
};

/** deliveryText sums up the replay of the queue and the retries. */
export function deliveryText(d: SimDelivery | undefined): string {
  if (!d) {
    return "";
  }
  const parts = [
    `${d.attempts.toLocaleString("en-US")} ${d.attempts === 1 ? "attempt" : "attempts"}`,
  ];
  if (d.retried > 0) {
    parts.push(`${d.retried.toLocaleString("en-US")} retried`);
  }
  if (d.max_queue > 0) {
    parts.push(`queue up to ${d.max_queue.toLocaleString("en-US")}`);
  }
  if (d.max_delay_ms > 0) {
    parts.push(
      `max delay ${d.max_delay_ms.toLocaleString("en-US", { maximumFractionDigits: 1 })} ms`,
    );
  }
  parts.push(ANSWERS[d.answers]);
  return parts.join(" · ");
}

export interface SimReport {
  stages: SimStage[];
  destinations: SimDestination[];
  notes: string[];
}

export interface SimResult {
  capture: string;
  items: number;
  capped: boolean;
  current: SimReport;
  draft: SimReport;
}

export const STAGE_TITLES: Record<SimStage["name"], string> = {
  input: "Input",
  transforms: "Transforms and filters",
  sampling: "Sampling",
  routing: "Routing",
};

/** delta is the signed difference with thousands separators, "±0" when equal. */
export function delta(draft: number, current: number): string {
  const d = draft - current;
  if (d === 0) {
    return "±0";
  }
  const n = Math.abs(d).toLocaleString("en-US");
  return d > 0 ? `+${n}` : `-${n}`;
}

/** destRows pairs the destinations of both reports by name, in the order
 * of the draft, then the ones only in the current pipeline. */
export interface DestRow {
  name: string;
  cur?: SimDestination;
  draft?: SimDestination;
}

export function destRows(r: SimResult): DestRow[] {
  const cur = new Map(r.current.destinations.map((d) => [d.name, d]));
  const rows: DestRow[] = r.draft.destinations.map((d) => ({
    name: d.name,
    cur: cur.get(d.name),
    draft: d,
  }));
  const seen = new Set(rows.map((x) => x.name));
  for (const d of r.current.destinations) {
    if (!seen.has(d.name)) {
      rows.push({ name: d.name, cur: d });
    }
  }
  return rows;
}
