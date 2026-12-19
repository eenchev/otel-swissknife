// A line + area over time, with optional overlay lines (errors, drops) and
// event marks, and a crosshair tooltip.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { fmtAxis, fmtNum } from "../lib/format";
import type { ChartEvent, HistoryPoint } from "../lib/types";

function niceMax(v: number): number {
  if (v <= 0) {
    return 1;
  }
  const p = Math.pow(10, Math.floor(Math.log10(v)));
  for (const m of [1, 2, 2.5, 5, 10]) {
    if (m * p >= v) {
      return m * p;
    }
  }
  return 10 * p;
}

// tipNum writes a plain number with up to 2 decimals.
const tipNum = (v: number): string => fmtNum(v, 2);

/** Overlay is one more line on the chart, on the same scale. */
export interface Overlay {
  name: string;
  value: (p: HistoryPoint) => number;
  cls: "bad" | "warn";
}

interface Props {
  points: HistoryPoint[];
  value: (p: HistoryPoint) => number;
  unit: string;
  fmt?: (v: number) => string; // writes a value: the axis and the tooltip
  height?: number;
  compact?: boolean;
  label?: string;
  overlays?: Overlay[];
  events?: ChartEvent[];
}

// The color class of each event kind.
const EVENT_CLS: Record<string, string> = {
  reload: "info",
  fault_on: "warn",
  fault_off: "warn",
  down: "bad",
  up: "good",
};

// EVENT_NEAR is how many seconds from the cursor an event shows in the tooltip.
const EVENT_NEAR = 3;

// The chart width in SVG units. A phone gets fewer units, so the same
// pixels show larger text and a taller chart.
const W = 800;
const W_NARROW = 400;

// narrow is true on a phone-width screen.
function narrow(): boolean {
  return typeof window.matchMedia === "function" && window.matchMedia("(max-width: 760px)").matches;
}

interface Geometry {
  x: (i: number) => number;
  y: (v: number) => number;
  padL: number;
  padR: number;
  padT: number;
  padB: number;
  n: number;
  max: number;
  w: number; // the width in SVG units
}

// geometry maps n values, the highest being peak, onto the chart.
function geometry(
  count: number,
  peak: number,
  size: { w: number; h: number },
  compact: boolean,
): Geometry {
  const { w, h } = size;
  const padL = compact ? 0 : 44;
  const padR = 8;
  const padT = 8;
  const padB = compact ? 2 : 20;
  // A sparkline keeps some room above its line: a steady rate is a line,
  // not a filled bar. It has no axis, so it needs no round maximum, and
  // its changes use the full height.
  const max = compact ? peak * 1.25 || 1 : niceMax(peak);
  const n = Math.max(count - 1, 1);
  return {
    x: (i) => padL + (i / n) * (w - padL - padR),
    y: (v) => padT + (1 - v / max) * (h - padT - padB),
    padL,
    padR,
    padT,
    padB,
    n,
    max,
    w,
  };
}

function linePath(vals: number[], g: Geometry): string {
  return vals.map((v, i) => `${i ? "L" : "M"}${g.x(i).toFixed(1)},${g.y(v).toFixed(1)}`).join("");
}

function paths(vals: number[], g: Geometry): { line: string; area: string } {
  const line = linePath(vals, g);
  const end = g.x(vals.length - 1).toFixed(1);
  const base = g.y(0).toFixed(1);
  return { line, area: `${line}L${end},${base}L${g.x(0).toFixed(1)},${base}Z` };
}

function minuteTicks(span: number): number[] {
  const ticks: number[] = [];
  for (let k = 0; k * 60 <= span - 1; k++) {
    ticks.push(span - 1 - k * 60);
  }
  return ticks;
}

function tickLabel(i: number, span: number): string {
  return i === span - 1 ? "now" : "-" + String(Math.round((span - 1 - i) / 60)) + "m";
}

function tickAnchor(i: number, span: number): string {
  if (i === 0) {
    return "start";
  }
  return i === span - 1 ? "end" : "middle";
}

