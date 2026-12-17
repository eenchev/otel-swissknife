// The graph of the pipeline map: services → senders → receivers →
// destinations, from the flows that the proxy saw.
import type { Signal } from "./types";

export interface MapFlow {
  signal: Signal;
  service: string;
  namespace?: string;
  sdk?: string;
  agent?: string;
  peer?: string;
  transport: string;
  items: number;
  requests: number;
  first_seen: string;
  last_seen: string;
  active: boolean;
}

export interface MapDest {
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
  active: boolean;
  health?: string;
}

export interface MapEdge {
  from: string;
  to: string;
  items: number;
  active: boolean;
}

export interface MapGraph {
  columns: MapNode[][];
  edges: MapEdge[];
}

export function serviceOf(f: MapFlow): string {
  return (f.namespace ? f.namespace + "/" : "") + (f.service || "(no service.name)");
}

export function senderOf(f: MapFlow): string {
  return [f.agent || "unknown agent", f.peer].filter(Boolean).join(" @ ");
}

function addNode(col: Map<string, MapNode>, id: string, label: string, hint: string, f: MapFlow): void {
  const n = col.get(id) ?? { id, label, hint, items: 0, active: false };
  n.items += f.items;
  n.active ||= f.active;
  col.set(id, n);
}

function addEdge(edges: Map<string, MapEdge>, from: string, to: string, items: number, active: boolean): void {
  const k = from + "→" + to;
  const e = edges.get(k) ?? { from, to, items: 0, active: false };
  e.items += items;
  e.active ||= active;
  edges.set(k, e);
}

const byItems = (a: MapNode, b: MapNode): number => b.items - a.items || a.label.localeCompare(b.label);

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
    addNode(svc, s, serviceOf(f), f.sdk ? `SDK ${f.sdk}` : "", f);
    addNode(snd, p, senderOf(f), "", f);
    addNode(rcv, r, f.transport, "receiver", f);
    addEdge(edges, s, p, f.items, f.active);
    addEdge(edges, p, r, f.items, f.active);
  }
  const dst: MapNode[] = [];
  for (const d of rep.destinations) {
    const id = "d:" + d.name;
    const flows = rep.flows.filter((f) => d.signals.includes(f.signal));
    const active = !d.disabled && flows.some((f) => f.active);
    dst.push({ id, label: d.name, hint: d.protocol, items: d.sent_items, active, health: d.health });
    if (d.disabled) {
      continue;
    }
    for (const f of flows) {
      addEdge(edges, "r:" + f.transport, id, f.items, f.active);
    }
  }
  return {
    columns: [[...svc.values()].sort(byItems), [...snd.values()].sort(byItems), [...rcv.values()].sort(byItems), dst],
    edges: [...edges.values()],
  };
}

// rates gives items per second for each flow, from two reports.
export function rates(prev: MapReport | null, cur: MapReport, seconds: number): Map<string, number> {
  const out = new Map<string, number>();
  if (!prev || seconds <= 0) {
    return out;
  }
  const before = new Map(prev.flows.map((f) => [flowKey(f), f.items]));
  for (const f of cur.flows) {
    const b = before.get(flowKey(f));
    if (b !== undefined) {
      out.set(flowKey(f), Math.max(0, f.items - b) / seconds);
    }
  }
  return out;
}

export function flowKey(f: MapFlow): string {
  return [f.signal, serviceOf(f), f.sdk, senderOf(f), f.transport].join("|");
}
