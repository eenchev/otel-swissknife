// Small popovers: a help (ⓘ) button next to a title, a lock mark for
// settings from the config file, and a "⋯" menu for the less used actions.
// A popover opens on click (or Enter/Space), and closes on Escape and on a
// click outside it. Escape puts the focus back on the button. A menu takes
// the focus on its first item, and the arrow keys move in it.

import type { ComponentChildren, JSX, RefObject } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";

import { menuKey } from "../lib/focus";

const DOCS = "https://github.com/eenchev/otel-swissknife/blob/main/docs/";

/** usePopover gives the open state of a popover that closes on Escape and on a click outside root. */
export function usePopover<T extends HTMLElement>(): [
  boolean,
  (v: boolean) => void,
  RefObject<T | null>,
] {
  const [open, setOpen] = useState(false);
  const root = useRef<T>(null);
  useEffect(() => {
    if (!open) {
      return;
    }
    const onKey = (e: KeyboardEvent): void => {
      if (e.key === "Escape") {
        setOpen(false);
        root.current?.querySelector("button")?.focus();
      }
    };
    const onClick = (e: MouseEvent): void => {
      if (root.current && !root.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    // A fixed popover does not move with the page, so a scroll closes it.
    const onScroll = (e: Event): void => {
      if (!(e.target instanceof Node && root.current?.contains(e.target))) {
        setOpen(false);
      }
    };
    addEventListener("keydown", onKey);
    addEventListener("mousedown", onClick);
    addEventListener("scroll", onScroll, true);
    return () => {
      removeEventListener("keydown", onKey);
      removeEventListener("mousedown", onClick);
      removeEventListener("scroll", onScroll, true);
    };
  }, [open]);
  return [open, setOpen, root];
}

/** Help is a ⓘ button that opens a short explanation, with a link to a doc in docs/. */
// fixedBelow places a popover under its button with fixed coordinates, so a
// card that clips its content (overflow: hidden) does not cut it.
function fixedBelow(el: Element, alignRight: boolean): Record<string, string> {
  const r = el.getBoundingClientRect();
  const top = String(r.bottom + 4) + "px";
  return alignRight
    ? { position: "fixed", top, right: String(innerWidth - r.right) + "px", left: "auto" }
    : { position: "fixed", top, left: String(Math.min(r.left, innerWidth - 336)) + "px" };
}

export function Help(props: { children: ComponentChildren; doc?: string }): JSX.Element {
  const [open, setOpen, root] = usePopover<HTMLSpanElement>();
  const [pos, setPos] = useState<Record<string, string>>({});
  return (
    <span class="help" ref={root}>
      <button
        class="help-btn"
        aria-label="Help"
        aria-expanded={open}
        onClick={(e) => {
          setPos(fixedBelow(e.currentTarget, false));
          setOpen(!open);
        }}
      >
        <svg width="14" height="14" viewBox="0 0 16 16" aria-hidden="true">
          <circle cx="8" cy="8" r="6.5" fill="none" stroke="currentColor" stroke-width="1.3" />
          <path d="M8 7.2v4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
          <circle cx="8" cy="4.9" r="0.9" fill="currentColor" />
        </svg>
      </button>
      {open && (
        <span class={props.doc ? "popover has-doc" : "popover"} role="dialog" style={pos}>
          {props.children}
          {props.doc && (
            <a class="popover-doc" href={DOCS + props.doc} target="_blank" rel="noreferrer">
              Docs
              <span aria-hidden="true">→</span>
            </a>
          )}
        </span>
      )}
    </span>
  );
}

/** Lock marks a value that comes from the config file and cannot change here. */
export function Lock(): JSX.Element {
  const text = "Set in the config file. Edit the file and reload the config to change it.";
  return (
    <span class="lock" title={text} aria-label={text} role="img">
      <svg width="12" height="12" viewBox="0 0 16 16" aria-hidden="true">
        <rect x="3" y="7" width="10" height="7" rx="1.5" fill="currentColor" />
        <path d="M5 7V5a3 3 0 0 1 6 0v2" fill="none" stroke="currentColor" stroke-width="1.5" />
      </svg>
    </span>
  );
}

export interface MenuAction {
  label: string;
  onClick?: () => void;
  href?: string;
  danger?: boolean;
  title?: string;
  newTab?: boolean; // a link that opens in a new tab
  current?: boolean; // a link to the page that shows now
}

// MenuItem is one entry of a More menu: a link or a button. Both close the
// menu; a button gives the focus back to the menu button.
function MenuItem(props: { a: MenuAction; close: (focus: boolean) => void }): JSX.Element {
  const { a, close } = props;
  if (a.href) {
    return (
      <a
        role="menuitem"
        href={a.href}
        title={a.title}
        class={a.current ? "on" : undefined}
        aria-current={a.current ? "page" : undefined}
        onClick={() => {
          close(false);
        }}
        target={a.newTab ? "_blank" : undefined}
        rel={a.newTab ? "noreferrer" : undefined}
      >
        {a.label}
      </a>
    );
  }
  return (
    <button
      role="menuitem"
      class={a.danger ? "danger" : ""}
      title={a.title}
      onClick={() => {
        close(true);
        a.onClick?.();
      }}
    >
      {a.label}
    </button>
  );
}

/** More is a "⋯" button with a menu of actions. A label and an icon make
 * another menu button, such as the settings cog of the top bar. */
export function More(props: {
  actions: (MenuAction | false | "" | null | undefined)[];
  label?: string;
  icon?: ComponentChildren;
  on?: boolean; // the button shows as active
  menuClass?: string; // one more class on the open menu
}): JSX.Element | null {
  const [open, setOpen, root] = usePopover<HTMLSpanElement>();
  const [pos, setPos] = useState<Record<string, string>>({});
  const menu = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (open) {
      menu.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus();
    }
  }, [open]);
  const acts = props.actions.filter((a): a is MenuAction => !!a);
  if (acts.length === 0) {
    return null;
  }
  return (
    <span class="more-menu" ref={root}>
      <button
        class={props.on ? "icon-btn on" : "icon-btn"}
        aria-label={props.label ?? "More actions"}
        title={props.label}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={(e) => {
          setPos(fixedBelow(e.currentTarget, true));
          setOpen(!open);
        }}
      >
        <span aria-hidden="true">{props.icon ?? "⋯"}</span>
      </button>
      {open && (
        <span
          class={"popover menu " + (props.menuClass ?? "")}
          role="menu"
          ref={menu}
          style={pos}
          onKeyDown={(e) => {
            if (e.key === "Tab") {
              setOpen(false);
            } else if (menu.current) {
              menuKey(e, menu.current);
            }
          }}
        >
          {acts.map((a) => (
            <MenuItem
              key={a.label}
              a={a}
              close={(focus) => {
                setOpen(false);
                if (focus) {
                  root.current?.querySelector("button")?.focus();
                }
              }}
            />
          ))}
        </span>
      )}
    </span>
  );
}

/** FilterMenu is a "Filters" button with the number of set filters. It opens the less used filters. */
export function FilterMenu(props: { count: number; children: ComponentChildren }): JSX.Element {
  const [open, setOpen, root] = usePopover<HTMLSpanElement>();
  const [pos, setPos] = useState<Record<string, string>>({});
  return (
    <span class="filter-menu" ref={root}>
      <button
        aria-expanded={open}
        aria-haspopup="dialog"
        class={props.count ? "on" : ""}
        onClick={(e) => {
          setPos(fixedBelow(e.currentTarget, true));
          setOpen(!open);
        }}
      >
        {props.count > 0 ? `Filters (${String(props.count)})` : "Filters"}
      </button>
      {open && (
        <span class="popover filter-pop" role="dialog" aria-label="Filters" style={pos}>
          {props.children}
        </span>
      )}
    </span>
  );
}
