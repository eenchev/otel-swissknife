// The drag of the boxes of a diagram (mapGraph.tsx, clusterDiagram.tsx), in
// SVG units. With the mouse a box moves at once. On a touch screen a swipe
// scrolls the page, and a box moves only after a long press (HOLD_MS).
import type { RefObject } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";

import type { Rect } from "../lib/clusterLayout";

export const HOLD_MS = 400;

type Point = [number, number];

/** Offsets is how far the user moved each box from its place in the layout. */
export type Offsets = Record<string, Point>;

/** Moves are the offsets and their setter. The owner of the zoom keeps them, so Fit can put the boxes back. */
export type Moves = [Offsets, (f: (o: Offsets) => Offsets) => void];

export function useMoves(): Moves {
  return useState<Offsets>({});
}

/** Plan is the size of the drawing and the place of each box in the layout. */
export interface Plan {
  width: number;
  height: number;
  home: Map<string, Rect>;
}

const clamp = (v: number, lo: number, hi: number): number => Math.min(hi, Math.max(lo, v));

/**
 * keepIn limits the offset of a box at home (its place without an offset)
 * so that the whole box stays in the map (width × height).
 */
export function keepIn(
  home: Point | undefined,
  off: Point,
  [width, height]: Point,
  box: Point,
): Point {
  if (!home) {
    return off;
  }
  // + 0 turns -0 into 0.
  return [
    clamp(off[0], -home[0], width - box[0] - home[0]) + 0,
    clamp(off[1], -home[1], height - box[1] - home[1]) + 0,
  ];
}

// toUnits is a point of the screen in SVG units.
function toUnits(svg: SVGSVGElement, width: number, x: number, y: number): Point {
  const r = svg.getBoundingClientRect();
  const k = width / Math.max(1, r.width);
  return [(x - r.left) * k, (y - r.top) * k];
}

/**
 * keepSeen moves a wanted place of a box into the part of the drawing that
 * shows: in the zoomed frame and in the window. A box that was partly out
 * of it at the start (from) does not jump: it can only come in.
 */
export function keepSeen(want: Point, from: Point, box: Point, [lo, hi]: [Point, Point]): Point {
  const axis = (i: 0 | 1): number =>
    clamp(want[i], Math.min(lo[i], from[i]), Math.max(hi[i] - box[i], from[i]));
  return [axis(0), axis(1)];
}

// seen is the part of the drawing that shows, in SVG units.
function seen(svg: SVGSVGElement, plan: Plan): [Point, Point] {
  const all: [Point, Point] = [
    [0, 0],
    [plan.width, plan.height],
  ];
  const f = (svg.closest(".map-frame") ?? svg).getBoundingClientRect();
  if (f.width === 0) {
    return all; // not laid out
  }
  const [x1, y1] = toUnits(svg, plan.width, Math.max(0, f.left), Math.max(0, f.top));
  const right = Math.min(window.innerWidth, f.right);
  const [x2, y2] = toUnits(svg, plan.width, right, Math.min(window.innerHeight, f.bottom));
  return [
    [Math.max(0, x1), Math.max(0, y1)],
    [Math.min(plan.width, x2), Math.min(plan.height, y2)],
  ];
}

// Held is the box that follows the pointer: its place, not its offset, so a
// new layout in the middle of a drag does not move it.
interface Held {
  id: string;
  at: Point;
}

interface Grab {
  id: string;
  pointer: number;
  /** by is where the pointer holds the box, from its corner. */
  by: Point;
  from: Point;
}

interface Press {
  pointer: number;
  timer: number;
  x: number;
  y: number;
  /** last is where the finger is when the box starts to follow it. */
  last: Point;
}

interface Hold {
  begin: (id: string, e: PointerEvent) => void;
  move: (e: PointerEvent) => void;
  end: (e: PointerEvent) => void;
  waits: () => boolean;
}

// useHold calls held after a long press of a finger that stays in its
// place. A finger that moves before that scrolls the page.
function useHold(held: (id: string, pointer: number, at: Point) => void): Hold {
  const pressRef = useRef<Press | null>(null);
  // The timer outlives the render that started it.
  const heldRef = useRef(held);
  useEffect(() => {
    heldRef.current = held;
  });
  const cancel = (): void => {
    clearTimeout(pressRef.current?.timer);
    pressRef.current = null;
  };
  useEffect(() => cancel, []);
  return {
    begin: (id, e) => {
      cancel();
      const { pointerId: pointer, clientX: x, clientY: y } = e;
      const timer = window.setTimeout(() => {
        const last = pressRef.current?.last ?? [x, y];
        pressRef.current = null;
        heldRef.current(id, pointer, last);
        // A short buzz tells that the box is loose. Safari has none.
        (navigator as Partial<Navigator>).vibrate?.(10);
      }, HOLD_MS);
      pressRef.current = { pointer, timer, x, y, last: [x, y] };
    },
    move: (e) => {
      const p = pressRef.current;
      if (p?.pointer !== e.pointerId) {
        return;
      }
      p.last = [e.clientX, e.clientY];
      if (Math.hypot(e.clientX - p.x, e.clientY - p.y) > 8) {
        cancel();
      }
    },
    end: (e) => {
      if (pressRef.current?.pointer === e.pointerId) {
        cancel();
      }
    },
    waits: () => pressRef.current !== null,
  };
}

