// A handle between the item list and the detail pane: drag it to change
// the width of the pane. The width stays in localStorage.
import type { JSX } from "preact";
import { useState } from "preact/hooks";

const KEY = "osk-detail-width";
const MIN = 320;
const MAX_RATIO = 0.7;

function saved(): number {
  const n = Number(localStorage.getItem(KEY));
  return Number.isFinite(n) && n >= MIN ? n : 0;
}

/** clampWidth keeps the pane between MIN and 70% of the row. */
export function clampWidth(w: number, row: number): number {
  return Math.round(Math.max(MIN, Math.min(w, row * MAX_RATIO)));
}

/** useDetailWidth gives the style of the row and its handle. 0 is the default width. */
export function useDetailWidth(): [Record<string, string>, JSX.Element] {
  const [width, setWidth] = useState(saved);
  const style: Record<string, string> = width ? { "--detail-w": String(width) + "px" } : {};
  const handle = (
    <div
      class="resizer"
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize the detail pane"
      aria-valuemin={0}
      aria-valuenow={width}
      aria-valuetext={width ? String(width) + " pixels" : "default width"}
      tabIndex={0}
      title="Drag to resize. Double-click for the default width."
      onDblClick={() => {
        setWidth(0);
        localStorage.removeItem(KEY);
      }}
      onKeyDown={(e) => {
        const row = e.currentTarget.parentElement?.getBoundingClientRect().width ?? 1000;
        const step = e.key === "ArrowLeft" ? 32 : e.key === "ArrowRight" ? -32 : 0;
        if (step) {
          const cur = e.currentTarget.nextElementSibling?.getBoundingClientRect().width ?? MIN;
          const w = clampWidth(cur + step, row);
          setWidth(w);
          localStorage.setItem(KEY, String(w));
        }
      }}
      onPointerDown={(e) => {
        const el = e.currentTarget;
        const row = el.parentElement?.getBoundingClientRect();
        if (!row) {
          return;
        }
        el.setPointerCapture(e.pointerId);
        const move = (m: PointerEvent): void => {
          setWidth(clampWidth(row.right - m.clientX, row.width));
        };
        const up = (u: PointerEvent): void => {
          el.removeEventListener("pointermove", move);
          el.removeEventListener("pointerup", up);
          const w = clampWidth(row.right - u.clientX, row.width);
          localStorage.setItem(KEY, String(w));
        };
        el.addEventListener("pointermove", move);
        el.addEventListener("pointerup", up);
      }}
    />
  );
  return [style, handle];
}
