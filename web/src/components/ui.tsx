import type { ComponentChildren, JSX } from "preact";
import { useState } from "preact/hooks";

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

export function ErrorBanner({ text }: { text: string | null | undefined }): JSX.Element | null {
  return text ? <Banner error>{text}</Banner> : null;
}

export function Loading(): JSX.Element {
  return <div class="empty">Loading…</div>;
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

type Theme = "auto" | "light" | "dark";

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

const THEMES = [
  ["auto", "auto"],
  ["light", "light"],
  ["dark", "dark"],
] as const;

export function ThemeToggle(): JSX.Element {
  const [theme, setTheme] = useState<Theme>(savedTheme);
  return (
    <Seg
      label="Theme"
      options={THEMES}
      value={theme}
      onChange={(t) => {
        setTheme(t);
        applyTheme(t);
      }}
    />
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
