// The drawing of the Data flow map: the boxes, the lines between them, and
// the move that opens the pipelines between the receivers and the
// destinations.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { fmtNum } from "../lib/format";
import {
  type Box,
  layoutKey,
  layoutMap,
  type MapLayout,
  NODE_H,
  ROW_H,
  settle,
} from "../lib/mapLayout";
import type { MapEdge, MapGraph, MapNode, MapRow } from "../lib/pipemap";
import { ease, part, useSettle, useTween } from "../lib/tween";
import { type Drag, keepIn, useBlockScroll, useDrag } from "./mapDrag";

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

const cut = (s: string, max: number): string => (s.length > max ? s.slice(0, max - 1) + "…" : s);

// ROW_CHARS is about how many characters of a step fit in a box.
const ROW_CHARS = 35;

/** Rows are the steps of a box, on a line from top to bottom. show (0 to 1) brings them in one by one. */
function Rows(props: { b: Box; rows: MapRow[]; show: number }): JSX.Element {
  const { b, rows, show } = props;
  const top = b.y + NODE_H + 2;
  const mid = (i: number): number => top + i * ROW_H + ROW_H / 2;
  return (
    <>
      <path
        d={`M${String(b.x)},${String(top - 1)} h${String(b.w)}`}
        stroke="var(--border)"
        opacity={show}
      />
      {rows.length > 1 && (
        <path
          d={`M${String(b.x + 12)},${String(mid(0))} V${String(mid(rows.length - 1))}`}
          stroke="var(--text-muted)"
          stroke-opacity="0.5"
          opacity={show}
        />
      )}
      {rows.map((r, i) => {
        const p = part(show * (rows.length + 2), i, i + 3);
        return (
          <g key={r.kind + r.name} opacity={p} transform={`translate(${String((p - 1) * 6)},0)`}>
            <title>{[`${r.kind} ${r.name}`.trim(), r.title].filter(Boolean).join(": ")}</title>
            <circle cx={b.x + 12} cy={mid(i)} r="2.5" fill="var(--text-muted)" />
            <text x={b.x + 21} y={mid(i) + 3.5} font-size="10" fill="var(--text-primary)">
              <tspan fill={r.name ? "var(--text-muted)" : undefined}>{r.kind}</tspan>
              {r.name &&
                " " + cut(r.name, Math.max(6, ROW_CHARS - r.kind.length - r.value.length - 3))}
            </text>
            {r.value && (
              <text
                x={b.x + b.w - 8}
                y={mid(i) + 3.5}
                font-size="10"
                text-anchor="end"
                fill="var(--text-secondary)"
              >
                {r.value}
              </text>
            )}
          </g>
        );
      })}
    </>
  );
}

function Node(props: {
  b: Box;
  offset: [number, number];
  opacity: number;
  /** rows shows the steps, from 0 to 1. */
  rows: number;
  selected: boolean;
  onSelect: (id: string) => void;
  onGrab: (id: string, e: PointerEvent) => void;
}): JSX.Element {
  const { b, selected, onSelect } = props;
  const { n } = b;
  const failing = n.health === "failing" ? " (failing)" : "";
  return (
    <g
      class="map-node clickable"
      onClick={() => {
        onSelect(n.id);
      }}
      role="button"
      tabIndex={0}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onSelect(n.id);
        }
      }}
      aria-pressed={selected}
      opacity={props.opacity * b.fade}
      transform={`translate(${String(props.offset[0])},${String(props.offset[1])})`}
      onPointerDown={(e) => {
        props.onGrab(n.id, e);
      }}
    >
      {/* The title is the tooltip and, with no aria-label, the name of the button. */}
      <title>{`${n.label}${failing}: ${nodeHint(n)}${n.active ? "" : " (no items in the last minute)"}`}</title>
      <rect
        x={b.x}
        y={b.y}
        width={b.w}
        height={b.h}
        rx={6}
        fill={selected ? "var(--surface-2)" : "var(--surface-1)"}
        stroke={nodeStroke(n, selected)}
        stroke-width={n.active || selected ? 1.5 : 1}
        stroke-dasharray={n.active ? undefined : "4 3"}
      />
      <text x={b.x + 8} y={b.y + 15} font-size="12" fill="var(--text-primary)">
        {cut(n.label, 28)}
      </text>
      <text x={b.x + 8} y={b.y + 28} font-size="10" fill="var(--text-muted)">
        {nodeHint(n)}
      </text>
      {props.rows > 0 && !!n.rows?.length && <Rows b={b} rows={n.rows} show={props.rows} />}
    </g>
  );
}

function Edge(props: {
  e: MapEdge;
  boxes: Map<string, Box>;
  max: number;
  opacity: number;
}): JSX.Element | null {
  const { e, boxes, max } = props;
  const a = boxes.get(e.from);
  const b = boxes.get(e.to);
  if (!a || !b) {
    return null;
  }
  const [x1, y1] = [a.x + a.w, a.y + a.h / 2];
  const [x2, y2] = [b.x, b.y + b.h / 2];
  const mid = (x1 + x2) / 2;
  // The opacity is on the strokes: a browser darkens the background a little
  // under each group that is almost transparent, and many lines make it a
  // dark square.
  const opacity = props.opacity * Math.min(a.fade, b.fade);
  const d = `M${String(x1)},${String(y1)} C${String(mid)},${String(y1)} ${String(mid)},${String(y2)} ${String(x2)},${String(y2)}`;
  return (
    <g>
      <path
        d={d}
        fill="none"
        stroke={e.active ? "var(--accent)" : "var(--text-muted)"}
        stroke-opacity={(e.active ? 0.6 : 0.4) * opacity}
        stroke-width={1 + (5 * e.items) / Math.max(1, max)}
        stroke-dasharray={e.active ? undefined : "4 3"}
      />
      {e.active && <path d={d} class="map-flow" fill="none" stroke-opacity={opacity} />}
    </g>
  );
}

