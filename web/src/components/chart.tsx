// Single-series line + area over time with a crosshair tooltip.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { fmtNum } from "../lib/format";
import type { HistoryPoint } from "../lib/types";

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

interface Props {
  points: HistoryPoint[];
  value: (p: HistoryPoint) => number;
  unit: string;
  height?: number;
  compact?: boolean;
  label?: string;
}

const W = 800;

interface Geometry {
  x: (i: number) => number;
  y: (v: number) => number;
  padL: number;
  padR: number;
  padT: number;
  padB: number;
  n: number;
  max: number;
}

function geometry(vals: number[], h: number, compact: boolean): Geometry {
  const padL = compact ? 0 : 44;
  const padR = 8;
  const padT = 8;
  const padB = compact ? 2 : 20;
  const max = niceMax(Math.max(...vals, 0));
  const n = Math.max(vals.length - 1, 1);
  return {
    x: (i) => padL + (i / n) * (W - padL - padR),
    y: (v) => padT + (1 - v / max) * (h - padT - padB),
    padL,
    padR,
    padT,
    padB,
    n,
    max,
  };
}

function paths(vals: number[], g: Geometry): { line: string; area: string } {
  const line = vals
    .map((v, i) => `${i ? "L" : "M"}${g.x(i).toFixed(1)},${g.y(v).toFixed(1)}`)
    .join("");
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

function Axes({ g, h, span }: { g: Geometry; h: number; span: number }): JSX.Element {
  return (
    <>
      {[0, 0.5, 1].map((f) => {
        const v = f * g.max;
        return (
          <g key={f}>
            <line class="gridline" x1={g.padL} x2={W - g.padR} y1={g.y(v)} y2={g.y(v)} />
            <text class="axis-label" x={g.padL - 6} y={g.y(v) + 4} text-anchor="end">
              {fmtNum(v)}
            </text>
          </g>
        );
      })}
      {minuteTicks(span).map((i) => (
        <text key={i} class="axis-label" x={g.x(i)} y={h - 4} text-anchor={tickAnchor(i, span)}>
          {tickLabel(i, span)}
        </text>
      ))}
    </>
  );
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
  const { unit, height = 160, compact = false, label } = props;
  const [hover, setHover] = useState<number | null>(null);
  const shared = useSharedCursor();
  const points = props.points.slice(0, -1); // the current second is still filling up
  const si = shared === null ? -1 : points.findIndex((p) => p.t === shared);
  const vals = points.map(props.value);
  const g = geometry(vals, height, compact);
  const { line, area } = paths(vals, g);
  const onMove = (e: MouseEvent): void => {
    const r = (e.currentTarget as SVGElement).getBoundingClientRect();
    const px = ((e.clientX - r.left) / r.width) * W;
    const i = Math.round(((px - g.padL) / (W - g.padL - g.padR)) * g.n);
    const at = Math.max(0, Math.min(vals.length - 1, i));
    setHover(at);
    publishCursor(points[at]?.t ?? null);
  };
  const hv = hover === null ? undefined : vals[hover];
  const hp = hover === null ? undefined : points[hover];
  return (
    <div class="chart" role="img" aria-label={label ?? "time series"}>
      <svg
        viewBox={`0 0 ${String(W)} ${String(height)}`}
        onMouseMove={onMove}
        onMouseLeave={() => {
          setHover(null);
          publishCursor(null);
        }}
      >
        {!compact && <Axes g={g} h={height} span={points.length} />}
        <path class="area" d={area} />
        <path class="line" d={line} />
        {hover === null && si >= 0 && (
          <line class="cross" x1={g.x(si)} x2={g.x(si)} y1={g.padT} y2={height - g.padB} />
        )}
        {hover !== null && hv !== undefined && (
          <>
            <line class="cross" x1={g.x(hover)} x2={g.x(hover)} y1={g.padT} y2={height - g.padB} />
            <circle class="marker" cx={g.x(hover)} cy={g.y(hv)} r="4" />
          </>
        )}
        <rect x="0" y="0" width={W} height={height} fill="transparent" />
      </svg>
      {hover !== null && hv !== undefined && hp && (
        <div
          class="tooltip"
          style={{
            left: String((g.x(hover) / W) * 100) + "%",
            top: String((g.y(hv) / height) * 100) + "%",
          }}
        >
          <b>{fmtNum(hv, 2)}</b> {unit}
          <br />
          <span class="muted">
            {new Date(hp.t * 1000).toLocaleTimeString([], { hour12: false })}
          </span>
        </div>
      )}
    </div>
  );
}
