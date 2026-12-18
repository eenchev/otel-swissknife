// The live map of the data flows: services → senders → receivers →
// destinations.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { ErrorBanner, Loading } from "../components/ui";
import { api } from "../lib/api";
import { fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import {
  buildGraph,
  type FlowColumn,
  filterFlows,
  matches,
  type MapEdge,
  type MapGraph,
  type MapNode,
  type MapReport,
} from "../lib/pipemap";
import { ColumnFilter, Flows, FlowsHead, SignalSelect } from "./pipelineFlows";

const COL_X = [0, 270, 540, 810];
const NODE_W = 190;
const NODE_H = 34;
const GAP = 10;
const TITLES = ["Services", "Senders", "Receivers", "Destinations"];

const y = (i: number): number => 24 + i * (NODE_H + GAP);

/**
 * slot is the row of box i of a column with n boxes, in a map with tall rows.
 * One box sits in the middle; more boxes spread evenly over all rows, so the
 * default map is symmetrical.
 */
export function slot(i: number, n: number, tall: number): number {
  return n <= 1 ? (tall - 1) / 2 : (i * (tall - 1)) / (n - 1);
}

// useDrag moves boxes of the map with the pointer. It keeps the offset of
// each moved box, in SVG units, until the page reloads.
interface Grab {
  id: string;
  x: number;
  y: number;
  from: [number, number];
}

function useDrag(): {
  offset: (id: string) => [number, number];
  start: (id: string, e: PointerEvent) => void;
  move: (e: PointerEvent) => void;
  end: () => void;
  moved: boolean;
} {
  const [offsets, setOffsets] = useState<Record<string, [number, number]>>({});
  const [grab, setGrab] = useState<Grab | null>(null);
  const [moved, setMoved] = useState(false);
  const offset = (id: string): [number, number] => offsets[id] ?? [0, 0];
  return {
    offset,
    moved,
    start: (id, e) => {
      setGrab({ id, x: e.clientX, y: e.clientY, from: offset(id) });
      setMoved(false);
    },
    move: (e) => {
      if (!grab || !(e.currentTarget instanceof Element)) {
        return;
      }
      // Screen pixels to SVG units: the SVG is 1000 units wide.
      const k = 1000 / Math.max(1, e.currentTarget.getBoundingClientRect().width);
      const dx = (e.clientX - grab.x) * k;
      const dy = (e.clientY - grab.y) * k;
      if (!moved && Math.hypot(dx, dy) < 4) {
        return;
      }
      setMoved(true);
      setOffsets((o) => ({ ...o, [grab.id]: [grab.from[0] + dx, grab.from[1] + dy] }));
    },
    end: () => {
      setGrab(null);
    },
  };
}

// positions are the top-left corners of the boxes, with their drag offsets.
function positions(
  cols: MapNode[][],
  tall: number,
  offset: (id: string) => [number, number],
): Map<string, [number, number]> {
  const pos = new Map<string, [number, number]>();
  cols.forEach((col, c) => {
    col.forEach((n, i) => {
      const [dx, dy] = offset(n.id);
      pos.set(n.id, [(COL_X[c] ?? 0) + dx, y(slot(i, col.length, tall)) + dy]);
    });
  });
  return pos;
}

function nodeStroke(n: MapNode, selected: boolean): string {
  if (n.health === "failing") {
    return "var(--bad)";
  }
  if (selected) {
    return "var(--text-primary)";
  }
  return n.active ? "var(--accent)" : "var(--border)";
}

function nodeHint(n: MapNode): string {
  const rate = n.active && n.rate > 0 ? `${fmtNum(n.rate)}/s` : "";
  return [n.hint, `${fmtNum(n.items)} items`, rate].filter(Boolean).join(" · ");
}

function Node(props: {
  n: MapNode;
  x: number;
  /** i is the row of the box; it can be between two rows. */
  i: number;
  offset: [number, number];
  selected: boolean;
  onSelect?: (id: string) => void;
  onGrab: (id: string, e: PointerEvent) => void;
}): JSX.Element {
  const { n, x, i, selected, onSelect } = props;
  const label = n.label.length > 28 ? n.label.slice(0, 27) + "…" : n.label;
  const failing = n.health === "failing" ? " (failing)" : "";
  return (
    <g
      class={onSelect ? "map-node clickable" : "map-node"}
      onClick={() => onSelect?.(n.id)}
      role={onSelect ? "button" : undefined}
      tabIndex={onSelect ? 0 : undefined}
      onKeyDown={(e) => {
        if (onSelect && (e.key === "Enter" || e.key === " ")) {
          e.preventDefault();
          onSelect(n.id);
        }
      }}
      aria-pressed={onSelect ? selected : undefined}
      aria-label={onSelect ? `${n.label}${failing}` : undefined}
      transform={`translate(${String(props.offset[0])},${String(props.offset[1])})`}
      onPointerDown={(e) => {
        props.onGrab(n.id, e);
      }}
    >
      <title>{`${n.label}${failing}: ${nodeHint(n)}${n.active ? "" : " (no items in the last minute)"}`}</title>
      <rect
        x={x}
        y={y(i)}
        width={NODE_W}
        height={NODE_H}
        rx={6}
        fill={selected ? "var(--surface-2)" : "var(--surface-1)"}
        stroke={nodeStroke(n, selected)}
        stroke-width={n.active || selected ? 1.5 : 1}
        stroke-dasharray={n.active ? undefined : "4 3"}
      />
      <text x={x + 8} y={y(i) + 15} font-size="12" fill="var(--text-primary)">
        {label}
      </text>
      <text x={x + 8} y={y(i) + 28} font-size="10" fill="var(--text-muted)">
        {nodeHint(n)}
      </text>
    </g>
  );
}

function Edge(props: {
  e: MapEdge;
  pos: Map<string, [number, number]>;
  max: number;
  dim: boolean;
}): JSX.Element | null {
  const { e, pos, max, dim } = props;
  const a = pos.get(e.from);
  const b = pos.get(e.to);
  if (!a || !b) {
    return null;
  }
  const [x1, y1] = [a[0] + NODE_W, a[1] + NODE_H / 2];
  const [x2, y2] = [b[0], b[1] + NODE_H / 2];
  const mid = (x1 + x2) / 2;
  const d = `M${String(x1)},${String(y1)} C${String(mid)},${String(y1)} ${String(mid)},${String(y2)} ${String(x2)},${String(y2)}`;
  return (
    <g opacity={dim ? 0.15 : 1}>
      <path
        d={d}
        fill="none"
        stroke={e.active ? "var(--accent)" : "var(--text-muted)"}
        stroke-opacity={e.active ? 0.6 : 0.4}
        stroke-width={1 + (5 * e.items) / Math.max(1, max)}
        stroke-dasharray={e.active ? undefined : "4 3"}
      />
      {e.active && <path d={d} class="map-flow" fill="none" />}
    </g>
  );
}

// Graph draws the columns. maxRows cuts long columns (with a "+N more"
// line); onSelect makes the boxes buttons, and selected dims the lines
// that do not touch the selected box.
//
// The boxes can be dragged to another place, and the lines follow them.
// The places are not saved: a reload puts the boxes back.
export function Graph(props: {
  g: MapGraph;
  maxRows?: number;
  selected?: string;
  onSelect?: (id: string) => void;
}): JSX.Element {
  const { g, maxRows = Infinity, selected } = props;
  const drag = useDrag();
  // A drag is not a click: the box is not selected after a drag.
  const onSelect = props.onSelect
    ? (id: string) => {
        if (!drag.moved) {
          props.onSelect?.(id);
        }
      }
    : undefined;
  const cols = g.columns.map((c) => c.slice(0, maxRows));
  const tall = Math.max(1, ...cols.map((c) => c.length));
  const pos = positions(cols, tall, drag.offset);
  const more = g.columns.map((c) => c.length - Math.min(c.length, maxRows));
  const rows = tall + (more.some((m) => m > 0) ? 1 : 0);
  const max = Math.max(1, ...g.edges.map((e) => e.items));
  return (
    <svg
      viewBox={`0 0 1000 ${String(y(rows))}`}
      width="100%"
      role="img"
      aria-label="Pipeline map"
      class="map-svg"
      onPointerMove={drag.move}
      onPointerUp={drag.end}
      onPointerLeave={drag.end}
    >
      {TITLES.map((t, c) => (
        <text key={t} x={COL_X[c]} y={14} font-size="11" fill="var(--text-secondary)">
          {t}
        </text>
      ))}
      {g.edges.map((e) => (
        <Edge
          key={e.from + e.to}
          e={e}
          pos={pos}
          max={max}
          dim={!!selected && e.from !== selected && e.to !== selected}
        />
      ))}
      {cols.map((col, c) =>
        col.map((n, i) => (
          <Node
            key={n.id}
            n={n}
            x={COL_X[c] ?? 0}
            i={slot(i, col.length, tall)}
            offset={drag.offset(n.id)}
            selected={n.id === selected}
            onSelect={onSelect}
            onGrab={drag.start}
          />
        )),
      )}
      {more.map((m, c) =>
        m > 0 ? (
          <text
            key={c}
            x={COL_X[c]}
            y={y(cols[c]?.length ?? 0) + 14}
            font-size="11"
            fill="var(--text-muted)"
          >
            +{m} more
          </text>
        ) : null,
      )}
    </svg>
  );
}

export function PipelineMap(props: { live: boolean }): JSX.Element {
  const [signal, setSignal] = useState("");
  const [filter, setFilter] = useState<{ col: FlowColumn | ""; value: string }>({
    col: "",
    value: "",
  });
  const [selected, setSelected] = useState<string | undefined>();
  const [rep, err, reload] = usePoll(
    () => api<MapReport>(signal ? `/map?signal=${signal}` : "/map"),
    [signal],
    3000,
    props.live,
  );
  if (!rep) {
    return err ? <ErrorBanner text={err} /> : <Loading />;
  }
  const clear = async (): Promise<void> => {
    await api("/map", { method: "DELETE" });
    reload();
  };
  const shown = { ...rep, flows: filterFlows(rep.flows, filter.col, filter.value) };
  return (
    <div class="card flush">
      <div class="head map-head">
        <h2>Data flow</h2>
        <span class="hint">
          {rep.flows.length} flows · dashed: no items in the last minute
          {rep.overflow > 0 && ` · ${fmtNum(rep.overflow)} items of flows not listed`}
        </span>
        <span class="map-filters">
          <SignalSelect value={signal} set={setSignal} />
          <ColumnFilter
            flows={rep.flows}
            col={filter.col}
            value={filter.value}
            set={(col, value) => {
              setFilter({ col, value });
            }}
          />
        </span>
        <button class="ghost small" onClick={() => void clear()}>
          Clear
        </button>
      </div>
      {rep.flows.length === 0 ? (
        <div class="empty">No data yet. Point an exporter to a receiver of the proxy.</div>
      ) : (
        <>
          <div class="map-scroll">
            <Graph
              g={buildGraph(shown)}
              selected={selected}
              onSelect={(id) => {
                setSelected(id === selected ? undefined : id);
              }}
            />
          </div>
          <FlowsHead
            selected={selected}
            clear={() => {
              setSelected(undefined);
            }}
          />
          <Flows
            rep={shown}
            flows={selected ? shown.flows.filter((f) => matches(f, selected, shown)) : shown.flows}
          />
        </>
      )}
    </div>
  );
}