function Axes(props: {
  g: Geometry;
  h: number;
  span: number;
  fmt: ((v: number) => string) | undefined;
}): JSX.Element {
  const { g, h, span } = props;
  const fmt = props.fmt ?? fmtAxis;
  return (
    <>
      {axisTicks(g.max, fmt).map(({ v, label }) => (
        <g key={v}>
          <line class="gridline" x1={g.padL} x2={g.w - g.padR} y1={g.y(v)} y2={g.y(v)} />
          {label && (
            <text class="axis-label" x={g.padL - 6} y={g.y(v) + 4} text-anchor="end">
              {label}
            </text>
          )}
        </g>
      ))}
      {minuteTicks(span).map((i) => (
        <text key={i} class="axis-label" x={g.x(i)} y={h - 4} text-anchor={tickAnchor(i, span)}>
          {tickLabel(i, span)}
        </text>
      ))}
    </>
  );
}

// axisTicks are the gridlines at 0, half and the top. A unit that rounds,
// such as whole bytes, can make the half label the same as another one
// ("1 B" at 0.5 and 1): such a label is left out.
export function axisTicks(max: number, fmt: (v: number) => string): { v: number; label: string }[] {
  const ticks = [0, 0.5, 1].map((f) => ({ v: f * max, label: fmt(f * max) }));
  const [zero, half, top] = ticks;
  if (zero && half && top && (half.label === zero.label || half.label === top.label)) {
    half.label = "";
  }
  return ticks;
}

// Marks draws a dashed line with a dot on top for each event in the window.
function Marks(props: {
  g: Geometry;
  h: number;
  points: HistoryPoint[];
  events: ChartEvent[];
}): JSX.Element {
  const { g, h, points, events } = props;
  const t0 = points[0]?.t ?? 0;
  return (
    <>
      {events
        .filter((e) => e.t >= t0 && e.t - t0 < points.length)
        .map((e, i) => {
          const x = g.x(e.t - t0);
          const cls = "ev " + (EVENT_CLS[e.kind] ?? "info");
          return (
            <g key={String(e.t) + String(i)} class={cls}>
              <title>{e.text}</title>
              <line x1={x} x2={x} y1={g.padT} y2={h - g.padB} />
              <circle cx={x} cy={g.padT} r="3.5" />
            </g>
          );
        })}
    </>
  );
}

// Hit is the point under the pointer.
interface Hit {
  i: number;
  v: number;
  p: HistoryPoint;
}

function hitAt(i: number | null, vals: number[], points: HistoryPoint[]): Hit | null {
  const v = i === null ? undefined : vals[i];
  const p = i === null ? undefined : points[i];
  return i === null || v === undefined || p === undefined ? null : { i, v, p };
}

// Tip is the tooltip: every series at the point and the events near it.
function Tip(props: {
  hit: Hit;
  g: Geometry;
  h: number;
  unit: string;
  fmt: ((v: number) => string) | undefined;
  overlays: Overlay[];
  events: ChartEvent[];
}): JSX.Element {
  const { hit, g, h, unit, overlays, events } = props;
  const fmt = props.fmt ?? tipNum;
  const { p } = hit;
  const near = events.filter((e) => Math.abs(e.t - p.t) <= EVENT_NEAR);
  const x = g.x(hit.i) / g.w;
  const style = {
    left: String(x * 100) + "%",
    top: String((g.y(hit.v) / h) * 100) + "%",
    transform: tipShift(x),
  };
  return (
    <div class="tooltip" style={style}>
      <b>{fmt(hit.v)}</b> {unit}
      {overlays.map((o) => (
        <div key={o.name} class={"tip-" + o.cls}>
          <b>{fmt(o.value(p))}</b> {o.name}
        </div>
      ))}
      {near.map((e, i) => (
        <div key={i} class={"tip-" + (EVENT_CLS[e.kind] ?? "info")}>
          {e.text}
        </div>
      ))}
      <span class="muted tip-time">
        {new Date(p.t * 1000).toLocaleTimeString([], { hour12: false })}
      </span>
    </div>
  );
}

