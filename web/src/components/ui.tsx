import type { ComponentChildren, JSX, RefObject } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";

import { show } from "../lib/format";
import type { Attrs } from "../lib/types";

/** A signal name as a neutral pill with its own colour dot. Green and red
 * stay for status only. A quiet flow shows a hollow dot and muted text. */
export function SignalBadge(props: { signal: string; quiet?: boolean }): JSX.Element {
  const cls = `pill sig sig-${props.signal}${props.quiet ? " quiet" : ""}`;
  return (
    <span class={cls} title={props.quiet ? `${props.signal}: no recent items` : undefined}>
      {props.signal}
    </span>
  );
}

export function Pill({
  state,
  children,
  title,
}: {
  state: string;
  children?: ComponentChildren;
  title?: string;
}): JSX.Element {
  return (
    <span class={`pill ${state}`} title={title}>
      {children ?? state}
    </span>
  );
}

export function Banner({
  error,
  children,
}: {
  error?: boolean;
  children: ComponentChildren;
}): JSX.Element {
  // A screen reader reads an error at once, and a note when it is idle.
  return (
    <div class={error ? "banner error" : "banner"} role={error ? "alert" : "status"}>
      {children}
    </div>
  );
}

// linkify makes the https links of a text clickable.
export function linkify(text: string): ComponentChildren {
  return text.split(/(https:\/\/[^\s)]+)/).map((part, i) =>
    i % 2 ? (
      <a key={i} href={part} target="_blank" rel="noreferrer">
        {part}
      </a>
    ) : (
      part
    ),
  );
}

export function ErrorBanner({ text }: { text: string | null | undefined }): JSX.Element | null {
  return text ? <Banner error>{linkify(text)}</Banner> : null;
}

export function Loading(): JSX.Element {
  return <div class="empty loading">Loading…</div>;
}

// Seg is a segmented control. An option can have a tone: the choice of a
// state that needs a look (warn is yellow, bad is red).
export function Seg<T extends string>(props: {
  options: readonly (readonly [T, string, ("warn" | "bad")?])[];
  value: T;
  onChange: (v: T) => void;
  label?: string;
}): JSX.Element {
  return (
    <div class="seg" role="group" aria-label={props.label}>
      {props.options.map(([k, l, tone = ""]) => (
        <button
          key={k}
          class={[props.value === k && "on", tone].filter(Boolean).join(" ")}
          onClick={() => {
            props.onChange(k);
          }}
        >
          {l}
        </button>
      ))}
    </div>
  );
}

export function KV({ obj }: { obj: Attrs | undefined | null }): JSX.Element {
  const entries = Object.entries(obj ?? {}).sort(([a], [b]) => a.localeCompare(b));
  if (!entries.length) {
    return <div class="hint">none</div>;
  }
  return (
    <div class="kv">
      {entries.map(([k, v]) => [<span key={k}>{k}</span>, <span key={k + "="}>{show(v)}</span>])}
    </div>
  );
}

export function Headers({ headers }: { headers: Record<string, string> }): JSX.Element {
  return (
    <div class="kv">
      {Object.entries(headers)
        .sort(([a], [b]) => a.localeCompare(b))
        .map(([k, v]) => [<span key={k}>{k}</span>, <span key={k + "="}>{v}</span>])}
    </div>
  );
}

export type Theme = "auto" | "light" | "dark";
const THEME_EVENT = "osk-theme";

/** setTheme changes the theme from anywhere, for example the command palette. */
export function setTheme(t: Theme): void {
  applyTheme(t);
  window.dispatchEvent(new CustomEvent<Theme>(THEME_EVENT, { detail: t }));
}

function applyTheme(t: Theme): void {
  if (t === "auto") {
    localStorage.removeItem("osk-theme");
    delete document.documentElement.dataset.theme;
  } else {
    localStorage.setItem("osk-theme", t);
    document.documentElement.dataset.theme = t;
  }
}

function savedTheme(): Theme {
  const t = localStorage.getItem("osk-theme");
  return t === "light" || t === "dark" ? t : "auto";
}

// The theme button cycles auto → light → dark. Its icon shows the theme now.
const NEXT: Record<Theme, Theme> = { auto: "light", light: "dark", dark: "auto" };
const THEME_HINT: Record<Theme, string> = {
  auto: "Theme: auto (as the system)",
  light: "Theme: light",
  dark: "Theme: dark",
};

