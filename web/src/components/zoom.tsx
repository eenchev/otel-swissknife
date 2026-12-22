// Zoom of a drawing, such as the Data flow map, inside a box of a fixed
// size. Fit shows all of the drawing. The − and + buttons zoom around the
// centre with a short animation; Ctrl/⌘ + wheel (or a touchpad pinch)
// zooms around the pointer; a drag (or two fingers on a touch screen)
// moves the zoomed drawing. Only a CSS transform changes, so the page does
// not move and the drawing keeps its layout.
import type { JSX } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";

import type { Moves } from "../pages/mapDrag";

export const ZOOM_MAX = 4;
const STEP = 1.25;

/** View is the scale k and the move (x, y), in pixels of the box. */
export interface View {
  k: number;
  x: number;
  y: number;
}

export const FIT: View = { k: 1, x: 0, y: 0 };

/**
 * Size is the box (w × h px) and the empty margin m at each side of the
 * drawing at Fit: the drawing is w − 2m wide, in the middle.
 */
export type Size = [w: number, h: number, m?: number];

/**
 * clampView keeps the zoom between Fit and ZOOM_MAX. Up and down, the
 * drawing covers the box. Sideways, a drawing wider than the box covers it
 * (no margin shows), and a narrower one stays in the middle.
 */
export function clampView(v: View, w: number, h: number, m = 0): View {
  const k = Math.round(Math.min(ZOOM_MAX, Math.max(1, v.k)) * 100) / 100;
  const keep = (n: number, low: number, high: number): number =>
    Math.min(high, Math.max(low, n)) + 0;
  const dw = (w - 2 * m) * k;
  const x = dw >= w ? keep(v.x, w - (m * k + dw), -m * k) : (w - dw) / 2 - m * k;
  return { k, x: x + 0, y: keep(v.y, h * (1 - k), 0) };
}

/** zoomAt multiplies the zoom by f; the point p of the box (size: w × h px) stays in its place. */
export function zoomAt(v: View, f: number, p: [number, number], size: Size): View {
  const k = v.k * f;
  const [px, py] = p;
  return clampView({ k, x: px - ((px - v.x) / v.k) * k, y: py - ((py - v.y) / v.k) * k }, ...size);
}

interface Gesture {
  start: View;
  points: [number, number][];
}

function centre(p: [number, number][]): [number, number] {
  const n = Math.max(1, p.length);
  return [p.reduce((s, q) => s + q[0], 0) / n, p.reduce((s, q) => s + q[1], 0) / n];
}

function spread(p: [number, number][]): number {
  const [a, b] = p;
  return a && b ? Math.max(1, Math.hypot(a[0] - b[0], a[1] - b[1])) : 1;
}

/** moved is the view of a gesture: one pointer moves the drawing, two also zoom it. */
export function moved(g: Gesture, now: [number, number][], size: Size): View {
  const [sx, sy] = centre(g.points);
  const [cx, cy] = centre(now);
  const f = now.length > 1 && g.points.length > 1 ? spread(now) / spread(g.points) : 1;
  const z = zoomAt(g.start, f, [sx, sy], size);
  return clampView({ ...z, x: z.x + cx - sx, y: z.y + cy - sy }, ...size);
}

export interface Viewport {
  view: View;
  /** smooth is true while a button zoom animates. */
  smooth: boolean;
  zoomBy: (f: number) => void;
  fit: () => void;
}

// sizeOf is the size of the frame and the margin beside the drawing in it
// (its first svg, at its layout size before the transform).
function sizeOf(el: HTMLElement): Size {
  const r = el.getBoundingClientRect();
  const w = r.width || 1;
  const svg = el.querySelector("svg");
  const m = svg ? Math.max(0, (w - svg.clientWidth) / 2) : 0;
  return [w, r.height || 1, m];
}

function pointIn(el: HTMLElement, e: PointerEvent | WheelEvent): [number, number] {
  const r = el.getBoundingClientRect();
  return [e.clientX - r.left, e.clientY - r.top];
}

// skip is true for a press that is for something in the drawing: the drag
// of a box with a mouse or pen, or a box that follows the finger.
function skip(e: PointerEvent, frame: HTMLElement): boolean {
  if (frame.querySelector(".dragging")) {
    return true;
  }
  return (
    e.pointerType !== "touch" && e.target instanceof Element && !!e.target.closest(".map-node")
  );
}

type SetView = (f: (v: View) => View) => void;

