// A flame graph: one row per stack depth, the root on top, and the width of
// a frame is its part of the total. Click a frame to zoom on it, click an
// ancestor to zoom out. Frames that match the search or the chosen
// function stay bright; the others fade.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { type Bar, type FlameNode, SEP, colorOf, layout } from "../lib/flame";

const ROW = 20;

export interface Highlight {
  search: string;
  fn: string;
}

// matches is true when the frame matches the search or the function. With
// neither, all frames match.
export function matches(name: string, h: Highlight): boolean {
  if (h.fn !== "") {
    return name === h.fn;
  }
  return h.search === "" || name.toLowerCase().includes(h.search.toLowerCase());
}

// inFocus is true for the zoomed frame and the frames below it.
function inFocus(key: string, focus: string): boolean {
  return focus !== "" && (key === focus || key.startsWith(focus + SEP));
}

function pct(v: number, sum: number): string {
  return sum > 0 ? `${((100 * v) / sum).toFixed(1)}%` : "–";
}

// describe is the text of a frame: its name, total and self.
export function describe(n: FlameNode, sum: number, fmt: (v: number) => string): string {
  return `${n.name} · total ${fmt(n.total)} (${pct(n.total, sum)}) · self ${fmt(n.self)} (${pct(n.self, sum)})`;
}

// hint is the text below the graph: the frame under the pointer, else the
// zoomed frame and how to zoom out, else how to zoom.
function hint(
  hover: Bar | null,
  zoomed: Bar | undefined,
  sum: number,
  fmt: (v: number) => string,
): string {
  if (hover) {
    return describe(hover.node, sum, fmt);
  }
  if (zoomed) {
    return `Zoomed on ${zoomed.node.name}. Click it again or Reset zoom to zoom out.`;
  }
  return "Click a frame to zoom on it.";
}

function FrameBar(props: {
  b: Bar;
  top: number;
  bright: boolean;
  label: string;
  onClick: () => void;
  onHover: (b: Bar | null) => void;
}): JSX.Element {
  const { b, top, bright, label } = props;
  return (
    <button
      class={"flame-bar" + (b.depth === 0 ? " root" : "") + (bright ? "" : " dim")}
      style={{
        left: `${String(b.x * 100)}%`,
        width: `${String(b.w * 100)}%`,
        top: `${String(top)}px`,
        background: b.depth === 0 ? undefined : colorOf(b.node.name),
      }}
      title={label}
      aria-label={label}
      onClick={props.onClick}
      onMouseEnter={() => {
        props.onHover(b);
      }}
      onMouseLeave={() => {
        props.onHover(null);
      }}
      onFocus={() => {
        props.onHover(b);
      }}
      onBlur={() => {
        props.onHover(null);
      }}
    >
      {b.node.name}
    </button>
  );
}

export function FlameGraph(props: {
  root: FlameNode;
  fmt: (v: number) => string;
  highlight: Highlight;
  // invert draws the root at the bottom (the callers of a sandwich).
  invert?: boolean;
  onPick?: (name: string) => void;
}): JSX.Element {
  const { root, fmt, highlight, invert } = props;
  const [focus, setFocus] = useState("");
  const [hover, setHover] = useState<Bar | null>(null);
  // A new tree (another function or sample type) starts unzoomed.
  useEffect(() => {
    setFocus("");
  }, [root.name]);
  const bars = layout(root, focus);
  const depth = bars.reduce((m, b) => Math.max(m, b.depth), 0) + 1;
  const topOf = (d: number): number => (invert ? depth - 1 - d : d) * ROW;
  const zoomed = bars.find((b) => b.key === focus);
  return (
    <div class="stack">
      <div class="flame" style={{ height: `${String(depth * ROW)}px` }}>
        {bars.map((b) => (
          <FrameBar
            key={b.key}
            b={b}
            top={topOf(b.depth)}
            bright={b.depth === 0 || inFocus(b.key, focus) || matches(b.node.name, highlight)}
            label={describe(b.node, root.total, fmt)}
            onClick={() => {
              setFocus(b.key === focus ? "" : b.key);
              // The bar under the pointer can go away with the zoom.
              setHover(null);
              props.onPick?.(b.node.name);
            }}
            onHover={setHover}
          />
        ))}
      </div>
      <div class="spread hint">
        <span class="trunc mono">{hint(hover, zoomed, root.total, fmt)}</span>
        {focus !== "" && (
          <button
            class="ghost"
            onClick={() => {
              setFocus("");
            }}
          >
            Reset zoom
          </button>
        )}
      </div>
    </div>
  );
}