function ThemeIcon({ theme }: { theme: Theme }): JSX.Element {
  const common = {
    width: 16,
    height: 16,
    viewBox: "0 0 16 16",
    fill: "none",
    stroke: "currentColor",
    "stroke-width": 1.5,
    "aria-hidden": true,
  } as const;
  if (theme === "light") {
    return (
      <svg {...common}>
        <circle cx="8" cy="8" r="3" />
        <path d="M8 1v1.5M8 13.5V15M1 8h1.5M13.5 8H15M3 3l1 1M12 12l1 1M3 13l1-1M12 4l1-1" />
      </svg>
    );
  }
  if (theme === "dark") {
    return (
      <svg {...common}>
        <path d="M13.5 9.5A5.5 5.5 0 1 1 6.5 2.5a4.5 4.5 0 0 0 7 7z" />
      </svg>
    );
  }
  return (
    <svg {...common}>
      <circle cx="8" cy="8" r="6" />
      <path d="M8 2a6 6 0 0 1 0 12z" fill="currentColor" />
    </svg>
  );
}

export function ThemeToggle(): JSX.Element {
  const [theme, setLocal] = useState<Theme>(savedTheme);
  useEffect(() => {
    const on = (e: Event): void => {
      setLocal((e as CustomEvent<Theme>).detail);
    };
    window.addEventListener(THEME_EVENT, on);
    return () => {
      window.removeEventListener(THEME_EVENT, on);
    };
  }, []);
  const hint = `${THEME_HINT[theme]}. Click for ${NEXT[theme]}.`;
  return (
    <button
      class="icon-btn"
      title={hint}
      aria-label={hint}
      onClick={() => {
        setTheme(NEXT[theme]);
      }}
    >
      <ThemeIcon theme={theme} />
    </button>
  );
}

/** Check is an on/off choice, shown as a switch (a checkbox with role="switch"). */
export function Check(props: {
  checked: boolean;
  onChange: (v: boolean) => void;
  children: ComponentChildren;
  disabled?: boolean;
}): JSX.Element {
  return (
    <label class="check">
      <input
        type="checkbox"
        role="switch"
        class="switch"
        disabled={props.disabled}
        checked={props.checked}
        onChange={(e) => {
          props.onChange(e.currentTarget.checked);
        }}
      />{" "}
      {props.children}
    </label>
  );
}

// SignalChecks toggles which signals a destination takes.
export function SignalChecks<S extends string>(props: {
  all: readonly S[];
  value: S[];
  onChange: (v: S[]) => void;
}): JSX.Element {
  return (
    <>
      {props.all.map((s) => (
        <Check
          key={s}
          checked={props.value.includes(s)}
          onChange={(on) => {
            props.onChange(on ? [...props.value, s] : props.value.filter((x) => x !== s));
          }}
        >
          {s}
        </Check>
      ))}
    </>
  );
}

// CopyButton copies text to the clipboard and then says "Copied".
export function CopyButton({ text }: { text: string }): JSX.Element {
  const [copied, setCopied] = useState(false);
  return (
    <button
      type="button"
      class="copy-btn"
      onClick={() => {
        void navigator.clipboard.writeText(text).then(() => {
          setCopied(true);
        });
      }}
    >
      {copied ? "Copied" : "Copy"}
    </button>
  );
}

// The icons of the panel corner actions, in the 16 px line style of the app.
const actIcons = {
  reset: (
    <>
      <path d="M2.5 8a5.5 5.5 0 1 0 1.6-3.9" />
      <path d="M2.5 2.5v3h3" />
    </>
  ),
  clear: <path d="M3 4.5h10M6.5 4.5V3h3v1.5M4.5 4.5l.6 8.5h5.8l.6-8.5" />,
  manage: (
    <>
      <path d="M2.5 5h6M11.5 5h2M2.5 11h2M7.5 11h6" />
      <circle cx="10" cy="5" r="1.5" />
      <circle cx="6" cy="11" r="1.5" />
    </>
  ),
  close: <path d="M4 4l8 8M12 4l-8 8" />,
  clock: (
    <>
      <circle cx="8" cy="8" r="5.5" />
      <path d="M8 5v3l2 1.5" />
    </>
  ),
  add: <path d="M8 3v10M3 8h10" />,
  import: <path d="M8 10V2.5M5 5.5l3-3 3 3M2.5 10v3h11v-3" />,
  expand: <path d="M9.5 2.5h4v4M13.5 2.5L9 7M6.5 13.5h-4v-4M2.5 13.5L7 9" />,
  collapse: <path d="M13 3L9 7M9 3.5V7h3.5M3 13l4-4M7 12.5V9H3.5" />,
};

