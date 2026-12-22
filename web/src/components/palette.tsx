// The command palette: ⌘K (Mac) or Ctrl+K (Linux, Windows) opens it. Type
// to find a page, a view, a lens or an action, and press Enter. The focus
// stays in the palette, and goes back to where it was when it closes.
import type { JSX } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";

import { onMain } from "../lib/features";
import { trapTab, useRestoreFocus } from "../lib/focus";
import { isModKey, modKey } from "../lib/keys";
import { SIGNALS, SIGNAL_TITLES } from "../lib/types";
import { setTheme } from "./ui";
import { viewsOf } from "./sidebar";

export interface Command {
  label: string;
  group: string;
  href?: string;
  run?: () => void;
}

const LENSES: [string, string][] = [
  ["checks", "Checks"],
  ["clock", "Clock skew"],
  ["duplicates", "Duplicates"],
  ["pii", "PII"],
  ["cardinality", "Cardinality"],
  ["arrow", "OTel Arrow"],
  ["diff", "Compare"],
];

const PAGES: [string, string][] = [
  ["#/overview", "Overview"],
  ["#/composer", "Send a sample"],
  ["#/collector", "Test a Collector"],
  ["#/pipeline?stage=receivers", "Pipeline: receivers"],
  ["#/pipeline?stage=transforms", "Pipeline: transforms"],
  ["#/pipeline?stage=destinations", "Pipeline: destinations"],
  ["#/pipeline?stage=simulate", "Pipeline: simulation"],
  ["#/agents", "Agents"],
  ["#/settings", "Settings"],
];

/** commands are all the entries of the palette, without the ones from the query. */
export function commands(toggleLive: () => void): Command[] {
  const self: [string, string][] = onMain()
    ? [
        ["#/cluster", "Cluster: health"],
        ["#/cluster?tab=instances", "Cluster: instances"],
        ["#/cluster?tab=partitions", "Cluster: partitions"],
        ["#/cluster?tab=telemetry", "Cluster: logs and metrics"],
        ["#/cluster?tab=settings", "Cluster: settings"],
      ]
    : [
        ["#/health", "Health"],
        ["#/health?tab=telemetry", "Health: logs and metrics"],
      ];
  const out: Command[] = [...PAGES, ...self].map(([href, label]) => ({
    label,
    href,
    group: "Page",
  }));
  for (const s of SIGNALS) {
    const t = SIGNAL_TITLES[s];
    for (const v of viewsOf(s)) {
      if (v.key !== "insights") {
        out.push({ label: `${t}: ${v.label}`, href: `#/${s}?tab=${v.key}`, group: "View" });
      }
    }
    for (const [key, label] of LENSES) {
      out.push({
        label: `${t}: ${label}`,
        href: `#/${s}?tab=insights&lens=${key}`,
        group: "Insight",
      });
    }
  }
  out.push(
    { label: "Pause or resume the refresh", group: "Action", run: toggleLive },
    {
      label: "Theme: dark",
      group: "Action",
      run: () => {
        setTheme("dark");
      },
    },
    {
      label: "Theme: light",
      group: "Action",
      run: () => {
        setTheme("light");
      },
    },
    {
      label: "Theme: auto",
      group: "Action",
      run: () => {
        setTheme("auto");
      },
    },
  );
  return out;
}

const TRACE_ID = /^[0-9a-f]{32}$/i;

/** match is the commands for the query: a trace id first, then the labels that have all words. */
export function match(all: Command[], query: string): Command[] {
  const q = query.trim().toLowerCase();
  const extra: Command[] = TRACE_ID.test(q)
    ? [{ label: `Open trace ${q}`, group: "Trace", href: `#/trace?id=${q}` }]
    : [];
  const words = q.split(/\s+/).filter(Boolean);
  const found = all.filter((c) => words.every((w) => c.label.toLowerCase().includes(w)));
  return [...extra, ...found].slice(0, 50);
}

function go(c: Command): void {
  if (c.href) {
    location.hash = c.href.slice(1);
  }
  c.run?.();
}

function List(props: { list: Command[]; at: number; pick: (c: Command) => void }): JSX.Element {
  if (props.list.length === 0) {
    return <div class="empty">Nothing found.</div>;
  }
  return (
    <ul id="palette-list" role="listbox" aria-label="Results">
      {props.list.map((c, i) => (
        <li
          key={c.group + c.label}
          id={"palette-" + String(i)}
          role="option"
          aria-selected={i === props.at}
          class={i === props.at ? "on" : undefined}
          onMouseDown={(e) => {
            e.preventDefault();
            props.pick(c);
          }}
        >
          <span>{c.label}</span>
          <span class="hint">{c.group}</span>
        </li>
      ))}
    </ul>
  );
}

function step(e: KeyboardEvent, at: number, n: number): number | null {
  if (e.key === "ArrowDown") {
    return Math.min(at + 1, n - 1);
  }
  if (e.key === "ArrowUp") {
    return Math.max(at - 1, 0);
  }
  return null;
}

// useModK calls toggle on ⌘K (Mac) or Ctrl+K (Linux, Windows).
function useModK(toggle: () => void): void {
  useEffect(() => {
    const on = (e: KeyboardEvent): void => {
      if (isModKey(e, "k")) {
        e.preventDefault();
        toggle();
      }
    };
    window.addEventListener("keydown", on);
    return () => {
      window.removeEventListener("keydown", on);
    };
    // toggle only sets state, so the first one is enough.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
}

export function Palette(props: { toggleLive: () => void }): JSX.Element | null {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [at, setAt] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  useModK(() => {
    setOpen((o) => !o);
    setQuery("");
    setAt(0);
  });
  // Before the focus moves to the input: it keeps the element that had it.
  useRestoreFocus(open);
  useEffect(() => {
    if (open) {
      input.current?.focus();
    }
  }, [open]);
  if (!open) {
    return null;
  }
  const list = match(commands(props.toggleLive), query);
  const pick = (c: Command): void => {
    setOpen(false);
    go(c);
  };
  return (
    <div
      class="palette-backdrop"
      onMouseDown={() => {
        setOpen(false);
      }}
    >
      <div
        class="palette"
        role="dialog"
        aria-modal="true"
        aria-label="Command palette"
        onMouseDown={(e) => {
          e.stopPropagation();
        }}
        onKeyDown={(e) => {
          trapTab(e, e.currentTarget);
        }}
      >
        <input
          ref={input}
          role="combobox"
          aria-expanded="true"
          aria-controls="palette-list"
          aria-activedescendant={list.length ? "palette-" + String(at) : undefined}
          placeholder="Go to a page, a view or an action, or paste a trace id…"
          value={query}
          onInput={(e) => {
            setQuery((e.target as HTMLInputElement).value);
            setAt(0);
          }}
          onKeyDown={(e) => {
            const next = step(e, at, list.length);
            if (next !== null) {
              e.preventDefault();
              setAt(next);
            } else if (e.key === "Enter" && list[at]) {
              pick(list[at]);
            } else if (e.key === "Escape") {
              // Esc closes only the palette, not also the open item or
              // trace below it (that re-render made the screen flicker).
              e.stopPropagation();
              setOpen(false);
            }
          }}
        />
        <List list={list} at={at} pick={pick} />
        <div class="hint palette-foot kbd-hint">
          ↑↓ to move · Enter to open · Esc to close · {modKey()}K to open again
        </div>
      </div>
    </div>
  );
}
