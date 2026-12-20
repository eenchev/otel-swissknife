import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { DialogHost } from "./components/dialog";
import { Palette } from "./components/palette";
import { SettingsMenu, Sidebar, SignalChips, hasSidebar, pageTitle } from "./components/sidebar";
import { SignedIn } from "./components/signedIn";
import { ThemeToggle } from "./components/ui";
import { UnsavedPill } from "./components/unsavedPill";
import { useFeatures } from "./lib/features";
import { overlayOpen } from "./lib/focus";
import { useHash } from "./lib/hooks";
import { type Signal, isSignal } from "./lib/types";
import { lazyPage } from "./lib/lazy";
import { Overview } from "./pages/overview";
import { stageOf } from "./pages/pipelineStages";
import { howOf, modeOf } from "./lib/sendMode";
import { SignalPage, tabOf } from "./pages/signal";
import { TracePage } from "./pages/trace";

// The pages of the top bar and the tools load their code when first shown.
const Agents = lazyPage(() => import("./pages/agents").then((m) => m.Agents));
const CollectorConfigPage = lazyPage(() =>
  import("./pages/collectorConfig").then((m) => m.CollectorConfigPage),
);
const Composer = lazyPage(() => import("./pages/composer").then((m) => m.Composer));
const Pipeline = lazyPage(() => import("./pages/pipeline").then((m) => m.Pipeline));
const Settings = lazyPage(() => import("./pages/settings").then((m) => m.Settings));

function Page(props: {
  page: string;
  query: URLSearchParams;
  live: boolean;
  signal: Signal;
}): JSX.Element {
  const { page, query, live } = props;
  if (isSignal(page)) {
    return <SignalPage key={page} signal={page} query={query} live={live} />;
  }
  switch (page) {
    case "trace":
      return <TracePage query={query} live={live} />;
    case "composer":
      return (
        <Composer
          key={props.signal}
          live={live}
          signal={props.signal}
          mode={modeOf(query.get("mode"))}
          how={howOf(query.get("mode"))}
          capture={query.get("capture")}
          resend={query.get("mode") === "resend"}
        />
      );
    case "pipeline":
      return <Pipeline stage={stageOf(query.get("stage"))} live={live} />;
    case "collector":
      return <CollectorConfigPage />;
    case "agents":
      return <Agents live={live} />;
    case "settings":
      return <Settings live={live} />;
    default:
      return <Overview live={live} />;
  }
}

// OLD maps the pages that moved: the Map page is on the Overview page, the
// Collector page lints, and the Pipeline page has the destinations and the
// transforms. "send" is the name of the Send page in the sidebar.
const OLD: Record<string, [string, string?]> = {
  "": ["overview"],
  map: ["overview"],
  lint: ["collector"],
  send: ["composer"],
  destinations: ["pipeline", "destinations"],
  processors: ["pipeline", "transforms"],
};

export function route(name: string, query: URLSearchParams): [string, URLSearchParams] {
  const [page, stage] = OLD[name] ?? [name];
  if (stage) {
    query.set("stage", stage);
  }
  // The sampling settings moved from the traces view to the Pipeline page.
  if (page === "traces" && query.get("tab") === "sampling") {
    return ["pipeline", new URLSearchParams("stage=sampling")];
  }
  return [page, query];
}

// lastSignal is the signal of the sidebar on the pages of no signal. The
// Send page can name its signal: #/composer?signal=logs.
function lastSignal(page: string, query: URLSearchParams): Signal {
  const named = page === "composer" ? (query.get("signal") ?? "") : page;
  if (isSignal(named)) {
    localStorage.setItem("osk-signal", named);
    return named;
  }
  const s = localStorage.getItem("osk-signal") ?? "";
  return isSignal(s) ? s : "traces";
}

// useEscape calls close when Esc is pressed while on is true.
function useEscape(on: boolean, close: () => void): void {
  useEffect(() => {
    if (!on) {
      return;
    }
    const key = (e: KeyboardEvent): void => {
      if (e.key === "Escape" && !overlayOpen()) {
        close();
      }
    };
    window.addEventListener("keydown", key);
    return () => {
      window.removeEventListener("keydown", key);
    };
  }, [on, close]);
}

// skipToMain moves the focus to the content without a change of the hash route.
function skipToMain(e: MouseEvent): void {
  e.preventDefault();
  document.getElementById("main")?.focus();
}