/** ActIcon is one icon of the panel corner actions. */
export function ActIcon({
  name,
  size,
}: {
  name: keyof typeof actIcons;
  size: number;
}): JSX.Element {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      stroke-width={1.5}
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      {actIcons[name]}
    </svg>
  );
}

/**
 * HeadAction is a quiet action in the corner of a panel: a grey icon and a
 * short label. With href it is a link, else a button.
 */
export function HeadAction(props: {
  icon: "reset" | "clear" | "manage" | "add" | "expand" | "collapse";
  label: string;
  title?: string;
  href?: string;
  onClick?: () => void;
}): JSX.Element {
  const body = (
    <>
      <ActIcon name={props.icon} size={14} />
      <span>{props.label}</span>
    </>
  );
  if (props.href) {
    return (
      <a class="head-act" href={props.href} title={props.title}>
        {body}
      </a>
    );
  }
  return (
    <button class="head-act" title={props.title} onClick={props.onClick}>
      {body}
    </button>
  );
}

/** CloseButton is the ✕ in the corner of a panel that closes it. */
export function CloseButton({ onClick }: { onClick: () => void }): JSX.Element {
  return (
    <button class="head-act icon" aria-label="Close" title="Close" onClick={onClick}>
      <ActIcon name="close" size={16} />
    </button>
  );
}

/**
 * scrollRegion makes a box that can scroll sideways reachable by keyboard:
 * Tab stops on it and the arrow keys scroll it (WCAG 2.1.1).
 */
export function scrollRegion(label: string): {
  tabIndex: number;
  role: "region";
  "aria-label": string;
} {
  return { tabIndex: 0, role: "region", "aria-label": label };
}

/** showActive scrolls a sideways-scrolling row to center its active link. */
export function showActive(row: HTMLElement | null): void {
  const a = row?.querySelector<HTMLElement>('a[aria-current="page"]');
  if (!row || !a || row.scrollWidth <= row.clientWidth) {
    return;
  }
  row.scrollLeft = a.offsetLeft - row.offsetLeft - (row.clientWidth - a.offsetWidth) / 2;
}

/** useActiveInView gives the ref of a tab row. When key changes, the row shows its active tab. */
export function useActiveInView(key: string): RefObject<HTMLElement | null> {
  const row = useRef<HTMLElement>(null);
  useEffect(() => {
    showActive(row.current);
  }, [key]);
  return row;
}

/** PageTabs is the row of tabs of a page. Each tab is [key, label, link]. */
export function PageTabs(props: {
  label: string;
  value: string;
  tabs: (readonly [string, string, string])[];
}): JSX.Element {
  return (
    <nav class="page-tabs" aria-label={props.label} ref={useActiveInView(props.value)}>
      {props.tabs.map(([key, label, href]) => (
        <a key={key} href={href} aria-current={key === props.value ? "page" : undefined}>
          {label}
        </a>
      ))}
    </nav>
  );
}

/**
 * NumberField is a number input with its unit inside the field. With
 * none, an empty field is 0 and shows that text (such as "no limit"), so
 * no label has to say "0 = …".
 */
export function NumberField(props: {
  label: string;
  value: number;
  onChange: (v: number) => void;
  unit?: string;
  none?: string; // the meaning of an empty field (the value 0)
  step?: string;
  min?: string;
  disabled?: boolean;
}): JSX.Element {
  const empty = props.none !== undefined && props.value === 0;
  return (
    <label class="field">
      {props.label}
      <span class="with-unit">
        <input
          type="number"
          aria-label={props.label}
          min={props.min ?? "0"}
          step={props.step ?? "any"}
          value={empty ? "" : props.value}
          placeholder={props.none}
          disabled={props.disabled}
          onInput={(e) => {
            const n = Number(e.currentTarget.value);
            props.onChange(Number.isFinite(n) && n >= 0 ? n : 0);
          }}
        />
        {props.unit && <span class="unit">{props.unit}</span>}
      </span>
    </label>
  );
}
