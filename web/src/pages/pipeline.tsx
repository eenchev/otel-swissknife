// The Pipeline page: receivers → transforms → sampling → destinations as
// one flow. Each stage shows a summary; click it to edit the stage below.
import type { JSX } from "preact";

import { IngestorSelect, useIngestor } from "../components/ingestorSelect";
import { Swap } from "../components/swap";
import { PageName, useActiveInView } from "../components/pageTabs";
import { api } from "../lib/api";
import { ofIngestor, onMain } from "../lib/features";
import { usePoll } from "../lib/hooks";
import type { ProcessorList } from "../lib/processors";
import type { ForwardSampling as FS } from "../lib/samplingTypes";
import type { DestStatus, ReceiverStatus } from "../lib/types";
import { Destinations } from "./destinations";
import { ForwardSampling } from "./forwardSampling";
import { PipelineSim } from "./pipelineSim";
import { Processors } from "./processors";
import { configured } from "./receiverInfo";
import { Receivers } from "./settings";

import { STAGES, type Stage } from "./pipelineStages";
export { STAGES, type Stage, stageOf } from "./pipelineStages";

export interface Data {
  receivers?: ReceiverStatus[];
  processors?: ProcessorList;
  sampling?: FS;
  destinations?: DestStatus[];
}

const TITLES: Record<Stage, string> = {
  receivers: "Receivers",
  transforms: "Transforms",
  sampling: "Sampling",
  destinations: "Destinations",
  simulate: "Simulation",
};

function plural(n: number, one: string): string {
  return `${String(n)} ${one}${n === 1 ? "" : "s"}`;
}

function receiversOf(d: Data): [string, boolean] {
  const on = (d.receivers ?? []).filter(configured);
  const bad = on.filter((r) => !r.running || r.error).length;
  return [plural(on.length, "receiver") + (bad ? ` · ${String(bad)} down` : ""), bad > 0];
}

function samplingOf(d: Data): [string, boolean] {
  const s = d.sampling;
  const head = s?.head ? `head ${String(s.head.sampling_percentage)}%` : "";
  const on = [head, s?.tail ? "tail" : ""].filter(Boolean).join(" + ");
  return [on || "off: all traces go on", false];
}

function destinationsOf(d: Data): [string, boolean] {
  const ds = d.destinations ?? [];
  const bad = ds.filter((x) => x.health === "failing").length;
  const text = ds.length ? plural(ds.length, "destination") : "none: inspect and drop";
  return [text + (bad ? ` · ${String(bad)} failing` : ""), bad > 0];
}

/** summaryOf is the short state of a stage, and whether it needs a look. */
export function summaryOf(stage: Stage, d: Data): [string, boolean] {
  switch (stage) {
    case "receivers":
      return receiversOf(d);
    case "transforms": {
      const n = d.processors?.processors.length ?? 0;
      return [n ? plural(n, "step") : "none", false];
    }
    case "sampling":
      return samplingOf(d);
    case "destinations":
      return destinationsOf(d);
    case "simulate":
      return ["dry run of a draft", false];
  }
}

function useData(live: boolean, ing: string): Data {
  const get = <T,>(path: string): Promise<T> => api<T>(ofIngestor(path));
  const [r] = usePoll(() => get<{ receivers: ReceiverStatus[] }>("/receivers"), [ing], 5000, live);
  const [p] = usePoll(() => get<ProcessorList>("/processors"), [ing], 5000, live);
  const [s] = usePoll(() => get<FS>("/sampling"), [ing], 5000, live);
  const [d] = usePoll(
    () => get<{ destinations: DestStatus[] }>("/destinations"),
    [ing],
    2000, // as the table below, so the two agree
    live,
  );
  return {
    receivers: r?.receivers,
    processors: p ?? undefined,
    sampling: s ?? undefined,
    destinations: d?.destinations,
  };
}

export function Pipeline(props: { stage: Stage; live: boolean }): JSX.Element {
  const { stage, live } = props;
  const [ing, pick] = useIngestor();
  const data = useData(live, ing);
  const nav = useActiveInView(stage);
  const main = onMain();
  return (
    <div class="stack">
      {main && (
        <div class="card inline pad">
          <IngestorSelect
            label="Pipeline of ingestor"
            value={ing}
            set={pick}
            live={live}
            hint={
              <span class="hint">
                Changes of the transforms, the sampling and the answer mode go to all ingestors (
                <a href="#/cluster?tab=settings">Cluster settings</a>). Changes of the receivers and
                the destinations go to this ingestor only.
              </span>
            }
          />
        </div>
      )}
      <nav class="page-tabs pipeline-stages" aria-label="Pipeline stages" ref={nav}>
        <PageName>Pipeline</PageName>
        {STAGES.map((s, i) => {
          const [text, bad] = summaryOf(s, data);
          return (
            <>
              {i > 0 && s !== "simulate" && (
                <span class="stage-arrow" aria-hidden="true">
                  →
                </span>
              )}
              {s === "simulate" && <span class="tab-sep" aria-hidden="true" />}
              <a
                key={s}
                href={`#/pipeline?stage=${s}`}
                class={s === "simulate" ? "stage stage-sim" : "stage"}
                aria-current={s === stage ? "page" : undefined}
              >
                <b>{TITLES[s]}</b>
                <span class={bad ? "hint bad" : "hint"}>{text}</span>
              </a>
            </>
          );
        })}
      </nav>
      {/* Another ingestor: open forms of the last one must close. */}
      <Swap id={ing}>
        {() => (
          <>
            {stage === "receivers" && <Receivers live={live} />}
            {stage === "transforms" && <Processors live={live} />}
            {stage === "sampling" && <ForwardSampling />}
            {stage === "destinations" && <Destinations live={live} />}
            {stage === "simulate" && <PipelineSim />}
          </>
        )}
      </Swap>
    </div>
  );
}
