// Windowed rendering: a long list renders only the rows near the view.
import type { RefObject } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";

/** VIRTUAL_MIN is the row count from which a list renders a window only. */
export const VIRTUAL_MIN = 100;

/** OVERSCAN is the count of rows rendered above and below the view. */
const OVERSCAN = 15;

export interface Window {
  start: number;
  end: number;
  padTop: number;
  padBottom: number;
}

/** View is the scroll position, the height and the row height, in px. */
export interface View {
  top: number;
  height: number;
  rowH: number;
}

/** windowOf is the rows [start, end) to render for a view, and the space of the others. */
export function windowOf(count: number, v: View): Window {
  if (count < VIRTUAL_MIN) {
    return { start: 0, end: count, padTop: 0, padBottom: 0 };
  }
  // A row not laid out yet (height 0) counts as 30 px.
  const rowH = v.rowH > 0 ? v.rowH : 30;
  const first = Math.floor(v.top / rowH);
  const start = Math.max(0, first - OVERSCAN);
  const end = Math.min(count, first + Math.ceil(v.height / rowH) + OVERSCAN);
  return { start, end, padTop: start * rowH, padBottom: (count - end) * rowH };
}

/**
 * useVirtual follows the scroll of the element of ref and returns the
 * window of rows to render. The row height is measured from a rendered row.
 */
export function useVirtual(count: number, ref: RefObject<HTMLElement | null>): Window {
  const [view, setView] = useState<View>({ top: 0, height: 800, rowH: 30 });
  const frame = useRef(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) {
      return;
    }
    const measure = (): void => {
      const row = el.querySelector<HTMLElement>("tbody tr:not(.spacer)");
      setView({ top: el.scrollTop, height: el.clientHeight || 800, rowH: row?.offsetHeight ?? 30 });
    };
    const onScroll = (): void => {
      cancelAnimationFrame(frame.current);
      frame.current = requestAnimationFrame(measure);
    };
    measure();
    el.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      el.removeEventListener("scroll", onScroll);
      cancelAnimationFrame(frame.current);
    };
  }, [ref]);
  return windowOf(count, view);
}
