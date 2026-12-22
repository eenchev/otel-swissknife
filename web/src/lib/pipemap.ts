// The graph of the pipeline map: services → senders → receivers →
// destinations, from the flows that the proxy saw.
import type { Signal } from "./types";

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
}

export interface MapReport {
  flows: MapFlow[];
  overflow: number;
  destinations: MapDest[];
}

export interface MapNode {
  id: string;
  label: string;
  hint: string;
  items: number;
  rate: number;
  active: boolean;
  health?: string;
}

export interface MapEdge {
  from: string;
  to: string;
  items: number;
  rate: number;
  active: boolean;
}

export interface MapGraph {
  columns: MapNode[][];
  edges: MapEdge[];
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

function addEdge(edges: Map<string, MapEdge>, add: MapEdge): void {
  const k = add.from + "→" + add.to;
  const e = edges.get(k) ?? { from: add.from, to: add.to, items: 0, rate: 0, active: false };
  e.items += add.items;
  e.rate += add.rate;
  e.active ||= add.active;
  edges.set(k, e);
}

const byItems = (a: MapNode, b: MapNode): number =>
  b.items - a.items || a.label.localeCompare(b.label);

// buildGraph makes the four columns and the edges between them.
export function buildGraph(rep: MapReport): MapGraph {
  const svc = new Map<string, MapNode>();
  const snd = new Map<string, MapNode>();
  const rcv = new Map<string, MapNode>();
  const edges = new Map<string, MapEdge>();
  for (const f of rep.flows) {
    const s = "s:" + serviceOf(f);
    const p = "p:" + senderOf(f);
    const r = "r:" + f.transport;
    addNode(svc, { id: s, label: serviceOf(f), hint: f.sdk ? `SDK ${f.sdk}` : "" }, f);
    addNode(snd, { id: p, label: senderOf(f), hint: "" }, f);
    addNode(rcv, { id: r, label: f.transport, hint: "receiver" }, f);
    addEdge(edges, { from: s, to: p, items: f.items, rate: f.rate, active: f.active });
    addEdge(edges, { from: p, to: r, items: f.items, rate: f.rate, active: f.active });
  }
  const dst: MapNode[] = [];
  for (const d of rep.destinations) {
    const id = "d:" + d.name;
    const flows = rep.flows.filter((f) => goesTo(f, d));
    const active = !d.disabled && flows.some((f) => f.active);
    dst.push({
      id,
      label: d.name,
      hint: d.protocol,
      items: d.sent_items,
      rate: d.disabled ? 0 : flows.reduce((sum, f) => sum + f.rate, 0),
      active,
      health: d.health,
    });
    if (d.disabled) {
      continue;
    }
    for (const f of flows) {
      addEdge(edges, {
        from: "r:" + f.transport,
        to: id,
        items: f.items,
        rate: f.rate,
        active: f.active,
      });
    }
  }
  return {
    columns: [
      [...svc.values()].sort(byItems),
      [...snd.values()].sort(byItems),
      [...rcv.values()].sort(byItems),
      dst,
    ],
    edges: [...edges.values()],
  };
}

// goesTo tells if the proxy sends the items of a flow to the destination.
function goesTo(f: MapFlow, d: MapDest): boolean {
  return !f.not_forwarded && d.signals.includes(f.signal);
}

export function flowKey(f: MapFlow): string {
  return [f.signal, serviceOf(f), f.sdk, senderOf(f), f.transport].join("|");
}

// matches tells if a flow goes through the box id (s:, p:, r: or d:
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

/** filterFlows keeps the flows whose column has the value; no column or an empty value keeps all. */
export function filterFlows(flows: MapFlow[], col: FlowColumn | "", value: string): MapFlow[] {
  return col && value ? flows.filter((f) => FLOW_COLUMNS[col].of(f) === value) : flows;
}
