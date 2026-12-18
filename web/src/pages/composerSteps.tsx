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
  add: ((t: StepType) => void) | null;
  copyLive: (() => void) | null;
  clear: (() => void) | null;
}): JSX.Element {
  return (
    <span class="inline">
      <button
        disabled={!props.add}
        onClick={() => {
          props.add?.("filter");
        }}
      >
        + Filter
      </button>
      <button
        disabled={!props.add}
        onClick={() => {
          props.add?.("transform");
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
  // Only the steps of the Composer's signal change the request.
  const liveSteps = live?.processors.filter((p) => p.signal === signal).map(toConfig) ?? [];
  const contexts = live?.contexts[signal] ?? [];
  const canAdd = live === null || contexts.length > 0;
  const set = (i: number, p: Processor): void => {
    setSteps(steps.map((x, j) => (j === i ? p : x)));
  };
  return (
    <div class="card">
      <div class="head">
        <h2>Custom steps for this send</h2>
        <StepsToolbar
          add={
            canAdd
              ? (t) => {
                  setSteps([...steps, newStep(steps, t, signal)]);
                }
              : null
          }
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
          ? canAdd
            ? `The ${signal} steps change the request before the proxy sends it to the target. The live steps of the pipeline do not change.`
            : `The ${signal} signal has no OTTL steps.`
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
            lockSignal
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