// Titles are the names of the columns.
function Titles(props: { l: MapLayout; show: number }): JSX.Element {
  return (
    <>
      {props.l.columns.map((c) => (
        <text
          key={c.key}
          x={c.x}
          y={14}
          font-size="11"
          fill="var(--text-secondary)"
          opacity={c.key === "pipelines" ? props.show : 1}
        >
          {c.title}
        </text>
      ))}
    </>
  );
}

// useLayout is the layout to draw now. When the data brings, removes or
// moves a box, the boxes glide from where they are to their new places.
function useLayout(g: MapGraph, open: number): MapLayout {
  const key = layoutKey(g);
  const [p, was] = useSettle(key);
  const [last, setLast] = useState({ key, g, from: layoutMap(g, open) });
  let from = last.from;
  if (last.key !== key) {
    // What the last frame drew, also when it was on its way.
    from = settle(from, layoutMap(last.g, open), ease(was));
    setLast({ key, g, from });
  }
  return settle(from, layoutMap(g, open), ease(p));
}

// dragged moves the boxes to where the user put them, inside the map.
function dragged(l: MapLayout, drag: Drag): Map<string, Box> {
  const out = new Map<string, Box>();
  for (const b of l.columns.flatMap((c) => c.boxes)) {
    const [dx, dy] = keepIn([b.x, b.y], drag.offset(b.n.id), [l.width, l.height], [b.w, b.h]);
    out.set(b.n.id, { ...b, x: b.x + dx, y: b.y + dy });
  }
  return out;
}

// Graph draws the columns. A click on a box selects it, and selected dims
// the lines that do not touch the selected box. pipelines shows the
// pipelines, with a move.
//
// The boxes can be dragged to another place, and the lines follow them.
// The places are not saved: a reload puts the boxes back.
export function Graph(props: {
  g: MapGraph;
  pipelines: boolean;
  selected?: string | undefined;
  onSelect: (id: string) => void;
}): JSX.Element {
  const { g, selected } = props;
  const p = useTween(props.pipelines);
  // The parts of the move: the room opens, then the pipelines come in.
  const show = part(p, 0.4, 1);
  const l = useLayout(g, ease(part(p, 0, 0.8)));
  const home = new Map(l.columns.flatMap((c) => c.boxes).map((b) => [b.n.id, b]));
  const drag = useDrag(l.width, (id, off) => {
    const b = home.get(id);
    return b ? keepIn([b.x, b.y], off, [l.width, l.height], [b.w, b.h]) : off;
  });
  // A drag is not a click: the box is not selected after a drag.
  const onSelect = (id: string): void => {
    if (!drag.wasMoved()) {
      props.onSelect(id);
    }
  };
  const boxes = dragged(l, drag);
  const max = Math.max(1, ...[...g.edges, ...g.direct].map((e) => e.items));
  const svg = useBlockScroll(drag.blockScroll);
  const lines = (es: MapEdge[], opacity: number): JSX.Element[] | false =>
    opacity > 0 &&
    es.map((e) => (
      <Edge
        key={e.from + e.to}
        e={e}
        boxes={boxes}
        max={max}
        opacity={opacity * (selected && e.from !== selected && e.to !== selected ? 0.15 : 1)}
      />
    ));
  return (
    <svg
      ref={svg}
      viewBox={`0 0 ${String(l.width)} ${String(l.height)}`}
      width="100%"
      style={{ maxWidth: `${String(l.width)}px` }}
      role="img"
      aria-label="Pipeline map"
      class={"map-svg" + (drag.active ? " dragging" : "")}
      onPointerMove={drag.move}
      onPointerUp={drag.end}
      onPointerCancel={drag.end}
      onPointerLeave={drag.end}
    >
      <Titles l={l} show={show} />
      {lines(g.edges, 1)}
      {lines(g.direct, 1 - part(p, 0, 0.5))}
      {lines(g.piped, show)}
      {l.columns
        .filter((c) => c.key !== "pipelines" || show > 0)
        .flatMap((c) =>
          c.boxes.map((b) => (
            <Node
              key={b.n.id}
              b={b}
              offset={offsetOf(b, boxes)}
              opacity={c.key === "pipelines" ? part(show, 0, 0.6) : 1}
              rows={show}
              selected={b.n.id === selected}
              onSelect={onSelect}
              onGrab={drag.start}
            />
          )),
        )}
    </svg>
  );
}

// offsetOf is how far the user moved a box.
function offsetOf(b: Box, boxes: Map<string, Box>): [number, number] {
  const to = boxes.get(b.n.id) ?? b;
  return [to.x - b.x, to.y - b.y];
}
