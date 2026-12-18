// The left sidebar: the views of the chosen signal and the tools. Overview
// and the signal itself are tabs in the top bar (SignalChips). On a narrow screen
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
  traces: [{ key: "spanmetrics", label: "Span metrics" }],
  profiles: [{ key: "functions", label: "Flame graph" }],
};
// The settings of one signal. The settings of all signals are in the top bar.
const SIGNAL_CONFIG: Partial<Record<Signal, View[]>> = {
  traces: [{ key: "sampling", label: "Tail sampling" }],
};

export function viewsOf(s: Signal): View[] {
  return [...COMMON, ...(EXTRA[s] ?? []), ...(SIGNAL_CONFIG[s] ?? [])];
}

const TOOLS: View[] = [
  { key: "composer", label: "Send" },
  { key: "collector", label: "Collector" },
];

// configure is the settings of all signals, as buttons in the top bar.
function configure(f: Features): View[] {
  return [
    { key: "pipeline", label: "Pipeline" },
    ...(f.opamp ? [{ key: "agents", label: "Agents" }] : []),
    { key: "settings", label: "Settings" },
  ];
}

// toolHref is the link of a tool. The Send page sends the sidebar's signal.
export function toolHref(key: string, signal: Signal): string {
  return key === "composer" ? `#/composer?signal=${signal}` : "#/" + key;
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
    <>
      {/* On narrow screens a tap outside the open sidebar closes it. */}
      {props.open && <div class="sidebar-backdrop" aria-hidden="true" onClick={props.onPick} />}
      <aside class={props.open ? "sidebar open" : "sidebar"}>
        <nav id="nav-pages" aria-label="Pages" onClick={props.onPick}>
          <h2>{SIGNAL_TITLES[signal]}</h2>
          {[...COMMON, ...(EXTRA[signal] ?? [])].map((v) => (
            <Link
              key={v.key}
              href={`#/${signal}?tab=${v.key}`}
              active={onSignal && tab === v.key}
              label={v.label}
              sub
            />
          ))}
          <h2>Tools</h2>
          {TOOLS.map((v) => (
            <Link
              key={v.key}
              href={toolHref(v.key, signal)}
              active={page === v.key}
              label={v.label}
            />
          ))}
          <SignalConfig signal={signal} tab={onSignal ? tab : ""} />
        </nav>
      </aside>
    </>
  );
}

function SignalConfig(props: { signal: Signal; tab: string }): JSX.Element | null {
  const views = SIGNAL_CONFIG[props.signal];
  if (!views) {
    return null;
  }
  return (
    <>
      <h2>Configure {SIGNAL_TITLES[props.signal].toLowerCase()}</h2>
      {views.map((v) => (
        <Link
          key={v.key}
          href={`#/${props.signal}?tab=${v.key}`}
          active={props.tab === v.key}
          label={v.label}
          sub
        />
      ))}
    </>
  );
}

/** ConfigLinks are the settings of all signals, next to Pause in the top bar. */
export function ConfigLinks(props: { page: string; features: Features }): JSX.Element {
  return (
    <nav class="top-config" aria-label="Configure">
      {configure(props.features).map((v) => (
        <a
          key={v.key}
          href={"#/" + v.key}
          class={props.page === v.key ? "btn on" : "btn"}
          aria-current={props.page === v.key ? "page" : undefined}
        >
          {v.label}
        </a>
      ))}
    </nav>
  );
}

/** SignalChips are the top tabs: Overview, then the signals. The view stays when the next signal has it. */
export function SignalChips(props: { page: string; signal: Signal; tab: string }): JSX.Element {
  const overview = props.page === "overview";
  return (
    <nav class="signal-chips" aria-label="Signal">
      <a
        href="#/overview"
        class={overview ? "chip-link on" : "chip-link"}
        aria-current={overview ? "page" : undefined}
      >
        Overview
      </a>
      {SIGNALS.map((s) => {
        const tab = viewsOf(s).some((v) => v.key === props.tab) ? props.tab : "captures";
        const on = props.page === s;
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

const TITLES: Record<string, string> = {
  overview: "Overview",
  trace: "Trace",
  pipeline: "Pipeline",
  agents: "Agents",
  settings: "Settings",
  ...Object.fromEntries(TOOLS.map((v) => [v.key, v.label])),
};

/** pageTitle is the name of the page, for the browser tab and the screen reader. */
export function pageTitle(page: string, tab: string): string {
  const s = SIGNALS.find((x) => x === page);
  if (s) {
    const view = viewsOf(s).find((v) => v.key === tab);
    return SIGNAL_TITLES[s] + (view ? ": " + view.label : "");
  }
  return TITLES[page] ?? "Overview";
}
