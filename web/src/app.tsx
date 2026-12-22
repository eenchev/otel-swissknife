import type { JSX } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";

import { DialogHost } from "./components/dialog";
import { ManagedSections } from "./components/managed";
import { Palette } from "./components/palette";
import { SettingsMenu, Sidebar, SignalChips, hasSidebar, pageTitle } from "./components/sidebar";
import { SignedIn } from "./components/signedIn";
import { ThemeToggle } from "./components/ui";
import { UnsavedPill } from "./components/unsavedPill";
import { useFeatures, useManagedSections } from "./lib/features";
import { overlayOpen } from "./lib/focus";
import { useHash } from "./lib/hooks";
import { slideX } from "./lib/morph";
import { type Signal, isSignal } from "./lib/types";
import { lazyPage } from "./lib/lazy";
import { Overview } from "./pages/overview";
import { stageOf } from "./pages/pipelineStages";
import { modeOf } from "./lib/sendMode";
import { SignalPage, tabOf } from "./pages/signal";
import { TracePage } from "./pages/trace";

// The pages of the top bar and the tools load their code when first shown.
const Agents = lazyPage(() => import("./pages/agents").then((m) => m.Agents));
const Cluster = lazyPage(() => import("./pages/cluster").then((m) => m.Cluster));
const CollectorConfigPage = lazyPage(() =>
  import("./pages/collectorConfig").then((m) => m.CollectorConfigPage),
);
const Composer = lazyPage(() => import("./pages/composer").then((m) => m.Composer));
const Health = lazyPage(() => import("./pages/health").then((m) => m.Health));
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
      return <TracePage key={query.toString()} query={query} live={live} />;
    case "composer":
      return (
        <Composer
          key={props.signal}
          live={live}
          signal={props.signal}
          mode={modeOf(query.get("mode"))}
          capture={query.get("capture")}
        />
      );
    case "pipeline":
      return <Pipeline stage={stageOf(query.get("stage"))} live={live} />;
    case "collector":
      return <CollectorConfigPage />;
    case "agents":
      return <Agents live={live} />;
    case "cluster":
      return <Cluster live={live} tab={query.get("tab")} />;
    case "health":
      return <Health live={live} tab={query.get("tab")} />;
    case "settings":
      return <Settings live={live} />;
    default:
      return <Overview live={live} />;
  }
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
      aria-label="Live refresh"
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

// SIDEBAR_W is the width of the sidebar column (.sidebar in style.css).
const SIDEBAR_W = 188;

/**
 * useFoldSlide slides the page beside the sidebar when ☰ folds or shows it
 * on the same page. A new page takes its place at once.
 */
function useFoldSlide(side: boolean, folded: boolean): { current: HTMLDivElement | null } {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    // The box keeps the state of its last render, as morph() does.
    const el = ref.current;
    if (!el) {
      return;
    }
    const was = el.dataset.fold;
    const now = side ? (folded ? "folded" : "open") : "none";
    el.dataset.fold = now;
    if (was && was !== "none" && now !== "none" && was !== now && !narrow()) {
      slideX(el, folded ? SIDEBAR_W : -SIDEBAR_W);
    }
  }, [side, folded]);
  return ref;
}

// SidebarButton opens the sidebar on a narrow screen, and folds or shows it
// on a wide one.
// On a page with no sidebar the button keeps its place, but it is grey and off.
export function SidebarButton(props: { menu: Pair; fold: Pair; side: boolean }): JSX.Element {
  const [menu, setMenu] = props.menu;
  const [folded, setFolded] = props.fold;
  return (
    <button
      class="icon-btn menu-btn"
      disabled={!props.side}
      aria-label="Show or hide the sidebar"
      title={props.side ? "Show or hide the sidebar" : "This page has no sidebar"}
      aria-controls="nav-pages"
      aria-expanded={props.side && (narrow() ? menu : !folded)}
      onClick={(e) => {
        if (narrow()) {
          // The links of the open sidebar stay under the sticky top bar.
          const top = e.currentTarget.parentElement?.offsetHeight ?? 0;
          document.documentElement.style.setProperty("--top-h", `${String(top)}px`);
          setMenu(!menu);
        } else {
          setFolded(!folded);
        }
      }}
    >
      <span aria-hidden="true">☰</span>
    </button>
  );
}

export function App(): JSX.Element {
  const hash = useHash();
  const [live, setLive] = useState(true);
  const [menu, setMenu] = useState(false);
  const features = useFeatures();
  const managed = useManagedSections();
  useEscape(menu, () => {
    setMenu(false);
  });
  // A link of the top bar also closes the open sidebar.
  useEffect(() => {
    setMenu(false);
  }, [hash]);
  const [path = "", qs = ""] = hash.split("?");
  const name = path.replace(/^\//, "");
  const page = name || "overview"; // the bare address is the Overview page
  const query = new URLSearchParams(qs);
  const signal = lastSignal(page, query);
  const tab = isSignal(page) ? tabOf(page, query.get("tab")) : "";
  const title = pageTitle(page, tab);
  const side = hasSidebar(page, signal);
  const fold = useFolded();
  const content = useFoldSlide(side, fold[0]);
  useEffect(() => {
    document.title = title + " · OTEL SwissKnife";
  }, [title]);
  return (
    <div class={layoutClass(side, fold[0])}>
      <a class="skip-link" href="#main" onClick={skipToMain}>
        Skip to the content
      </a>
      <header class="top">
        <SidebarButton menu={[menu, setMenu]} fold={fold} side={side} />
        <a class="brand" href="#/overview">
          <img src="/logo.svg" alt="" width="24" height="24" />
          OTEL SwissKnife
        </a>
        <SignalChips page={page} signal={signal} tab={tab} self={features.self} />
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
      <div class="frame">
        <Sidebar
          page={page}
          tab={tab}
          signal={signal}
          open={side && menu}
          onPick={() => {
            setMenu(false);
          }}
        />
        <div class="content" ref={content}>
          <main id="main" tabIndex={-1}>
            <h1 class="sr-only">{title}</h1>
            <ManagedSections.Provider value={managed}>
              <Page page={page} query={query} live={live} signal={signal} />
            </ManagedSections.Provider>
          </main>
          <Palette
            toggleLive={() => {
              setLive((l) => !l);
            }}
          />
          <DialogHost />
        </div>
      </div>
    </div>
  );
}