export interface Drag {
  /** offset is how far a box is from its place in the layout. It always stays in the drawing. */
  offset: (id: string) => Point;
  start: (id: string, e: PointerEvent) => void;
  /** held is the box that follows the pointer now. */
  held: string | undefined;
  /** handlers go on the svg. A drag is no click, and a long press opens no menu. */
  handlers: {
    onPointerDownCapture: () => void;
    onClickCapture: (e: Event) => void;
    onContextMenu: (e: Event) => void;
  };
}

// offsetIn is the offset of a box: from its place when it is held, or else
// the one that the user gave it.
function offsetIn(plan: Plan, id: string, held: Held | null, offsets: Offsets): Point {
  const b = plan.home.get(id);
  if (!b) {
    return [0, 0];
  }
  const off: Point =
    held?.id === id ? [held.at[0] - b.x, held.at[1] - b.y] : (offsets[id] ?? [0, 0]);
  return keepIn([b.x, b.y], off, [plan.width, plan.height], [b.w, b.h]);
}

/** useDrag moves boxes of the svg with the pointer. plan is the layout now. */
export function useDrag(svgRef: RefObject<SVGSVGElement | null>, plan: Plan, moves: Moves): Drag {
  const [offsets, setOffsets] = moves;
  const [held, setHeld] = useState<Held | null>(null);
  const grabRef = useRef<Grab | null>(null);
  const movedRef = useRef(false);
  const offset = (id: string): Point => offsetIn(plan, id, held, offsets);

  const grab = (id: string, pointer: number, at: Point): void => {
    const b = plan.home.get(id);
    if (!b || !svgRef.current) {
      return;
    }
    const off = offset(id);
    const from: Point = [b.x + off[0], b.y + off[1]];
    const p = toUnits(svgRef.current, plan.width, ...at);
    grabRef.current = { id, pointer, by: [p[0] - from[0], p[1] - from[1]], from };
    setHeld({ id, at: from });
  };
  const hold = useHold((id, pointer, at) => {
    movedRef.current = true; // a long press is no click
    grab(id, pointer, at);
  });
  const move = (e: PointerEvent): void => {
    hold.move(e);
    const g = grabRef.current;
    const b = g && plan.home.get(g.id);
    if (!b || !svgRef.current || g.pointer !== e.pointerId) {
      return;
    }
    const p = toUnits(svgRef.current, plan.width, e.clientX, e.clientY);
    const want: Point = [p[0] - g.by[0], p[1] - g.by[1]];
    if (!movedRef.current && Math.hypot(want[0] - g.from[0], want[1] - g.from[1]) < 4) {
      return;
    }
    movedRef.current = true;
    setHeld({ id: g.id, at: keepSeen(want, g.from, [b.w, b.h], seen(svgRef.current, plan)) });
  };
  const end = (e: PointerEvent): void => {
    hold.end(e);
    const g = grabRef.current;
    if (g?.pointer !== e.pointerId) {
      return;
    }
    grabRef.current = null;
    if (movedRef.current) {
      const off = offset(g.id);
      setOffsets((o) => ({ ...o, [g.id]: off }));
    }
    setHeld(null);
  };
  useWindowPointer(move, end);
  useBlockScroll(svgRef, grabRef);
  return {
    offset,
    held: held?.id,
    start: (id, e) => {
      if (e.button > 0 || grabRef.current) {
        return;
      }
      if (e.pointerType === "touch") {
        hold.begin(id, e);
      } else {
        grab(id, e.pointerId, [e.clientX, e.clientY]);
      }
    },
    handlers: useGuards(grabRef, movedRef, hold),
  };
}

// useGuards keeps a drag from being a click, and a long press from opening the
// menu of the browser.
function useGuards(
  grabRef: { current: Grab | null },
  movedRef: { current: boolean },
  hold: Hold,
): Drag["handlers"] {
  return {
    onPointerDownCapture: () => {
      if (!grabRef.current) {
        movedRef.current = false;
      }
    },
    onClickCapture: (e) => {
      if (movedRef.current) {
        movedRef.current = false;
        e.preventDefault();
        e.stopPropagation();
      }
    },
    onContextMenu: (e) => {
      if (grabRef.current || hold.waits()) {
        e.preventDefault();
      }
    },
  };
}

type OnPointer = (e: PointerEvent) => void;

// useWindowPointer listens on the window, so a drag goes on when the pointer
// leaves the drawing and always ends when it goes up.
function useWindowPointer(move: OnPointer, end: OnPointer): void {
  const onRef = useRef({ move, end });
  // A layout effect: two events can come before the next paint.
  useLayoutEffect(() => {
    onRef.current = { move, end };
  });
  useEffect(() => {
    const onMove: OnPointer = (e) => {
      onRef.current.move(e);
    };
    const onEnd: OnPointer = (e) => {
      onRef.current.end(e);
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onEnd);
    window.addEventListener("pointercancel", onEnd);
    return () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onEnd);
      window.removeEventListener("pointercancel", onEnd);
    };
  }, []);
}

// useBlockScroll stops the scroll of the page while a box follows the
// finger. The listener must not be passive.
function useBlockScroll(
  svgRef: RefObject<SVGSVGElement | null>,
  grabRef: { current: Grab | null },
): void {
  useEffect(() => {
    const el = svgRef.current;
    const block = (e: TouchEvent): void => {
      if (grabRef.current) {
        e.preventDefault();
      }
    };
    el?.addEventListener("touchmove", block, { passive: false });
    return () => {
      el?.removeEventListener("touchmove", block);
    };
  }, [svgRef, grabRef]);
}
