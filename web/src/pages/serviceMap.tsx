// The service map of one trace: a box per service, and an arrow where a
// span of one service calls a span of another service.
import type { JSX } from "preact";

import { fmtMs } from "../lib/format";
import type { ServiceEdge, ServiceGraph, ServiceNode } from "../lib/trace";

const NODE_W = 150;
const NODE_H = 44;
const COL = 250; // the distance between two columns
const ROW = 64; // the distance between two boxes in a column
const PAD = 8;

type Pos = Map<string, [number, number]>;

// order sorts each column by the mean row of the callers in the columns
// before it, so the arrows cross less. The first column is by name.
function order(cols: ServiceNode[][], edges: ServiceEdge[]): void {
  const row = new Map<string, number>();
  cols.forEach((col, c) => {
    const mean = (n: ServiceNode): number => {
      const rs = edges
        .filter((e) => e.to === n.name && row.has(e.from))
        .map((e) => row.get(e.from) ?? 0);
      return rs.length ? rs.reduce((a, b) => a + b, 0) / rs.length : Infinity;
    };
    col.sort((a, b) => (c === 0 ? 0 : mean(a) - mean(b)) || a.name.localeCompare(b.name));
    col.forEach((n, i) => row.set(n.name, i));
  });
}

// layout puts the services in columns by their hops from the root span.
function layout(g: ServiceGraph): { pos: Pos; w: number; h: number } {
  const byLayer = new Map<number, ServiceNode[]>();
  for (const n of g.nodes) {
    byLayer.set(n.layer, [...(byLayer.get(n.layer) ?? []), n]);
  }
  const cols = [...byLayer.keys()].sort((a, b) => a - b).map((l) => byLayer.get(l) ?? []);
  order(cols, g.edges);
  const pos: Pos = new Map();
  cols.forEach((col, c) => {
    col.forEach((n, i) => {
      pos.set(n.name, [PAD + c * COL, PAD + i * ROW]);
    });
  });
  const rows = Math.max(1, ...cols.map((c) => c.length));
  return {
    pos,
    w: PAD * 2 + (cols.length - 1) * COL + NODE_W,
    h: PAD * 2 + (rows - 1) * ROW + NODE_H,
  };
}

function count(n: number, one: string): string {
  return `${String(n)} ${one}${n === 1 ? "" : "s"}`;
}

function cut(s: string, n: number): string {
  return s.length > n ? s.slice(0, n - 1) + "…" : s;
}

function Box(props: { n: ServiceNode; at: [number, number]; selected: boolean }): JSX.Element {
  const { n, selected } = props;
  const [x, y] = props.at;
  const sub = count(n.spans, "span");
  const errs = n.errors > 0 ? " · " + count(n.errors, "error") : "";
  return (
    <g class="map-node">
      <title>{`${n.name}: ${sub}${errs}`}</title>
      <rect
        x={x}
        y={y}
        width={NODE_W}
        height={NODE_H}
        rx={6}
        fill={selected ? "var(--surface-2)" : "var(--surface-1)"}
        stroke={n.errors > 0 ? "var(--bad)" : selected ? "var(--text-primary)" : "var(--accent)"}
        stroke-width={1.5}
      />
      <text x={x + 10} y={y + 18} font-size="12" fill="var(--text-primary)">
        {cut(n.name, 21)}
      </text>
      <text x={x + 10} y={y + 34} font-size="10" fill={errs ? "var(--bad)" : "var(--text-muted)"}>
        {sub + errs}
      </text>
    </g>
  );
}

function Arrow({ e, pos }: { e: ServiceEdge; pos: Pos }): JSX.Element | null {
  const a = pos.get(e.from);
  const b = pos.get(e.to);
  if (!a || !b) {
    return null;
  }
  // A call back to an earlier column goes from the bottom of the boxes.
  const back = b[0] <= a[0];
  const [x1, y1] = back ? [a[0] + NODE_W / 2, a[1] + NODE_H] : [a[0] + NODE_W, a[1] + NODE_H / 2];
  const [x2, y2] = back ? [b[0] + NODE_W / 2, b[1] + NODE_H] : [b[0], b[1] + NODE_H / 2];
  const bend = back ? Math.max(y1, y2) + ROW / 2 : 0;
  const mx = (x1 + x2) / 2;
  const d = back
    ? `M${String(x1)},${String(y1)} C${String(x1)},${String(bend)} ${String(x2)},${String(bend)} ${String(x2)},${String(y2)}`
    : `M${String(x1)},${String(y1)} C${String(mx)},${String(y1)} ${String(mx)},${String(y2)} ${String(x2)},${String(y2)}`;
  const color = e.errors > 0 ? "var(--bad)" : "var(--text-muted)";
  const label = `${count(e.calls, "call")} · ${fmtMs(e.dur / e.calls)}`;
  return (
    <g>
      <title>{`${e.from} → ${e.to}: ${label}${e.errors ? ", " + count(e.errors, "error") : ""}`}</title>
      <path d={d} fill="none" stroke={color} stroke-width={1.5} marker-end="url(#sm-arrow)" />
      <text
        x={back ? mx : x2 - 10}
        y={back ? bend - 4 : y2 - 5}
        font-size="10"
        text-anchor={back ? "middle" : "end"}
        fill={color}
      >
        {label}
      </text>
    </g>
  );
}

// ServiceMap draws the graph. selected marks the service of the open span.
export function ServiceMap(props: { g: ServiceGraph; selected?: string }): JSX.Element {
  const { g, selected } = props;
  if (!g.nodes.length) {
    return <div class="empty">No spans of this trace are captured.</div>;
  }
  const { pos, w, h } = layout(g);
  const hasBack = g.edges.some((e) => (pos.get(e.to)?.[0] ?? 0) <= (pos.get(e.from)?.[0] ?? 0));
  const height = h + (hasBack ? ROW / 2 : 0);
  return (
    <svg
      viewBox={`0 0 ${String(w)} ${String(height)}`}
      width="100%"
      style={{ maxWidth: String(w) + "px" }}
      role="img"
      aria-label="Service map of this trace"
      class="map-svg"
    >
      <defs>
        <marker
          id="sm-arrow"
          viewBox="0 0 10 10"
          refX="9"
          refY="5"
          markerWidth="7"
          markerHeight="7"
          orient="auto-start-reverse"
        >
          <path d="M0,0 L10,5 L0,10 z" fill="var(--text-muted)" />
        </marker>
      </defs>
      {g.edges.map((e) => (
        <Arrow key={e.from + "→" + e.to} e={e} pos={pos} />
      ))}
      {g.nodes.map((n) => (
        <Box key={n.name} n={n} at={pos.get(n.name) ?? [0, 0]} selected={n.name === selected} />
      ))}
    </svg>
  );
}
