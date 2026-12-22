// The graph of the pipeline map: services → senders → receivers →
// (pipelines →) destinations, from the flows that the proxy saw.
import { fmtNum } from "./format";
import { type Signal, SIGNAL_TITLES } from "./types";

export interface MapFlow {
  signal: Signal;
  service: string;
  namespace?: string;
  sdk?: string;
  agent?: string | undefined;
  peer?: string;
  transport: string;
  items: number;
  requests: number;
  rate: number;
  first_seen: string;
  last_seen: string;
  active: boolean;
  /** The proxy counts the items, but does not send them (own telemetry). */
  not_forwarded?: boolean;
}

interface MapDest {
  name: string;
  protocol: string;
  signals: Signal[];
  disabled: boolean;
  health: string;
  sent_items: number;
  failed_items: number;
  dropped_requests: number;
  /** What the destination does before it sends (batching, …). */
  steps?: string[];
}

export interface MapStep {
  type: string;
  name?: string;
  kept_items: number;
  dropped_items: number;
  waiting_traces?: number;
}

export interface MapPipeline {
  signal: Signal;
  steps: MapStep[];
}

export interface MapReport {
  flows: MapFlow[];
  overflow: number;
  pipelines: MapPipeline[];
  destinations: MapDest[];
}

/** MapRow is one step in a box: its kind, its name, and what it took out. */
export interface MapRow {
  kind: string;
  name: string;
  value: string;
  title: string;
}

export interface MapNode {
  id: string;
  label: string;
  hint: string;
  items: number;
  rate: number;
  active: boolean;
  health?: string;
  /** The steps of a pipeline or of a destination. */
  rows?: MapRow[];
}

export interface MapEdge {
  from: string;
  to: string;
  items: number;
  rate: number;
  active: boolean;
}

export interface MapGraph {
  services: MapNode[];
  senders: MapNode[];
  receivers: MapNode[];
  pipelines: MapNode[];
  destinations: MapNode[];
  /** The lines from the services to the receivers. */
  edges: MapEdge[];
  /** The lines from the receivers to the destinations, without the pipelines. */
  direct: MapEdge[];
  /** The lines into and out of the pipelines. */
  piped: MapEdge[];
}

export function serviceOf(f: MapFlow): string {
  return (f.namespace ? f.namespace + "/" : "") + (f.service || "(no service)");
}

// The senders inside the proxy: their peer is their name.
const INTERNAL: Record<string, string> = {
  loadgen: "synthetic data (load generator)",
  replay: "replay",
  composer: "Send tool",
};

// senderOf names the sender of a flow: the agent and its address, the
// address alone when the agent is unknown, or a sender inside the proxy.
export function senderOf(f: MapFlow): string {
  const internal = f.peer ? INTERNAL[f.peer] : undefined;
  if (internal) {
    return internal;
  }
  return [f.agent, f.peer].filter(Boolean).join(" @ ") || "unknown sender";
}

type NodeRef = Pick<MapNode, "id" | "label" | "hint">;

function addNode(col: Map<string, MapNode>, ref: NodeRef, f: MapFlow): void {
  const n = col.get(ref.id) ?? { ...ref, items: 0, rate: 0, active: false };
  n.items += f.items;
  n.rate += f.rate;
  n.active ||= f.active;
  col.set(ref.id, n);
}

function addEdge(edges: Map<string, MapEdge>, n: MapEdge): void {
  const k = n.from + "→" + n.to;
  const e = edges.get(k) ?? { from: n.from, to: n.to, items: 0, rate: 0, active: false };
  e.items += n.items;
  e.rate += n.rate;
  e.active ||= n.active;
  edges.set(k, e);
}

const byItems = (a: MapNode, b: MapNode): number =>
  b.items - a.items || a.label.localeCompare(b.label);

// The names of the steps in a box.
const STEP_KINDS: Record<string, string> = {
  filter: "filter",
  transform: "transform",
  head_sampling: "head sampling",
  tail_sampling: "tail sampling",
};

function stepRow(s: MapStep): MapRow {
  const kind = STEP_KINDS[s.type] ?? s.type;
  const waiting = s.waiting_traces ? `${fmtNum(s.waiting_traces)} waiting` : "";
  const dropped = s.dropped_items ? `−${fmtNum(s.dropped_items)}` : "";
  const counts = `${fmtNum(s.kept_items)} items kept, ${fmtNum(s.dropped_items)} dropped`;
  return {
    kind,
    name: s.name ?? "",
    value: [dropped, waiting].filter(Boolean).join(" · "),
    title: [counts, waiting && `${waiting} traces`].filter(Boolean).join(", "),
  };
}

function destRows(d: MapDest): MapRow[] {
  const rows = (d.steps ?? []).map((s) => ({
    kind: s.replace("_", " "),
    name: "",
    value: "",
    title: "",
  }));
  if (d.failed_items > 0) {
    const n = fmtNum(d.failed_items);
    rows.push({ kind: "failed", name: "", value: `−${n}`, title: `${n} items did not arrive` });
  }
  return rows;
}

// keptShare is the part of the items of a signal that its steps let through.
function keptShare(p: MapPipeline | undefined): number {
  return (p?.steps ?? []).reduce((share, s) => {
    const all = s.kept_items + s.dropped_items;
    return all > 0 ? (share * s.kept_items) / all : share;
  }, 1);
}

