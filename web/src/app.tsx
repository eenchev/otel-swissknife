import type { JSX } from "preact";
import { useState } from "preact/hooks";

import { SignedIn } from "./components/signedIn";
import { ThemeToggle } from "./components/ui";
import { useHash } from "./lib/hooks";
import { SIGNALS, SIGNAL_TITLES, isSignal } from "./lib/types";
import { Agents } from "./pages/agents";
import { CollectorConfigPage } from "./pages/collectorConfig";
import { CollectorLint } from "./pages/collectorLint";
import { Composer } from "./pages/composer";
import { Destinations } from "./pages/destinations";
import { Overview } from "./pages/overview";
import { PipelineMap } from "./pages/pipelineMap";
import { Processors } from "./pages/processors";
import { Settings } from "./pages/settings";
import { SignalPage } from "./pages/signal";
import { TracePage } from "./pages/trace";

// The tabs, in groups: see, inspect each signal, tools, configure.
const TABS: [string, string][][] = [
  [
    ["overview", "Overview"],
    ["map", "Map"],
  ],
  SIGNALS.map((s): [string, string] => [s, SIGNAL_TITLES[s]]),
  [
    ["composer", "Composer"],
    ["processors", "Transforms"],
    ["lint", "Lint"],
    ["collector", "Collector"],
  ],
  [
    ["destinations", "Destinations"],
    ["agents", "Agents"],
    ["settings", "Settings"],
  ],
];

function Page(props: { page: string; query: URLSearchParams; live: boolean }): JSX.Element {
  const { page, query, live } = props;
  if (isSignal(page)) {
    return <SignalPage key={page} signal={page} query={query} live={live} />;
  }
  switch (page) {
    case "trace":
      return <TracePage query={query} live={live} />;
    case "map":
      return <PipelineMap live={live} />;
    case "composer":
      return <Composer live={live} />;
    case "processors":
      return <Processors live={live} />;
    case "lint":
      return <CollectorLint />;
    case "collector":
      return <CollectorConfigPage />;
    case "destinations":
      return <Destinations live={live} />;
    case "agents":
      return <Agents live={live} />;
    case "settings":
      return <Settings live={live} />;
    default:
      return <Overview live={live} />;
  }
}

export function App(): JSX.Element {
  const hash = useHash();
  const [live, setLive] = useState(true);
  const [path = "", qs = ""] = hash.split("?");
  const page = path.replace(/^\//, "") || "overview";
  return (
    <>
      <header class="top">
        <div class="brand">
          <img src="/logo.svg" alt="" width="25" height="20" />
          OTEL swissknife<span>OTLP troubleshooter</span>
        </div>
        <nav class="tabs">
          {TABS.map((group, i) => (
            <div class="tab-group" key={i}>
              {group.map(([k, l]) => (
                <a key={k} href={"#/" + k} class={page === k ? "active" : ""}>
                  {l}
                </a>
              ))}
            </div>
          ))}
        </nav>
        <div class="top-controls">
          <button
            title="Pause or resume auto-refresh"
            onClick={() => {
              setLive(!live);
            }}
          >
            {live ? "❚❚ Pause" : "▶ Live"}
          </button>
          <ThemeToggle />
          <SignedIn />
        </div>
      </header>
      <main>
        <Page page={page} query={new URLSearchParams(qs)} live={live} />
      </main>
    </>
  );
}
