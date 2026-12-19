// TimeRange is the time picker of the item lists: one button that shows the
// range ("Last 15 minutes", "10:00:00 → now") and opens a panel with quick
// ranges and a calendar. On a wide screen the panel opens under the button;
// on a phone it is a sheet at the bottom of the screen.
import type { JSX } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";

import { trapTab } from "../lib/focus";
import { summary, type Range } from "../lib/timeRange";
import { TimePanel } from "./timePanel";
import { ActIcon } from "./ui";

export { fromTime, toTime, type Range } from "../lib/timeRange";

const NARROW = "(max-width: 600px)";
const PANEL_W = 560;
const PANEL_H = 440;

const narrow = (): boolean => "matchMedia" in globalThis && matchMedia(NARROW).matches;

// below places the panel under the button with fixed coordinates (a card
// that clips its content does not cut it), inside the window. With no room
// below, it opens above the button.
function below(btn: Element): Record<string, string> {
  const r = btn.getBoundingClientRect();
  const left = `${String(Math.max(4, Math.min(r.left, innerWidth - PANEL_W - 4)))}px`;
  const room = innerHeight - r.bottom;
  if (room < PANEL_H && r.top > room) {
    return { top: "auto", bottom: `${String(innerHeight - r.top + 4)}px`, left };
  }
  return { top: `${String(r.bottom + 4)}px`, left };
}

// useClose closes the open panel on Escape and on a press outside root. On
// a wide screen a page scroll closes it too, because it does not move with
// the page. A phone sheet stays: the keyboard of a phone scrolls the page.
function useClose(
  open: boolean,
  root: { current: HTMLElement | null },
  close: (focus?: boolean) => void,
): void {
  useEffect(() => {
    if (!open) {
      return;
    }
    const inside = (t: EventTarget | null): boolean =>
      t instanceof Node && !!root.current?.contains(t);
    const onKey = (e: KeyboardEvent): void => {
      if (e.key === "Escape") {
        close();
      }
    };
    const onDown = (e: Event): void => {
      if (!inside(e.target)) {
        close(false);
      }
    };
    const onScroll = (e: Event): void => {
      if (!narrow() && !inside(e.target)) {
        close(false);
      }
    };
    addEventListener("keydown", onKey);
    addEventListener("pointerdown", onDown);
    addEventListener("scroll", onScroll, true);
    return () => {
      removeEventListener("keydown", onKey);
      removeEventListener("pointerdown", onDown);
      removeEventListener("scroll", onScroll, true);
    };
  }, [open, root, close]);
}

// Sheet is the open panel and, on a phone, the backdrop behind it. The panel
// takes the focus, and Tab stays in it.
function Sheet(props: {
  value: Range;
  suffix: string;
  pos: Record<string, string>;
  close: (focus?: boolean) => void;
  onApply: (r: Range) => void;
}): JSX.Element {
  const panel = useRef<HTMLDivElement>(null);
  // A panel that does not fit under (or over) the button moves up into the
  // window: a page scroll to reach it would close it.
  const [fit, setFit] = useState<Record<string, string>>({});
  useLayoutEffect(() => {
    const r = panel.current?.getBoundingClientRect();
    if (r && !narrow() && (r.bottom > innerHeight - 4 || r.top < 4)) {
      setFit({ top: `${String(Math.max(4, innerHeight - r.height - 4))}px`, bottom: "auto" });
    }
  }, []);
  useEffect(() => {
    // The focus goes to the chosen quick range, or to the first one.
    const p = panel.current;
    const first =
      p?.querySelector<HTMLElement>('.time-quick [aria-pressed="true"]') ??
      p?.querySelector<HTMLElement>("button");
    first?.focus({ preventScroll: true });
  }, []);
  return (
    <>
      <div
        class="time-backdrop"
        aria-hidden="true"
        onClick={() => {
          props.close(false);
        }}
      />
      <div
        ref={panel}
        class="popover time-panel"
        role="dialog"
        aria-label={`Time range${props.suffix}`}
        style={{ ...props.pos, ...fit }}
        onKeyDown={(e) => {
          if (panel.current) {
            trapTab(e, panel.current);
          }
        }}
      >
        <TimePanel
          value={props.value}
          suffix={props.suffix}
          onCancel={() => {
            props.close();
          }}
          onApply={props.onApply}
        />
      </div>
    </>
  );
}

/** TimeRange is the picker button, its panel and a clear button. label names it ("Time range A"). */
export function TimeRange(props: {
  value: Range;
  onChange: (r: Range) => void;
  label?: string;
}): JSX.Element {
  const { value, onChange } = props;
  const suffix = props.label ? ` ${props.label}` : "";
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<Record<string, string>>({});
  const root = useRef<HTMLDivElement>(null);
  const btn = useRef<HTMLButtonElement>(null);
  // close puts the focus back on the button, but not after a press
  // somewhere else: there the press decides the focus.
  const close = useRef((focus = true) => {
    setOpen(false);
    if (focus) {
      btn.current?.focus({ preventScroll: true });
    }
  }).current;
  useClose(open, root, close);
  const text = summary(value);
  return (
    <div class="time-range" ref={root}>
      <button
        ref={btn}
        type="button"
        class="select time-btn"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={`Time range${suffix}: ${text}`}
        onClick={(e) => {
          setPos(narrow() ? {} : below(e.currentTarget));
          setOpen(!open);
        }}
      >
        <ActIcon name="clock" size={14} />
        <span class={value.from || value.to ? "" : "muted"}>{text}</span>
      </button>
      {/* Always there, hidden when empty, so the layout does not move. */}
      <button
        type="button"
        class="head-act icon"
        aria-label={`Clear time range${suffix}`}
        title="Clear time range"
        hidden={!value.from && !value.to}
        onClick={() => {
          onChange({ from: "", to: "" });
        }}
      >
        <ActIcon name="close" size={14} />
      </button>
      {open && (
        <Sheet
          value={value}
          suffix={suffix}
          pos={pos}
          close={close}
          onApply={(r) => {
            onChange(r);
            close();
          }}
        />
      )}
    </div>
  );
}
