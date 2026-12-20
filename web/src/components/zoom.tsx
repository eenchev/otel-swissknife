// Zoom of a wide drawing, such as the Data flow map. Fit shows all of the
// drawing at a small size (its CSS sets the size); the − and + buttons, or
// Ctrl/⌘ + wheel (or a pinch on a touchpad), make it smaller or larger. A
// large drawing scrolls sideways in its box. Zoom 1 shows one unit of the
// drawing as one pixel.
import type { JSX } from "preact";
import { useEffect } from "preact/hooks";

export const ZOOM_MIN = 0.5;
export const ZOOM_MAX = 3;
const STEP = 1.25;

/** Zoom is the zoom, or null for Fit. */
export type Zoom = number | null;
type SetZoom = (f: (z: Zoom) => Zoom) => void;
interface Box {
  current: HTMLElement | null;
}

/** clampZoom keeps a zoom between ZOOM_MIN and ZOOM_MAX, at two decimals. */
export function clampZoom(z: number): number {
  return Math.round(Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, z)) * 100) / 100;
}

/** zoomBy multiplies the zoom by f. From Fit it starts at the size that shows. */
export function zoomBy(z: Zoom, f: number, box: HTMLElement | null, width: number): number {
  const svg = box?.querySelector("svg");
  const now = z ?? (svg ? svg.getBoundingClientRect().width / width : 1);
  return clampZoom(now * f);
}

/** useWheelZoom zooms the drawing in box on Ctrl/⌘ + wheel. */
export function useWheelZoom(box: Box, setZoom: SetZoom, width: number): void {
  // The box can show after the first render (when the data comes), so the
  // listener goes on again after each render.
  useEffect(() => {
    const el = box.current;
    const onWheel = (e: WheelEvent): void => {
      if (!e.ctrlKey && !e.metaKey) {
        return;
      }
      e.preventDefault();
      setZoom((z) => zoomBy(z, Math.exp(-e.deltaY / 300), el, width));
    };
    el?.addEventListener("wheel", onWheel, { passive: false });
    return () => {
      el?.removeEventListener("wheel", onWheel);
    };
  });
}

/** ZoomBar is the − and + buttons (with the size, when zoomed), and Fit. */
export function ZoomBar(props: {
  zoom: Zoom;
  setZoom: SetZoom;
  box: Box;
  width: number;
  label: string;
}): JSX.Element {
  const { zoom: z, setZoom, box, width } = props;
  const by = (f: number): void => {
    setZoom((cur) => zoomBy(cur, f, box.current, width));
  };
  return (
    <div class="zoom-bar" role="group" aria-label={`Zoom of the ${props.label}`}>
      <button
        type="button"
        class="icon-btn"
        aria-label="Zoom out"
        title="Zoom out (Ctrl or ⌘ + wheel)"
        disabled={z !== null && z <= ZOOM_MIN}
        onClick={() => {
          by(1 / STEP);
        }}
      >
        −
      </button>
      {z !== null && (
        <span class="zoom-size" aria-live="polite">
          {`${String(Math.round(z * 100))}%`}
        </span>
      )}
      <button
        type="button"
        class="icon-btn"
        aria-label="Zoom in"
        title="Zoom in (Ctrl or ⌘ + wheel)"
        disabled={z !== null && z >= ZOOM_MAX}
        onClick={() => {
          by(STEP);
        }}
      >
        +
      </button>
      <button
        type="button"
        class="icon-btn"
        title="Show all of the map"
        disabled={z === null}
        onClick={() => {
          setZoom(() => null);
        }}
      >
        Fit
      </button>
    </div>
  );
}