// tipShift keeps the tooltip inside the chart: near an edge it opens toward the
// middle, so a narrow card does not clip it.
export function tipShift(x: number): string {
  const dx = x < 0.25 ? "0%" : x > 0.75 ? "-100%" : "-50%";
  return "translate(" + dx + ", -110%)";
}

// The cursor of one chart shows on all charts of the page, at the same
// time. Only the chart under the pointer shows the tooltip. A window event
// carries the time (null when the pointer leaves).
const CURSOR = "osk-chart-cursor";

/** publishCursor tells the other charts the time under the pointer. */
export function publishCursor(t: number | null): void {
  window.dispatchEvent(new CustomEvent<number | null>(CURSOR, { detail: t }));
}

/** useSharedCursor is the time that a chart on the page has under the pointer. */
export function useSharedCursor(): number | null {
  const [t, setT] = useState<number | null>(null);
  useEffect(() => {
    const on = (e: Event): void => {
      setT((e as CustomEvent<number | null>).detail);
    };
    window.addEventListener(CURSOR, on);
    return () => {
      window.removeEventListener(CURSOR, on);
    };
  }, []);
  return t;
}

export function TimeChart(props: Props): JSX.Element {
  const { unit, height = 160, compact = false, label, overlays = [], events = [] } = props;
  const fmt = props.fmt;
  const [hover, setHover] = useState<number | null>(null);
  const shared = useSharedCursor();
  const points = props.points.slice(0, -1); // the current second is still filling up
  const si = shared === null ? -1 : points.findIndex((p) => p.t === shared);
  const vals = points.map(props.value);
  const extra = overlays.map((o) => points.map(o.value));
  const w = !compact && narrow() ? W_NARROW : W;
  const g = geometry(vals.length, Math.max(0, ...vals, ...extra.flat()), { w, h: height }, compact);
  const { line, area } = paths(vals, g);
  const onMove = (e: MouseEvent): void => {
    const r = (e.currentTarget as SVGElement).getBoundingClientRect();
    const px = ((e.clientX - r.left) / r.width) * g.w;
    const i = Math.round(((px - g.padL) / (g.w - g.padL - g.padR)) * g.n);
    const at = Math.max(0, Math.min(vals.length - 1, i));
    setHover(at);
    publishCursor(points[at]?.t ?? null);
  };
  const hit = hitAt(hover, vals, points);
  return (
    <div class="chart" role="img" aria-label={label ?? "time series"}>
      <svg
        viewBox={`0 0 ${String(g.w)} ${String(height)}`}
        onMouseMove={onMove}
        onMouseLeave={() => {
          setHover(null);
          publishCursor(null);
        }}
      >
        {!compact && <Axes g={g} h={height} span={points.length} fmt={fmt} />}
        <path class="area" d={area} />
        <path class="line" d={line} />
        {overlays.map((o, k) => (
          <path key={o.name} class={"line overlay " + o.cls} d={linePath(extra[k] ?? [], g)} />
        ))}
        <Marks g={g} h={height} points={points} events={events} />
        {hover === null && si >= 0 && (
          <line class="cross" x1={g.x(si)} x2={g.x(si)} y1={g.padT} y2={height - g.padB} />
        )}
        {hit && (
          <>
            <line class="cross" x1={g.x(hit.i)} x2={g.x(hit.i)} y1={g.padT} y2={height - g.padB} />
            <circle class="marker" cx={g.x(hit.i)} cy={g.y(hit.v)} r="4" />
          </>
        )}
        <rect x="0" y="0" width={g.w} height={height} fill="transparent" />
      </svg>
      {hit && (
        <Tip hit={hit} g={g} h={height} unit={unit} fmt={fmt} overlays={overlays} events={events} />
      )}
    </div>
  );
}
