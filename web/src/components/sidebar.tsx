// The left sidebar: the views of the signal, on a signal page only (on
// other pages its column is closed, so a page change opens or closes it
// smoothly). The
// tools and the settings of all signals are in the cog menu of the top bar
// (SettingsMenu). Overview and the signals are tabs in the
// top bar (SignalChips). On a narrow screen the sidebar opens over the page
// from the ☰ button.
import type { JSX } from "preact";

import { ALL_ON, type Features } from "../lib/features";
import { More } from "./popover";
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
export function viewsOf(s: Signal): View[] {
  return [...COMMON, ...(EXTRA[s] ?? [])];
}

// configure is the pages of the cog menu: Send a sample, the settings of
// all signals and Test a Collector (the Collector config tools).
export function configure(f: Features): View[] {
  return [
    { key: "composer", label: "Send a sample" },
    { key: "collector", label: "Test a Collector" },
    { key: "pipeline", label: "Pipeline" },
    ...(f.opamp ? [{ key: "agents", label: "Agents" }] : []),
    { key: "settings", label: "Settings" },
  ];
}

/** SettingsMenu is the cog button of the top bar with the configure pages. */
export function SettingsMenu(props: {
  page: string;
  signal: Signal;
  features: Features;
}): JSX.Element | null {
  const { page } = props;
  const views = configure(props.features);
  return (
    <More
      label="Settings menu"
      menuClass="cog-links"
      icon={<CogIcon />}
      on={views.some((v) => v.key === page)}
      actions={views.map((v) => ({
        label: v.label,
        href: toolHref(v.key, props.signal),
        current: v.key === page,
      }))}
    />
  );
}

function CogIcon(): JSX.Element {
  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      stroke-width="1.5"
      aria-hidden="true"
    >
      <circle cx="8" cy="8" r="2.2" />
      <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2M3.4 3.4l1.4 1.4M11.2 11.2l1.4 1.4M3.4 12.6l1.4-1.4M11.2 4.8l1.4-1.4" />
      <circle cx="8" cy="8" r="4.5" />
    </svg>
  );
}

// toolHref is the link of a page of the cog menu. The Send page sends the
// signal of the last signal page.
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

/** hasSidebar says if the page has a sidebar: a signal page or a trace. */
export function hasSidebar(page: string, signal: Signal): boolean {
  return page === signal || page === "trace";
}

export function Sidebar(props: {
  page: string;
  tab: string;
  signal: Signal;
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
        <div class="sidebar-in">
          <nav id="nav-pages" aria-label="Pages" onClick={props.onPick}>
            <h2>{SIGNAL_TITLES[signal]}</h2>
            {viewsOf(signal).map((v) => (
              <Link
                key={v.key}
                href={`#/${signal}?tab=${v.key}`}
                active={onSignal && tab === v.key}
                label={v.label}
                sub
              />
            ))}
          </nav>
        </div>
      </aside>
    </>
  );
}

/**
 * SignalChips are the top tabs: Overview, Cluster (Main of a distributed
 * setup only), then the signals. The view stays when the next signal has it.
 */
export function SignalChips(props: {
  page: string;
  signal: Signal;
  tab: string;
  cluster?: boolean;
}): JSX.Element {
  const overview = props.page === "overview";
  const cluster = props.page === "cluster";
  return (
    <nav class="signal-chips" aria-label="Signal">
      <a
        href="#/overview"
        class={overview ? "chip-link on" : "chip-link"}
        aria-current={overview ? "page" : undefined}
      >
        Overview
      </a>
      {props.cluster && (
        <a
          href="#/cluster"
          class={cluster ? "chip-link on" : "chip-link"}
          aria-current={cluster ? "page" : undefined}
        >
          Cluster
        </a>
      )}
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
  cluster: "Cluster",
  trace: "Trace",
  ...Object.fromEntries(configure(ALL_ON).map((v) => [v.key, v.label])),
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