// listen adds the wheel and pointer listeners to the frame. view() gives
// the view now. It returns the function that removes them.
function listen(
  el: HTMLElement,
  view: () => View,
  setView: SetView,
  setSmooth: (s: boolean) => void,
): () => void {
  const points = new Map<number, [number, number]>();
  let gesture: Gesture | null = null;
  const restart = (): void => {
    const p = [...points.values()];
    const v = view();
    gesture = p.length && (v.k > 1 || p.length > 1) ? { start: v, points: p } : null;
  };
  const on: Record<string, (e: Event) => void> = {
    wheel: (e) => {
      const w = e as WheelEvent;
      if (!w.ctrlKey && !w.metaKey) {
        return;
      }
      w.preventDefault();
      setSmooth(false);
      const p = pointIn(el, w);
      setView((v) => zoomAt(v, Math.exp(-w.deltaY / 300), p, sizeOf(el)));
    },
    pointerdown: (e) => {
      const p = e as PointerEvent;
      if (skip(p, el)) {
        return;
      }
      points.set(p.pointerId, pointIn(el, p));
      restart();
      if (gesture) {
        setSmooth(false);
        el.setPointerCapture(p.pointerId);
      }
    },
    pointermove: (e) => {
      const p = e as PointerEvent;
      if (!gesture || !points.has(p.pointerId)) {
        return;
      }
      if (el.querySelector(".dragging")) {
        gesture = null;
        return;
      }
      points.set(p.pointerId, pointIn(el, p));
      const g = gesture;
      setView(() => moved(g, [...points.values()], sizeOf(el)));
    },
  };
  const up = (e: Event): void => {
    if (points.delete((e as PointerEvent).pointerId)) {
      restart();
    }
  };
  on.pointerup = up;
  on.pointercancel = up;
  for (const [k, f] of Object.entries(on)) {
    el.addEventListener(k, f, { passive: false });
  }
  return () => {
    for (const [k, f] of Object.entries(on)) {
      el.removeEventListener(k, f);
    }
  };
}

/** resized is the view for a frame of another size: the same part shows, and no edge comes in. */
export function resized(v: View, [w0, h0]: [number, number], size: Size): View {
  return clampView({ k: v.k, x: (v.x * size[0]) / w0, y: (v.y * size[1]) / h0 }, ...size);
}

// onResize keeps the zoomed drawing in the frame when the window or the
// phone turns.
function onResize(el: HTMLElement, setView: SetView): (() => void) | undefined {
  if (typeof ResizeObserver !== "function") {
    return undefined;
  }
  let was: [number, number] | undefined;
  const o = new ResizeObserver(() => {
    const size = sizeOf(el);
    const from = was;
    was = [size[0], size[1]];
    if (from) {
      setView((v) => (v.k > 1 ? resized(v, from, size) : v));
    }
  });
  o.observe(el);
  return () => {
    o.disconnect();
  };
}

/**
 * useViewport keeps the view of the drawing in the frame, and handles the
 * wheel and the pointers on it. It gives the ref of the frame and the view.
 */
export function useViewport(): [(el: HTMLDivElement | null) => void, Viewport] {
  const [frame, setFrame] = useState<HTMLDivElement | null>(null);
  const [view, setView] = useState<View>(FIT);
  const [smooth, setSmooth] = useState(false);
  const viewRef = useRef(view);
  useEffect(() => {
    viewRef.current = view;
  });
  useEffect(
    () => (frame ? listen(frame, () => viewRef.current, setView, setSmooth) : undefined),
    [frame],
  );
  useEffect(() => (frame ? onResize(frame, setView) : undefined), [frame]);
  const size = (): Size => (frame ? sizeOf(frame) : [1, 1]);
  return [
    setFrame,
    {
      view,
      smooth,
      zoomBy: (f) => {
        setSmooth(true);
        const sz = size();
        setView((v) => zoomAt(v, f, [sz[0] / 2, sz[1] / 2], sz));
      },
      fit: () => {
        setSmooth(true);
        setView(FIT);
      },
    },
  ];
}

/** stageStyle is the transform of the drawing for a view. */
export function stageStyle(v: View): string {
  return `transform: translate(${String(v.x)}px, ${String(v.y)}px) scale(${String(v.k)})`;
}

/**
 * ZoomBar is the − and + buttons (with the size, when zoomed), and Fit. Fit
 * also puts the boxes that the user moved back.
 */
export function ZoomBar(props: { vp: Viewport; label: string; moves: Moves }): JSX.Element {
  const { vp } = props;
  const [offsets, setOffsets] = props.moves;
  const moved = Object.keys(offsets).length > 0;
  const { k } = vp.view;
  return (
    <div class="zoom-bar" role="group" aria-label={`Zoom of the ${props.label}`}>
      <button
        type="button"
        class="icon-btn"
        aria-label="Zoom out"
        title="Zoom out (Ctrl or ⌘ + wheel)"
        disabled={k <= 1}
        onClick={() => {
          vp.zoomBy(1 / STEP);
        }}
      >
        <span aria-hidden="true">−</span>
      </button>
      {k > 1 && (
        <span class="zoom-size" aria-live="polite">
          {`${String(Math.round(k * 100))}%`}
        </span>
      )}
      <button
        type="button"
        class="icon-btn"
        aria-label="Zoom in"
        title="Zoom in (Ctrl or ⌘ + wheel)"
        disabled={k >= ZOOM_MAX}
        onClick={() => {
          vp.zoomBy(STEP);
        }}
      >
        <span aria-hidden="true">+</span>
      </button>
      <button
        type="button"
        class="icon-btn"
        title="Show all, and put the boxes back"
        disabled={k <= 1 && !moved}
        onClick={() => {
          vp.fit();
          setOffsets(() => ({}));
        }}
      >
        Fit
      </button>
    </div>
  );
}
