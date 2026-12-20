// The left sidebar: the views of the signal (on a signal page) and the Send
// tool. The settings of all signals are in the cog menu of the top bar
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

const TOOLS: View[] = [{ key: "composer", label: "Send" }];

// configure is the pages of the cog menu: the settings of all signals and
// the Collector config tools.
export function configure(f: Features): View[] {
  return [
    { key: "pipeline", label: "Pipeline" },
    ...(f.opamp ? [{ key: "agents", label: "Agents" }] : []),
    { key: "collector", label: "Collector" },
    { key: "settings", label: "Settings" },
  ];
}

/** SettingsMenu is the cog button of the top bar with the configure pages. */
export function SettingsMenu(props: { page: string; features: Features }): JSX.Element | null {
  const { page } = props;
  const views = configure(props.features);
  return (
    <More
      label="Settings menu"
      icon={<CogIcon />}
      on={views.some((v) => v.key === page)}
      actions={views.map((v) => ({ label: v.label, href: "#/" + v.key, current: v.key === page }))}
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
  open: boolean;
  onPick: () => void;
}): JSX.Element {
  const { page, tab, signal } = props;
  const onSignal = page === signal;
  // The views of a signal show on its pages and on a trace (a part of traces).
  const views = onSignal || page === "trace";
  return (
    <>
      {/* On narrow screens a tap outside the open sidebar closes it. */}
      {props.open && <div class="sidebar-backdrop" aria-hidden="true" onClick={props.onPick} />}
      <aside class={props.open ? "sidebar open" : "sidebar"}>
        <nav id="nav-pages" aria-label="Pages" onClick={props.onPick}>
          {views && (
            <>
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
            </>
          )}
          <h2>Tools</h2>
          {TOOLS.map((v) => (
            <Link
              key={v.key}
              href={toolHref(v.key, signal)}
              active={page === v.key}
              label={v.label}
            />
          ))}
        </nav>
      </aside>
    </>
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
  ...Object.fromEntries(TOOLS.map((v) => [v.key, v.label])),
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
