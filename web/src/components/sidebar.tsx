// The left sidebar: all pages, and the views of the chosen signal. The
// signal itself is a chip in the top bar (SignalChips). On a narrow screen
// the sidebar opens over the page from the ☰ button.
import type { JSX } from "preact";

import type { Features } from "../lib/features";
import { SIGNALS, SIGNAL_TITLES, type Signal } from "../lib/types";

export interface View {
  key: string;
  label: string;
}

// The views of each signal, in the order of the sidebar.
const COMMON: View[] = [
  { key: "captures", label: "Items" },
  { key: "requests", label: "Requests" },
  { key: "breakdown", label: "Breakdown" },
  { key: "insights", label: "Insights" },
];
const EXTRA: Partial<Record<Signal, View[]>> = {
  traces: [
    { key: "sampling", label: "Tail sampling" },
    { key: "spanmetrics", label: "Span metrics" },
  ],
  profiles: [{ key: "functions", label: "Functions" }],
};

export function viewsOf(s: Signal): View[] {
  return [...COMMON, ...(EXTRA[s] ?? [])];
}

const TOOLS: View[] = [
  { key: "composer", label: "Send" },
  { key: "processors", label: "Transforms" },
  { key: "collector", label: "Collector" },
];

function configure(f: Features): View[] {
  return [
    { key: "destinations", label: "Destinations" },
    ...(f.opamp ? [{ key: "agents", label: "Agents" }] : []),
    { key: "settings", label: "Settings" },
  ];
}

function Link(props: { href: string; active: boolean; label: string; sub?: boolean }): JSX.Element {
  return (
    <a
      href={props.href}
      class={(props.sub ? "sub " : "") + (props.active ? "active" : "")}
      aria-current={props.active ? "page" : undefined}
    >
      {props.label}
    </a>
  );
}

export function Sidebar(props: {
  page: string;
  tab: string;
  signal: Signal;
  features: Features;
  open: boolean;
  onPick: () => void;
}): JSX.Element {
  const { page, tab, signal } = props;
  const onSignal = page === signal;
  return (
    <aside class={props.open ? "sidebar open" : "sidebar"}>
      <nav id="nav-pages" aria-label="Pages" onClick={props.onPick}>
        <Link href="#/overview" active={page === "overview"} label="Overview" />
        <h4>{SIGNAL_TITLES[signal]}</h4>
        {viewsOf(signal).map((v) => (
          <Link
            key={v.key}
            href={`#/${signal}?tab=${v.key}`}
            active={onSignal && tab === v.key}
            label={v.label}
            sub
          />
        ))}
        <h4>Tools</h4>
        {TOOLS.map((v) => (
          <Link key={v.key} href={"#/" + v.key} active={page === v.key} label={v.label} />
        ))}
        <h4>Configure</h4>
        {configure(props.features).map((v) => (
          <Link key={v.key} href={"#/" + v.key} active={page === v.key} label={v.label} />
        ))}
      </nav>
    </aside>
  );
}

/** SignalChips picks the signal; the view stays when the next signal has it. */
export function SignalChips(props: { signal: Signal; tab: string; active: boolean }): JSX.Element {
  return (
    <nav class="signal-chips" aria-label="Signal">
      {SIGNALS.map((s) => {
        const tab = viewsOf(s).some((v) => v.key === props.tab) ? props.tab : "captures";
        const on = props.active && s === props.signal;
        return (
          <a
            key={s}
            href={`#/${s}?tab=${tab}`}
            class={on ? "chip-link on" : "chip-link"}
            aria-current={on ? "page" : undefined}
          >
            {SIGNAL_TITLES[s]}
          </a>
        );
      })}
    </nav>
  );
}
