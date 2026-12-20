// Select is a dropdown in the app's own style, in place of the browser's
// native <select> menu. It follows the WAI-ARIA "select-only combobox"
// pattern: the button keeps the focus, and aria-activedescendant points to
// the active option of the listbox.
//
// Keys on the button: ↓ ↑ Home End Enter and Space open the list. In the open
// list: ↓ ↑ Home End move, Enter Space and Tab choose, Esc closes. A typed
// letter goes to the next option that starts with it, open or closed.
//
// The button is a real <button>, so a <label> around it names it, and
// disabled works as usual.

import type { JSX } from "preact";
import { useEffect, useId, useRef, useState } from "preact/hooks";

import { usePopover } from "./popover";

export interface SelectOption {
  value: string;
  label: string;
  disabled?: boolean;
}

export interface SelectProps {
  value: string;
  options: SelectOption[];
  onChange: (value: string) => void;
  "aria-label"?: string;
  title?: string;
  disabled?: boolean;
  class?: string;
}

const LIST_MAX = 280;

// place puts the list under the button with fixed coordinates (a card that
// clips its content does not cut it), or above it when there is no room below.
export function place(btn: Element): Record<string, string> {
  const r = btn.getBoundingClientRect();
  const below = innerHeight - r.bottom;
  const pos: Record<string, string> = {
    position: "fixed",
    left: String(Math.max(4, Math.min(r.left, innerWidth - r.width - 4))) + "px",
    minWidth: String(r.width) + "px",
  };
  if (below < LIST_MAX && r.top > below) {
    // top: auto clears the top of .popover, which would squash the list.
    pos.top = "auto";
    pos.bottom = String(innerHeight - r.top + 4) + "px";
    pos.maxHeight = String(Math.min(LIST_MAX, r.top - 8)) + "px";
  } else {
    pos.top = String(r.bottom + 4) + "px";
    pos.maxHeight = String(Math.min(LIST_MAX, below - 8)) + "px";
  }
  return pos;
}

/** step gives the next enabled option from i in direction dir, or i when there is none. */
export function step(opts: SelectOption[], i: number, dir: 1 | -1): number {
  for (let j = i + dir; j >= 0 && j < opts.length; j += dir) {
    if (!opts[j]?.disabled) {
      return j;
    }
  }
  return i;
}

/** match gives the next enabled option after from whose label starts with text, or -1. */
export function match(opts: SelectOption[], from: number, text: string): number {
  const t = text.toLowerCase();
  for (let k = 1; k <= opts.length; k++) {
    const j = (from + k) % opts.length;
    const o = opts[j];
    if (o && !o.disabled && o.label.toLowerCase().startsWith(t)) {
      return j;
    }
  }
  return -1;
}

// useTypeahead collects the letters typed within half a second.
function useTypeahead(): (key: string) => string {
  const bufRef = useRef({ text: "", at: 0 });
  return (key) => {
    const now = Date.now();
    const b = bufRef.current;
    b.text = now - b.at > 500 || b.text === key ? key : b.text + key;
    b.at = now;
    return b.text;
  };
}

interface ListProps {
  id: string;
  label?: string;
  opts: SelectOption[];
  cur: number;
  active: number;
  pos: Record<string, string>;
  setActive: (i: number) => void;
  choose: (i: number) => void;
}

// Listbox is the open list. A click in a <label> also clicks the button in
// it, so the list stops the click from going on.
function Listbox(p: ListProps): JSX.Element {
  const listRef = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    listRef.current
      ?.querySelector(`[data-i="${String(p.active)}"]`)
      ?.scrollIntoView({ block: "nearest" });
  }, [p.active]);
  return (
    <span
      class="popover listbox"
      role="listbox"
      id={p.id}
      ref={listRef}
      style={p.pos}
      aria-label={p.label}
      onClick={(e) => {
        e.preventDefault();
      }}
      onMouseDown={(e) => {
        e.preventDefault();
      }}
    >
      {p.opts.map((o, i) => (
        <span
          key={o.value}
          id={`${p.id}-${String(i)}`}
          data-i={i}
          data-value={o.value}
          role="option"
          aria-selected={i === p.cur}
          aria-disabled={o.disabled ? true : undefined}
          class={i === p.active ? "active" : ""}
          onMouseMove={() => {
            if (!o.disabled && i !== p.active) {
              p.setActive(i);
            }
          }}
          onClick={() => {
            if (!o.disabled) {
              p.choose(i);
            }
          }}
        >
          <span class="check" aria-hidden="true">
            {i === p.cur && "✓"}
          </span>
          {o.label}
        </span>
      ))}
    </span>
  );
}