const edge = (from: string, to: string, f: MapFlow, share = 1): MapEdge => ({
  from,
  to,
  items: f.items * share,
  rate: f.rate * share,
  active: f.active,
});

// buildGraph makes the columns and the edges between them.
export function buildGraph(rep: MapReport): MapGraph {
  const svc = new Map<string, MapNode>();
  const snd = new Map<string, MapNode>();
  const rcv = new Map<string, MapNode>();
  const pip = new Map<string, MapNode>();
  const edges = new Map<string, MapEdge>();
  const direct = new Map<string, MapEdge>();
  const piped = new Map<string, MapEdge>();
  const bySignal = new Map(rep.pipelines.map((p) => [p.signal, p]));
  const share = (f: MapFlow): number => keptShare(bySignal.get(f.signal));
  for (const f of rep.flows) {
    const s = "s:" + serviceOf(f);
    const p = "p:" + senderOf(f);
    const r = "r:" + f.transport;
    addNode(svc, { id: s, label: serviceOf(f), hint: f.sdk ? `SDK ${f.sdk}` : "" }, f);
    addNode(snd, { id: p, label: senderOf(f), hint: "" }, f);
    addNode(rcv, { id: r, label: f.transport, hint: "receiver" }, f);
    addEdge(edges, edge(s, p, f));
    addEdge(edges, edge(p, r, f));
    if (!f.not_forwarded) {
      const id = "x:" + f.signal;
      addNode(pip, { id, label: SIGNAL_TITLES[f.signal], hint: "" }, f);
      addEdge(piped, edge(r, id, f));
    }
  }
  const pipelines = rep.pipelines.flatMap((p) => {
    const n = pip.get("x:" + p.signal);
    return n ? [{ ...n, hint: p.steps.length ? "" : "no steps", rows: p.steps.map(stepRow) }] : [];
  });
  const dst: MapNode[] = [];
  for (const d of rep.destinations) {
    const id = "d:" + d.name;
    const flows = d.disabled ? [] : rep.flows.filter((f) => goesTo(f, d));
    dst.push({
      id,
      label: d.name,
      hint: d.protocol,
      items: d.sent_items,
      rate: flows.reduce((sum, f) => sum + f.rate * share(f), 0),
      active: flows.some((f) => f.active),
      health: d.health,
      rows: destRows(d),
    });
    for (const f of flows) {
      addEdge(direct, edge("r:" + f.transport, id, f, share(f)));
      addEdge(piped, edge("x:" + f.signal, id, f, share(f)));
    }
  }
  return {
    services: [...svc.values()].sort(byItems),
    senders: [...snd.values()].sort(byItems),
    receivers: [...rcv.values()].sort(byItems),
    pipelines,
    destinations: dst,
    edges: [...edges.values()],
    direct: [...direct.values()],
    piped: [...piped.values()],
  };
}

// goesTo tells if the proxy sends the items of a flow to the destination.
function goesTo(f: MapFlow, d: MapDest): boolean {
  return !f.not_forwarded && d.signals.includes(f.signal);
}

export function flowKey(f: MapFlow): string {
  return [f.signal, serviceOf(f), f.sdk, senderOf(f), f.transport].join("|");
}

// matches tells if a flow goes through the box id (s:, p:, r:, x: or d:
// and a name).
export function matches(f: MapFlow, id: string, rep: MapReport): boolean {
  const name = id.slice(2);
  if (id.startsWith("s:")) {
    return serviceOf(f) === name;
  }
  if (id.startsWith("p:")) {
    return senderOf(f) === name;
  }
  if (id.startsWith("r:")) {
    return f.transport === name;
  }
  if (id.startsWith("x:")) {
    return !f.not_forwarded && f.signal === name;
  }
  const d = rep.destinations.find((x) => x.name === name);
  return !!d && !d.disabled && goesTo(f, d);
}

// The columns of a flow that the Data flow card can filter on.
export const FLOW_COLUMNS = {
  service: { label: "Service", of: serviceOf },
  sender: { label: "Sender", of: senderOf },
  receiver: { label: "Receiver", of: (f: MapFlow) => f.transport },
  sdk: { label: "SDK", of: (f: MapFlow) => f.sdk ?? "" },
} as const;

export type FlowColumn = keyof typeof FLOW_COLUMNS;

/** columnValues are the values of a column in the flows, sorted. No column has no values. */
export function columnValues(flows: MapFlow[], col: FlowColumn | ""): string[] {
  return col ? [...new Set(flows.map(FLOW_COLUMNS[col].of))].sort() : [];
}

/**
 * filterReport keeps the flows whose column has the value. The proxy counts
 * the steps for a signal, not for a service, so a filtered report has the
 * steps without their counts.
 */
export function filterReport(rep: MapReport, col: FlowColumn | "", value: string): MapReport {
  if (!col || !value) {
    return rep;
  }
  const pipelines = rep.pipelines.map((p) => ({
    ...p,
    steps: p.steps.map((s) => ({ ...s, kept_items: 0, dropped_items: 0, waiting_traces: 0 })),
  }));
  return { ...rep, pipelines, flows: filterFlows(rep.flows, col, value) };
}

/** filterFlows keeps the flows whose column has the value; no column or an empty value keeps all. */
export function filterFlows(flows: MapFlow[], col: FlowColumn | "", value: string): MapFlow[] {
  return col && value ? flows.filter((f) => FLOW_COLUMNS[col].of(f) === value) : flows;
}
