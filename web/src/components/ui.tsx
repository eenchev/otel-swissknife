import type { ComponentChildren, JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { show } from "../lib/format";
import type { Attrs } from "../lib/types";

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
  return <div class={error ? "banner error" : "banner"}>{children}</div>;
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

// Seg is a segmented control.
export function Seg<T extends string>(props: {
  options: readonly (readonly [T, string])[];
  value: T;
  onChange: (v: T) => void;
  label?: string;
}): JSX.Element {
  return (
    <div class="seg" role="group" aria-label={props.label}>
      {props.options.map(([k, l]) => (
        <button
          key={k}
          class={props.value === k ? "on" : ""}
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
