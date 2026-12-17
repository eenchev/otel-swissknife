// Custom transform and filter steps for one Composer send. They run on
// the request before a direct send; the live steps do not change.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

import { ErrorBanner } from "../components/ui";
import { api, message } from "../lib/api";
import type { Processor, ProcessorList, StepType } from "../lib/processors";
import { move, newStep, toConfig } from "../lib/processors";
import type { Signal } from "../lib/types";
import { StepCard } from "./processors";

function useLiveSteps(): [ProcessorList | null, string | null] {
  const [list, setList] = useState<ProcessorList | null>(null);
  const [err, setErr] = useState<string | null>(null);
  useEffect(() => {
    api<ProcessorList>("/processors").then(setList, (e: unknown) => {
      setErr(message(e));
    });
  }, []);
  return [list, err];
}

function StepsToolbar(props: {
  add: (t: StepType) => void;
  copyLive: (() => void) | null;
  clear: (() => void) | null;
}): JSX.Element {
  return (
    <span class="inline">
      <button
        onClick={() => {
          props.add("filter");
        }}
      >
        + Filter
      </button>
      <button
        onClick={() => {
          props.add("transform");
        }}
      >
        + Transform
      </button>
      <button class="ghost" disabled={!props.copyLive} onClick={props.copyLive ?? undefined}>
        Copy the live steps
      </button>
      <button class="ghost" disabled={!props.clear} onClick={props.clear ?? undefined}>
        Remove all
      </button>
    </span>
  );
}

export function ComposerSteps(props: {
  steps: Processor[];
  setSteps: (s: Processor[]) => void;
  signal: Signal;
  direct: boolean;
}): JSX.Element {
  const { steps, setSteps, signal } = props;
  const [live, err] = useLiveSteps();
  const liveSteps = live?.processors.map(toConfig) ?? [];
  const set = (i: number, p: Processor): void => {
    setSteps(steps.map((x, j) => (j === i ? p : x)));
  };
  return (
    <div class="card">
      <div class="head">
        <h3>Custom steps for this send</h3>
        <StepsToolbar
          add={(t) => {
            setSteps([...steps, newStep(steps, t, signal === "profiles" ? "traces" : signal)]);
          }}
          copyLive={
            liveSteps.length
              ? () => {
                  setSteps(liveSteps);
                }
              : null
          }
          clear={
            steps.length
              ? () => {
                  setSteps([]);
                }
              : null
          }
        />
      </div>
      <p class="hint">
        {props.direct
          ? "The steps change the request before the proxy sends it to the target. The live steps of the pipeline do not change. Steps of other signals do nothing."
          : 'Custom steps need the route "direct to one target". The proxy route uses the live steps.'}
      </p>
      <ErrorBanner text={err} />
      {props.direct &&
        live &&
        steps.map((p, i) => (
          <StepCard
            key={i}
            p={p}
            contexts={live.contexts[p.signal]}
            onChange={(np) => {
              set(i, np);
            }}
            onMove={(d) => {
              setSteps(move(steps, i, d));
            }}
            onDelete={() => {
              setSteps(steps.filter((_, j) => j !== i));
            }}
          />
        ))}
    </div>
  );
}
