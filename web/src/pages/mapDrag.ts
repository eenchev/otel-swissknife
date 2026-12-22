// The drag of the boxes of the map (mapGraph.tsx), in SVG units.
import { useEffect, useRef, useState } from "preact/hooks";

// useDrag moves boxes of the map with the pointer. It keeps the offset of
// each moved box, in SVG units, until the page reloads. On a touch screen a
// swipe scrolls the page: a box moves only after a long press (HOLD_MS).
interface Grab {
  id: string;
  x: number;
  y: number;
  from: [number, number];
}

export const HOLD_MS = 400;

export interface Drag {
  offset: (id: string) => [number, number];
  start: (id: string, e: PointerEvent) => void;
  move: (e: PointerEvent) => void;
  end: () => void;
  /** wasMoved tells if the last press moved a box (then it is no click). */
  wasMoved: () => boolean;
  /** active is true while a box follows the finger after a long press. */
  active: boolean;
  /** blockScroll stops the page scroll while a box follows the finger. */
  blockScroll: (e: TouchEvent) => void;
}

// limit keeps a moved box inside the map: it gets the offset of a box and
// returns the nearest offset that keeps the whole box in view.
type Limit = (id: string, off: [number, number]) => [number, number];

// width is the width of the map in SVG units.
export function useDrag(width: number, limit: Limit): Drag {
  const [offsets, setOffsets] = useState<Record<string, [number, number]>>({});
  const [active, setActive] = useState(false);
  const grabRef = useRef<Grab | null>(null);
  const holdRef = useRef<{ timer: number; x: number; y: number } | null>(null);
  const movedRef = useRef(false);
  const offset = (id: string): [number, number] => offsets[id] ?? [0, 0];
  const cancelHold = (): void => {
    if (holdRef.current) {
      window.clearTimeout(holdRef.current.timer);
      holdRef.current = null;
    }
  };
  useEffect(() => cancelHold, []);
  return {
    offset,
    active,
    wasMoved: () => movedRef.current,
    start: (id, e) => {
      movedRef.current = false;
      cancelHold();
      const g = { id, x: e.clientX, y: e.clientY, from: offset(id) };
      if (e.pointerType !== "touch") {
        grabRef.current = g;
        return;
      }
      const timer = window.setTimeout(() => {
        holdRef.current = null;
        grabRef.current = g;
        setActive(true);
      }, HOLD_MS);
      holdRef.current = { timer, x: e.clientX, y: e.clientY };
    },
    move: (e) => {
      // A finger that moves before the long press scrolls the page.
      const h = holdRef.current;
      if (h && Math.hypot(e.clientX - h.x, e.clientY - h.y) > 8) {
        cancelHold();
      }
      const g = grabRef.current;
      if (!g || !(e.currentTarget instanceof Element)) {
        return;
      }
      // Screen pixels to SVG units.
      const k = width / Math.max(1, e.currentTarget.getBoundingClientRect().width);
      const dx = (e.clientX - g.x) * k;
      const dy = (e.clientY - g.y) * k;
      if (!movedRef.current && Math.hypot(dx, dy) < 4) {
        return;
      }
      movedRef.current = true;
      setOffsets((o) => ({ ...o, [g.id]: limit(g.id, [g.from[0] + dx, g.from[1] + dy]) }));
    },
    end: () => {
      cancelHold();
      grabRef.current = null;
      setActive(false);
    },
    blockScroll: (e) => {
      if (grabRef.current) {
        e.preventDefault();
      }
    },
  };
}

// useBlockScroll adds a touchmove listener that is not passive, so it can
// stop the scroll of the page while a box follows the finger.
export function useBlockScroll(block: (e: TouchEvent) => void): { current: SVGSVGElement | null } {
  const svgRef = useRef<SVGSVGElement>(null);
  const blockRef = useRef(block);
  useEffect(() => {
    blockRef.current = block;
  });
  useEffect(() => {
    const el = svgRef.current;
    const h = (e: TouchEvent): void => {
      blockRef.current(e);
    };
    el?.addEventListener("touchmove", h, { passive: false });
    return () => {
      el?.removeEventListener("touchmove", h);
    };
  }, []);
  return svgRef;
}

/**
 * keepIn limits the offset of a box at home (its place without an offset)
 * so that the whole box stays in the map (width × height).
 */
export function keepIn(
  home: [number, number] | undefined,
  off: [number, number],
  [width, height]: [number, number],
  box: [number, number],
): [number, number] {
  if (!home) {
    return off;
  }
  const clamp = (v: number, lo: number, hi: number): number => Math.min(hi, Math.max(lo, v));
  // + 0 turns -0 into 0.
  return [
    clamp(off[0], -home[0], width - box[0] - home[0]) + 0,
    clamp(off[1], -home[1], height - box[1] - home[1]) + 0,
  ];
}