// LiveSwitch pauses or resumes the refresh of the pages. The traffic never stops.
function LiveSwitch(props: { live: boolean; onToggle: () => void }): JSX.Element {
  const { live } = props;
  return (
    <button
      role="switch"
      aria-checked={live}
      class={live ? "live-switch on" : "live-switch off"}
      title={
        live
          ? "Live: the pages refresh. Click to pause the pages. The traffic never stops."
          : "The pages are paused. The traffic still flows. Click to go live."
      }
      onClick={props.onToggle}
    >
      <span class="dot" aria-hidden="true" />
      {live ? <span>Live</span> : <span>Paused</span>}
    </button>
  );
}

// A narrow screen opens the sidebar over the page; a wide one folds it away.
const narrow = (): boolean => window.matchMedia("(max-width: 900px)").matches;

export function layoutClass(side: boolean, folded: boolean): string {
  return "layout" + (!side ? " no-side" : folded ? " side-folded" : "");
}

const FOLD_KEY = "osk.sidebarFolded";

/** useFolded is the folded sidebar of a wide screen, kept in the browser. */
function useFolded(): Pair {
  const [folded, setLocal] = useState(() => localStorage.getItem(FOLD_KEY) === "1");
  const set = (v: boolean): void => {
    setLocal(v);
    localStorage.setItem(FOLD_KEY, v ? "1" : "0");
  };
  return [folded, set];
}

type Pair = [boolean, (v: boolean) => void];

// SidebarButton opens the sidebar on a narrow screen, and folds or shows it
// on a wide one.
function SidebarButton(props: { menu: Pair; fold: Pair }): JSX.Element {
  const [menu, setMenu] = props.menu;
  const [folded, setFolded] = props.fold;
  return (
    <button
      class="icon-btn menu-btn"
      aria-label="Show or hide the sidebar"
      title="Show or hide the sidebar"
      aria-controls="nav-pages"
      aria-expanded={narrow() ? menu : !folded}
      onClick={() => {
        if (narrow()) {
          setMenu(!menu);
        } else {
          setFolded(!folded);
        }
      }}
    >
      ☰
    </button>
  );
}

export function App(): JSX.Element {
  const hash = useHash();
  const [live, setLive] = useState(true);
  const [menu, setMenu] = useState(false);
  const features = useFeatures();
  useEscape(menu, () => {
    setMenu(false);
  });
  const [path = "", qs = ""] = hash.split("?");
  const name = path.replace(/^\//, "");
  // The old Map page is part of the Overview page, and the Collector page
  // lints, as the old Lint page did.
  const [page, query] = route(name, new URLSearchParams(qs));
  const signal = lastSignal(page, query);
  const tab = isSignal(page) ? tabOf(page, query.get("tab"), query.get("lens")) : "";
  const title = pageTitle(page, tab);
  const side = hasSidebar(page, signal);
  const fold = useFolded();
  useEffect(() => {
    document.title = title + " · OTEL SwissKnife";
  }, [title]);
  return (
    <div class={layoutClass(side, fold[0])}>
      <a class="skip-link" href="#main" onClick={skipToMain}>
        Skip to the content
      </a>
      {side && (
        <Sidebar
          page={page}
          tab={tab}
          signal={signal}
          open={menu}
          onPick={() => {
            setMenu(false);
          }}
        />
      )}
      <div class="content">
        <header class="top">
          {side && <SidebarButton menu={[menu, setMenu]} fold={fold} />}
          <a class="brand" href="#/overview">
            <img src="/logo.svg" alt="" width="24" height="24" />
            OTEL SwissKnife
          </a>
          <SignalChips page={page} signal={signal} tab={tab} />
          <div class="top-controls">
            <UnsavedPill live={live} />
            <LiveSwitch
              live={live}
              onToggle={() => {
                setLive(!live);
              }}
            />
            <ThemeToggle />
            <SettingsMenu page={page} signal={signal} features={features} />
            <SignedIn />
          </div>
        </header>
        <main id="main" tabIndex={-1}>
          <h1 class="sr-only">{title}</h1>
          <Page page={page} query={query} live={live} signal={signal} />
        </main>
        <Palette
          toggleLive={() => {
            setLive((l) => !l);
          }}
        />
        <DialogHost />
      </div>
    </div>
  );
}
