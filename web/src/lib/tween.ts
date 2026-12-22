// useTween moves a number between 0 and 1 over time. A drawing that is
// computed from the number at each frame has no jumps: new data only
// changes the drawing, never the clock.
import { useLayoutEffect, useRef, useState } from "preact/hooks";

import { reducedMotion } from "./morph";

/** TWEEN_MS is the time of a full move. */
export const TWEEN_MS = 480;

/** ease starts and stops slowly (cubic, in and out). */
export function ease(p: number): number {
  return p < 0.5 ? 4 * p ** 3 : 1 - (2 - 2 * p) ** 3 / 2;
}

/** part is how far p is between a and b, from 0 to 1. */
export function part(p: number, a: number, b: number): number {
  return Math.min(1, Math.max(0, (p - a) / (b - a)));
}

// animate calls set at each frame with a number that goes from p to end, and
// gives the function that stops it. Without motion it goes there at once.
function animate(p: number, end: number, ms: number, set: (v: number) => void): () => void {
  if (reducedMotion()) {
    set(end);
    return () => undefined;
  }
  let last: number | undefined;
  let frame = requestAnimationFrame(function step(at) {
    // A slow frame moves at most 50 ms, so the start is never skipped.
    const d = Math.min(50, at - (last ?? at)) / ms;
    last = at;
    p = end > p ? Math.min(end, p + d) : Math.max(end, p - d);
    set(p);
    if (p !== end) {
      frame = requestAnimationFrame(step);
    }
  });
  return () => {
    cancelAnimationFrame(frame);
  };
}

/**
 * useTween is 1 while on and 0 while off, and it moves between them when on
 * changes. A change during a move turns it around from where it is. It
 * starts without a move, and with prefers-reduced-motion it never moves.
 */
export function useTween(on: boolean): number {
  const end = on ? 1 : 0;
  const [p, setP] = useState(end);
  const nowRef = useRef(p);
  useLayoutEffect(() => {
    if (nowRef.current === end) {
      return;
    }
    return animate(nowRef.current, end, TWEEN_MS, (v) => {
      nowRef.current = v;
      setP(v);
    });
  }, [end]);
  return p;
}

/** SETTLE_MS is the time in which the boxes go to their new places. */
export const SETTLE_MS = 450;

/**
 * useSettle is 1, and starts again at 0 each time the key changes. was is
 * where the move of the last key is, for the render that changes the key.
 */
export function useSettle(key: string): [p: number, was: number] {
  const [s, set] = useState({ key, p: 1 });
  const firstRef = useRef(key);
  useLayoutEffect(() => {
    if (firstRef.current === key) {
      return;
    }
    firstRef.current = key;
    return animate(0, 1, SETTLE_MS, (p) => {
      set({ key, p });
    });
  }, [key]);
  return [s.key === key ? s.p : 0, s.p];
}