// Sizer puts all labels in one grid cell, so the button is as wide as the widest.
function Sizer(p: { opts: SelectOption[]; cur: number }): JSX.Element {
  return (
    <>
      <span class="select-sizer" aria-hidden="true">
        {p.opts.map((o, i) => (
          <span key={o.value} class={i === p.cur ? "" : "hide"}>
            {o.label}
          </span>
        ))}
      </span>
      <span class="sr-only">{p.opts[p.cur]?.label ?? ""}</span>
    </>
  );
}

// useSelect holds the state of a Select and what its keys and clicks do.
function useSelect(props: SelectProps) {
  const { value } = props;
  const [open, setOpen, root] = usePopover<HTMLSpanElement>();
  // An open list keeps the options it opened with, so a poll that changes
  // them (a count in a label, a new capture) does not redraw it under the
  // pointer. The next open shows the new options.
  const [snap, setSnap] = useState<SelectOption[] | null>(null);
  const opts = open && snap ? snap : props.options;
  const [active, setActive] = useState(0);
  const [pos, setPos] = useState<Record<string, string>>({});
  const keyedRef = useRef(false);
  const typed = useTypeahead();
  const id = useId();
  const cur = Math.max(
    0,
    opts.findIndex((o) => o.value === value),
  );
  const btn = (): HTMLButtonElement | null => root.current?.querySelector("button") ?? null;

  const show = (): void => {
    const b = btn();
    if (b) {
      setPos(place(b));
    }
    setActive(cur);
    setSnap(props.options);
    setOpen(true);
  };
  const choose = (i: number): void => {
    setOpen(false);
    btn()?.focus();
    const o = opts[i];
    if (o && !o.disabled && o.value !== value) {
      props.onChange(o.value);
    }
  };
  const onKey = (e: KeyboardEvent): void => {
    if (e.key === "Enter" || e.key === " ") {
      keyedRef.current = true;
    }
    const at = open ? active : cur;
    const act = keyIndex(e, opts, at, open);
    if (act === "tab") {
      choose(active);
      return;
    }
    const ahead = act === null && e.key.length === 1 && !e.ctrlKey && !e.metaKey;
    const i = ahead ? match(opts, at, typed(e.key)) : -1;
    if (act === null && i < 0) {
      return;
    }
    e.preventDefault();
    if (act === "open") {
      show();
    } else if (act === "choose") {
      choose(active);
    } else if (typeof act === "number") {
      setActive(act);
    } else if (open) {
      setActive(i);
    } else {
      choose(i);
    }
  };

  return {
    opts,
    open,
    setOpen,
    root,
    active,
    setActive,
    pos,
    keyedRef,
    id,
    cur,
    show,
    choose,
    onKey,
  };
}

export function Select(props: SelectProps): JSX.Element {
  const {
    opts,
    open,
    setOpen,
    root,
    active,
    setActive,
    pos,
    keyedRef,
    id,
    cur,
    show,
    choose,
    onKey,
  } = useSelect(props);
  return (
    <span class={"select-wrap " + (props.class ?? "")} ref={root}>
      <button
        type="button"
        class="select"
        role="combobox"
        aria-label={props["aria-label"]}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        aria-activedescendant={open ? `${id}-${String(active)}` : undefined}
        title={props.title}
        disabled={props.disabled}
        onKeyDown={onKey}
        onKeyUp={() => {
          // The click that a key makes comes right after keyup: skip it.
          setTimeout(() => {
            keyedRef.current = false;
          });
        }}
        onClick={() => {
          if (keyedRef.current) {
            return;
          }
          if (open) {
            setOpen(false);
          } else {
            show();
          }
        }}
      >
        <Sizer opts={opts} cur={cur} />
      </button>
      {open && (
        <Listbox
          id={id}
          label={props["aria-label"]}
          opts={opts}
          cur={cur}
          active={active}
          pos={pos}
          setActive={setActive}
          choose={choose}
        />
      )}
    </span>
  );
}

/**
 * keyIndex maps a key to what it does: "open", "choose", "tab", a new
 * option index, or null for a key the list does not use.
 */
export function keyIndex(
  e: KeyboardEvent,
  opts: SelectOption[],
  at: number,
  open: boolean,
): "open" | "choose" | "tab" | number | null {
  const k = e.key;
  if (!open) {
    return ["Enter", " ", "ArrowDown", "ArrowUp", "Home", "End"].includes(k) ? "open" : null;
  }
  if (k === "Enter" || k === " " || (k === "ArrowUp" && e.altKey)) {
    return "choose";
  } else if (k === "Tab") {
    return "tab";
  }
  const moves: Record<string, () => number> = {
    ArrowDown: () => step(opts, at, 1),
    ArrowUp: () => step(opts, at, -1),
    Home: () => step(opts, -1, 1),
    End: () => step(opts, opts.length, -1),
  };
  const m = moves[k];
  return m ? m() : null;
}
