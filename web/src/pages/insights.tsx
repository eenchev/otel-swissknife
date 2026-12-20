// Insights: the analyses of a signal as lenses of one view, in two groups.
// The detectors run all the time: the ones that found something come first,
// with a count. The checks run when you start them. Click a lens to see its
// details. The metric cardinality is part of the Breakdown view.
import { Fragment, type JSX } from "preact";
import { useEffect, useRef } from "preact/hooks";

import { api } from "../lib/api";
import type { ArrowReport } from "../lib/arrowTypes";
import { useFeatures } from "../lib/features";
import { fmtNum } from "../lib/format";
import { usePoll } from "../lib/hooks";
import type { CheckReport, Signal } from "../lib/types";
import { ArrowSizes } from "./arrowSizes";
import { CaptureDiff } from "./captureDiff";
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
  /** detect: runs all the time; run: runs when you start it. */
  group: "detect" | "run";
}

interface Reports {
  checks: CheckReport | null;
  clock: SkewReport | null;
  dups: DupReport | null;
  pii: PIIReport | null;
  arrow: ArrowReport | null;
}

/** lensesOf lists the lenses of a signal, the ones that found something first. */
export function lensesOf(r: Reports, arrowOn: boolean): Lens[] {
  const sum = (xs: number[] | undefined): number | null =>
    xs ? xs.reduce((a, b) => a + b, 0) : null;
  const d = "detect" as const;
  const list: Lens[] = [
    {
      key: "checks",
      label: "Checks",
      count: r.checks?.issues.length ?? null,
      noun: "issues",
      group: d,
    },
    {
      key: "clock",
      label: "Clock skew",
      count: r.clock ? r.clock.sources.filter((s) => s.status !== "ok").length : null,
      noun: "sources off",
      group: d,
    },
    {
      key: "duplicates",
      label: "Duplicates",
      count: sum(r.dups?.sources.map((s) => s.duplicates)),
      noun: "duplicates",
      group: d,
    },
    { key: "pii", label: "PII", count: r.pii?.findings.length ?? null, noun: "findings", group: d },
  ];
  if (arrowOn) {
    list.push({
      key: "arrow",
      label: "OTel Arrow",
      count: r.arrow?.rows.length ?? null,
      noun: "streams",
      group: d,
    });
  }
  // The findings first, then the detectors with nothing, then the checks.
  const found = list.filter((l) => (l.count ?? 0) > 0);
  const rest = list.filter((l) => (l.count ?? 0) === 0);
  const run = (key: string, label: string): Lens => ({
    key,
    label,
    count: null,
    noun: "",
    group: "run",
  });
  return [
    ...found,
    ...rest,
    run("contracts", "Contracts"),
    run("diff", "Capture diff"),
    run("backends", "Compare backends"),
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
  return { checks, clock, dups, pii, arrow };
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
  const lenses = lensesOf(useReports(signal, live, features.arrow), features.arrow);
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
        {lenses.map((l, i) => (
          <Fragment key={l.key}>
            {l.group !== lenses[i - 1]?.group && (
              <span class="lens-group">
                {l.group === "run" ? "Run a check" : "Detectors"}
              </span>
            )}
            <a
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
          </Fragment>
        ))}
      </nav>
      <div class="lens-body">
        <LensBody lens={cur} signal={signal} live={live} />
      </div>
    </div>
  );
}
