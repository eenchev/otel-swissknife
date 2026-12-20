// Insights: the analyses of a signal as lenses of one view. The list shows
// first the lenses that found something, with a count. Click a lens to see
// its details.
import type { JSX } from "preact";
import { useEffect, useRef } from "preact/hooks";

import { api } from "../lib/api";
import type { ArrowReport } from "../lib/arrowTypes";
import { useFeatures } from "../lib/features";
import { fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { CardOverview, CheckReport, Signal } from "../lib/types";
import { ArrowSizes } from "./arrowSizes";
import { CaptureDiff } from "./captureDiff";
import { Cardinality } from "./cardinality";
import { Checks } from "./checks";
import { BackendCompare } from "./backendCompare";
import { Contracts } from "./contracts";
import { ClockSkew, type SkewReport } from "./clockSkew";
import { Duplicates, type DupReport } from "./duplicates";
import { PII, type PIIReport } from "./pii";

export interface Lens {
  key: string;
  label: string;
  /** What the lens found: a count, or null when it has no count. */
  count: number | null;
  /** The word after the count. */
  noun: string;
}

interface Reports {
  checks: CheckReport | null;
  clock: SkewReport | null;
  dups: DupReport | null;
  pii: PIIReport | null;
  arrow: ArrowReport | null;
  card: CardOverview | null;
}

/** lensesOf lists the lenses of a signal, the ones that found something first. */
export function lensesOf(signal: Signal, r: Reports, arrowOn: boolean): Lens[] {
  const sum = (xs: number[] | undefined): number | null =>
    xs ? xs.reduce((a, b) => a + b, 0) : null;
  const list: Lens[] = [
    { key: "checks", label: "Checks", count: r.checks?.issues.length ?? null, noun: "issues" },
    {
      key: "clock",
      label: "Clock skew",
      count: r.clock ? r.clock.sources.filter((s) => s.status !== "ok").length : null,
      noun: "sources off",
    },
    {
      key: "duplicates",
      label: "Duplicates",
      count: sum(r.dups?.sources.map((s) => s.duplicates)),
      noun: "duplicates",
    },
    { key: "pii", label: "PII", count: r.pii?.findings.length ?? null, noun: "findings" },
  ];
  if (signal === "metrics") {
    list.push({
      key: "cardinality",
      label: "Cardinality",
      count: r.card?.metrics.length ?? null,
      noun: "metrics",
    });
  }
  if (arrowOn) {
    list.push({
      key: "arrow",
      label: "OTel Arrow",
      count: r.arrow?.rows.length ?? null,
      noun: "streams",
    });
  }
  // The findings first; the lenses with no count (and Contracts and Compare) after them.
  const found = list.filter((l) => (l.count ?? 0) > 0);
  const rest = list.filter((l) => (l.count ?? 0) === 0);
  return [
    ...found,
    ...rest,
    { key: "contracts", label: "Contracts", count: null, noun: "" },
    { key: "diff", label: "Compare", count: null, noun: "" },
    { key: "backends", label: "Backends", count: null, noun: "" },
  ];
}

function LensBody(props: { lens: string; signal: Signal; live: boolean }): JSX.Element {
  const { lens, signal, live } = props;
  switch (lens) {
    case "clock":
      return <ClockSkew signal={signal} live={live} />;
    case "duplicates":
      return <Duplicates signal={signal} live={live} />;
    case "pii":
      return <PII signal={signal} live={live} />;
    case "cardinality":
      return <Cardinality live={live} />;
    case "arrow":
      return <ArrowSizes signal={signal} live={live} />;
    case "contracts":
      return <Contracts signal={signal} />;
    case "diff":
      return <CaptureDiff signal={signal} />;
    case "backends":
      return <BackendCompare signal={signal} />;
    default:
      return <Checks signal={signal} live={live} />;
  }
}

function useReports(signal: Signal, live: boolean, arrowOn: boolean): Reports {
  const ms = 5000;
  const none = Promise.resolve(null);
  const [checks] = usePoll(() => api<CheckReport>(`/checks/${signal}`), [signal], ms, live);
  const [clock] = usePoll(() => api<SkewReport>(`/clockskew?signal=${signal}`), [signal], ms, live);
  const [dups] = usePoll(() => api<DupReport>(`/duplicates?signal=${signal}`), [signal], ms, live);
  const [pii] = usePoll(() => api<PIIReport>(`/pii/${signal}`), [signal], ms, live);
  const [arrow] = usePoll(
    () => (arrowOn ? api<ArrowReport>(`/arrow?signal=${signal}`) : none),
    [signal, arrowOn],
    ms,
    live,
  );
  const [card] = usePoll(
    () => (signal === "metrics" ? api<CardOverview>("/cardinality") : none),
    [signal],
    ms,
    live,
  );
  return { checks, clock, dups, pii, arrow, card };
}

/** showActive scrolls a sideways-scrolling row to center its active link. */
export function showActive(row: HTMLElement | null): void {
  const a = row?.querySelector<HTMLElement>("a.active");
  if (!row || !a || row.scrollWidth <= row.clientWidth) {
    return;
  }
  row.scrollLeft = a.offsetLeft - row.offsetLeft - (row.clientWidth - a.offsetWidth) / 2;
}

export function Insights(props: {
  signal: Signal;
  lens: string | null;
  live: boolean;
}): JSX.Element {
  const { signal, live } = props;
  const features = useFeatures();
  const lenses = lensesOf(signal, useReports(signal, live, features.arrow), features.arrow);
  const cur = lenses.find((l) => l.key === props.lens)?.key ?? lenses[0]?.key ?? "checks";
  const nav = useRef<HTMLElement>(null);
  useEffect(() => {
    // On phones the lenses are one row that scrolls sideways: show the
    // chosen one.
    showActive(nav.current);
  }, [cur]);
  return (
    <div class="insights">
      <nav class="lens-list" aria-label="Insights" ref={nav}>
        {lenses.map((l) => (
          <a
            key={l.key}
            href={`#/${signal}?tab=insights&lens=${l.key}`}
            class={l.key === cur ? "active" : ""}
            aria-current={l.key === cur ? "page" : undefined}
          >
            <span>{l.label}</span>
            {l.count !== null && (
              <span
                class={l.count > 0 ? "count found" : "count"}
                title={`${fmtNum(l.count)} ${l.noun}`}
              >
                {fmtNum(l.count)}
              </span>
            )}
          </a>
        ))}
      </nav>
      <div class="lens-body">
        <LensBody lens={cur} signal={signal} live={live} />
      </div>
    </div>
  );
}
